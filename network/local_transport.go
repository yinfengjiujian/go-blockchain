package network

import (
	"bytes"
	"fmt"
	"net"
	"sync"
)

// LocalTransport 是基于 Go 内存通道实现的本地模拟传输层，用于在单元测试中模拟多节点 P2P 通信。
type LocalTransport struct {
	addr        net.Addr                     // 本节点本地地址标识
	peers       map[net.Addr]*LocalTransport // 已连接的本地虚拟对等节点映射
	lock        sync.RWMutex                 // 读写锁，保护 peers 映射并发访问
	messageChan chan RPC                     // 接收其他节点投递消息的带缓冲通道
}

// NewLocalTransport 创建绑定到指定本地地址的 LocalTransport 实例。
func NewLocalTransport(addr net.Addr) Transport {
	return &LocalTransport{
		addr:        addr,
		messageChan: make(chan RPC, 1024),
		peers:       make(map[net.Addr]*LocalTransport),
	}
}

// Consume 返回当前节点接收 RPC 消息的只读通道。
func (t *LocalTransport) Consume() <-chan RPC {
	return t.messageChan
}

// Connect 将目标传输节点注册到当前节点的本地对等节点映射表中。
func (t *LocalTransport) Connect(transport Transport) error {
	t.lock.Lock()
	defer t.lock.Unlock()
	t.peers[transport.Addr()] = transport.(*LocalTransport)
	return nil
}

// SendMessage 将字节载荷封装为 RPC 消息并投递到目标节点 to 的 messageChan 中（忽略发给自身的消息）。
func (t *LocalTransport) SendMessage(to net.Addr, payload []byte) error {
	t.lock.RLock()
	defer t.lock.RUnlock()
	if t.addr == to {
		// 如果自己发送消息给自己，就没必要了，直接返回
		return nil
	}
	transport, ok := t.peers[to]
	if !ok {
		return fmt.Errorf("%s: could not send message to unknown peer %s", t.addr, to)
	}
	transport.messageChan <- RPC{
		Form:    t.addr,
		Payload: bytes.NewReader(payload),
	}
	return nil
}

// Broadcast 向所有已连接的本地对等节点逐一发送消息载荷。
func (t *LocalTransport) Broadcast(payload []byte) error {
	for _, peer := range t.peers {
		if err := t.SendMessage(peer.addr, payload); err != nil {
			return err
		}
	}
	return nil
}

// Addr 返回当前模拟传输层的节点地址。
func (t *LocalTransport) Addr() net.Addr {
	return t.addr
}
