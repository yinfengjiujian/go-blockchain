package network

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
)

type TCPPeer struct {
	conn     net.Conn
	outgoing bool
	mu       sync.Mutex
}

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

	// 发送完整数据
	_, err := p.conn.Write(buf.Bytes())
	return err
}

func (p *TCPPeer) readLoop(rpcCh chan RPC, leaveCh chan<- *TCPPeer) {
	defer func() {
		if leaveCh != nil {
			leaveCh <- p
		}
		_ = p.Close()
	}()

	for {
		// 读取4字节长度前缀
		lengthBuf := make([]byte, 4)
		if _, err := io.ReadFull(p.conn, lengthBuf); err != nil {
			if err != io.EOF {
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

type TCPTransport struct {
	peerCh     chan *TCPPeer
	listenAddr string
	listener   net.Listener
	quitCh     chan struct{}
}

func NewTCPTransport(addr string, peerCh chan *TCPPeer) *TCPTransport {
	return &TCPTransport{
		listenAddr: addr,
		peerCh:     peerCh,
		quitCh:     make(chan struct{}),
	}
}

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

		t.peerCh <- peer
	}
}
