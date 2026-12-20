// Package network 实现区块链节点的 P2P 网络传输层、RPC 消息编解码、交易内存池（Mempool）、
// PoA 共识出块调度以及区块高度同步服务。
package network

import "net"

// NetAddr 表示网络节点地址的字符串别名。
type NetAddr string

// Transport 定义节点间网络传输层的抽象接口（支持内存模拟传输与 TCP 网络传输）。
type Transport interface {
	Consume() <-chan RPC                    // 返回只读 RPC 通道，供上层服务器消费收到的对等节点消息
	Connect(Transport) error                // 与另一个传输节点建立点对点连接
	SendMessage(net.Addr, []byte) error     // 向指定地址节点单播发送原始字节载荷
	Broadcast([]byte) error                 // 向所有已连接的对等节点广播消息载荷
	Addr() net.Addr                         // 返回当前传输层监听的本地网络地址
}
