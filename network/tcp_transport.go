package network

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	peerReadTimeout  = 90 * time.Second // 对等节点单帧读取超时，回收半开僵尸连接
	peerWriteTimeout = 10 * time.Second // 对等节点单帧写入超时，防止慢连接堵死 peer.mu
)

// TCPPeer 封装单个已建立的 TCP 对等节点连接及其方向和发送互斥锁。
type TCPPeer struct {
	conn     net.Conn   // 底层 TCP 网络连接
	outgoing bool       // true 表示由本节点主动拨号发起的出站连接，false 表示入站连接
	mu       sync.Mutex // 发送互斥锁，保证同一条 TCP 连接上的消息帧写入不会交错
}

// Close 安全关闭该对等节点的底层 TCP 连接。
func (p *TCPPeer) Close() error {
	if p.conn != nil {
		return p.conn.Close()
	}
	return nil
}

/**
✅ 问题背景
在构建基于 Go + TCP + Gob 的区块链网络通信模块时，程序运行中频繁报错：

ini
复制
编辑
addr=LATE_THREE_NODE msg="failed to decode RPC" err="failed to decode message from 127.0.0.1:3001: unexpected EOF"
🧨 根本原因
TCP 是字节流协议（stream-oriented），不具备消息边界。原始代码直接：

使用 conn.Read() 读入固定长度（如 2048字节）；

然后传入 gob.NewDecoder(bytes.NewBuffer(buf)).Decode()；

这会导致：

如果消息没读完整就解码 → 触发 unexpected EOF；

如果多条消息粘在一起（粘包） → 解码器会读错数据结构。

✅ 解决方案：引入长度前缀协议
通过在每条消息前加一个 uint32（4字节） 的长度字段，实现可靠的消息边界识别。

协议格式如下：
复制
编辑
| 长度（4字节） | 真实消息体（变长） |
✅ 实施步骤
1. 修改发送端（TCPPeer.Send()）
统一封装：

写入 4 字节长度前缀（big endian）；

再写入消息体；

一次性发送。

2. 修改接收端（TCPPeer.readLoop()）
使用 io.ReadFull() 先读满 4 字节长度；

再根据长度完整读入消息体；

解码前确保字节完整，避免 EOF 异常。

✅ 改造结果
消除所有 unexpected EOF / gob 解码失败问题

网络模块具备强消息边界保障

上层 Broadcast / ProcessorMessage 等业务逻辑保持不变

系统可靠性、扩展性显著提升

**/

// Send 使用 [4字节大端序长度前缀 + 消息体] 帧格式向对等节点线程安全地发送完整数据包。
func (p *TCPPeer) Send(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var buf bytes.Buffer

	// 写入长度前缀
	if err := binary.Write(&buf, binary.BigEndian, uint32(len(data))); err != nil {
		return err
	}

	// 写入实际数据
	if _, err := buf.Write(data); err != nil {
		return err
	}

	// 发送完整数据（设置写超时防止慢连接阻塞 Broadcast）
	_ = p.conn.SetWriteDeadline(time.Now().Add(peerWriteTimeout))
	_, err := p.conn.Write(buf.Bytes())
	return err
}

// readLoop 持续从 TCP 连接按长度前缀协议读取完整消息帧并推送到 rpcCh，
// 当连接断开或出现读取异常时通过 leaveCh 通知上层清理节点并关闭连接。
func (p *TCPPeer) readLoop(rpcCh chan RPC, leaveCh chan<- *TCPPeer) {
	defer func() {
		if leaveCh != nil {
			leaveCh <- p
		}
		_ = p.Close()
	}()

	for {
		// 读取4字节长度前缀（设置读超时回收半开僵尸连接）
		_ = p.conn.SetReadDeadline(time.Now().Add(peerReadTimeout))
		lengthBuf := make([]byte, 4)
		if _, err := io.ReadFull(p.conn, lengthBuf); err != nil {
			if err != io.EOF && !strings.Contains(err.Error(), "use of closed network connection") {
				fmt.Printf("read length error from %s: %v\n", p.conn.RemoteAddr(), err)
			}
			return
		}

		msgLen := binary.BigEndian.Uint32(lengthBuf)
		if msgLen == 0 || msgLen > 10*1024*1024 {
			fmt.Printf("invalid msg size from %s: %d\n", p.conn.RemoteAddr(), msgLen)
			return
		}

		// 读取实际消息体
		msgBuf := make([]byte, msgLen)
		if _, err := io.ReadFull(p.conn, msgBuf); err != nil {
			fmt.Printf("read full message error from %s: %v\n", p.conn.RemoteAddr(), err)
			return
		}

		// 推送到 RPC 处理通道
		rpcCh <- RPC{
			Form:    p.conn.RemoteAddr(),
			Payload: bytes.NewBuffer(msgBuf),
		}
	}

}

// TCPTransport 负责监听本地 TCP 端口并接收来自其他节点的入站 P2P 连接。
type TCPTransport struct {
	peerCh     chan *TCPPeer // 新建入站 TCPPeer 连接的通知通道
	listenAddr string        // TCP 监听地址（如 ":3000"）
	listener   net.Listener  // 底层 TCP 监听器
	quitCh     chan struct{} // 关闭信号通道，用于优雅退出 AcceptLoop
}

// NewTCPTransport 创建指定监听地址和节点接收通道的 TCPTransport 实例。
func NewTCPTransport(addr string, peerCh chan *TCPPeer) *TCPTransport {
	return &TCPTransport{
		listenAddr: addr,
		peerCh:     peerCh,
		quitCh:     make(chan struct{}),
	}
}

// Close 触发 quitCh 信号并关闭底层 TCP 监听器以停止接收新连接。
func (t *TCPTransport) Close() error {
	select {
	case <-t.quitCh:
	default:
		close(t.quitCh)
	}
	if t.listener != nil {
		return t.listener.Close()
	}
	return nil
}

// Start 启动 TCP 端口监听并在后台协程中运行 AcceptLoop 接收对等节点连接。
func (t *TCPTransport) Start() error {
	listener, err := net.Listen("tcp", t.listenAddr)
	if err != nil {
		return err
	}
	t.listener = listener

	fmt.Println("TCP transport listening to port:", t.listenAddr)

	go t.AcceptLoop()

	return nil
}

// AcceptLoop 阻塞循环接收新 TCP 连接，将其包装为 TCPPeer 后投递到 peerCh，直至收到退出信号。
func (t *TCPTransport) AcceptLoop() {
	for {
		conn, err := t.listener.Accept()
		if err != nil {
			select {
			case <-t.quitCh:
				return
			default:
			}
			fmt.Printf("accept error from :  %+v\n", err)
			continue
		}

		peer := &TCPPeer{
			conn: conn,
		}

		select {
		case t.peerCh <- peer:
		case <-t.quitCh:
			_ = conn.Close()
			return
		default:
			// 连接握手队列已满时主动拒绝新连接，防止阻塞 AcceptLoop
			_ = conn.Close()
		}
	}
}
