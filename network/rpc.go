package network

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"io"
	"net"

	"github.com/yinfengjiujian/blockChain/core"
)

// MessageType 标识 P2P 网络层 RPC 消息载荷的具体协议类型。
type MessageType byte

const (
	MessageTypeTx         MessageType = 0x1 // 广播单笔新交易
	MessageTypeBlock      MessageType = 0x2 // 广播新产出的单个区块
	MessageTypeGetBlocks  MessageType = 0x3 // 请求指定高度范围的区块批次
	MessageTypeStatus     MessageType = 0x4 // 返回节点当前链高度状态
	MessageTypeGetStatus  MessageType = 0x5 // 请求节点当前链高度状态
	MessageTypeBlocks     MessageType = 0x6 // 响应发送一批历史区块
	MessageTypeGetHeaders MessageType = 0x7 // 请求指定高度范围的区块头批次（用于分叉回溯）
	MessageTypeHeaders    MessageType = 0x8 // 响应发送一批历史区块头
)

// RPC 表示从底层网络传输层接收到的原始消息封装（包含来源地址与字节流载荷）。
type RPC struct {
	Form    net.Addr  // 消息发送方对等节点地址（保留原字段名拼写 Form）
	Payload io.Reader // 原始消息字节流读取器
}

// Message 是 P2P 线协议信封结构，通过 Header 区分具体业务消息类型。
type Message struct {
	Header MessageType // 消息类型枚举头
	Data   []byte      // 具体业务消息经 gob 编码后的字节载荷
}

// NewMessage 构造一条带有指定消息类型头和载荷字节的 P2P Message。
func NewMessage(t MessageType, data []byte) *Message {
	return &Message{
		Header: t,
		Data:   data,
	}
}

// Bytes 将 Message 信封结构体使用 encoding/gob 序列化为字节切片，用于网络发送。
func (msg *Message) Bytes() []byte {
	buf := &bytes.Buffer{}
	gob.NewEncoder(buf).Encode(msg)
	return buf.Bytes()
}

// DecodedMessage 表示经过 RPC 解码器反序列化后的强类型消息及发送方地址。
type DecodedMessage struct {
	From net.Addr // 发送方节点地址
	Data any      // 解码后的具体结构体指针（如 *core.Transaction、*core.Block、*StatusMessage 等）
}

// RPCDecodeFunc 定义将原始 RPC 字节流解码为强类型 DecodedMessage 的函数签名。
type RPCDecodeFunc func(RPC) (*DecodedMessage, error)

// DefaultRPCDecodeFunc 是默认的 RPC 解码实现：先解包 Message 信封，
// 再根据 Message.Header 分发至对应的 gob 解码器还原具体业务结构体。
func DefaultRPCDecodeFunc(rpc RPC) (*DecodedMessage, error) {
	msg := Message{}
	if err := gob.NewDecoder(rpc.Payload).Decode(&msg); err != nil {
		return nil, fmt.Errorf("failed to decode message from %s: %s", rpc.Form, err)
	}

	switch msg.Header {
	case MessageTypeTx:
		tr := new(core.Transaction)
		if err := tr.Decode(core.NewGobTxDecoder(bytes.NewReader(msg.Data))); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: tr,
		}, nil

	case MessageTypeBlock:
		block := new(core.Block)
		if err := block.Decode(core.NewGobBlockDecoder(bytes.NewReader(msg.Data))); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: block,
		}, nil

	case MessageTypeGetStatus:
		return &DecodedMessage{
			From: rpc.Form,
			Data: &GetStatusMessage{},
		}, nil

	case MessageTypeStatus:
		statusMessage := new(StatusMessage)
		if err := gob.NewDecoder(bytes.NewReader(msg.Data)).Decode(statusMessage); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: statusMessage,
		}, nil

	case MessageTypeGetBlocks:
		getBlocksMessage := new(GetBlocksMessage)
		if err := gob.NewDecoder(bytes.NewReader(msg.Data)).Decode(getBlocksMessage); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: getBlocksMessage,
		}, nil

	case MessageTypeBlocks:
		blocks := new(BlocksMessage)
		if err := gob.NewDecoder(bytes.NewReader(msg.Data)).Decode(blocks); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: blocks,
		}, nil

	case MessageTypeGetHeaders:
		getHeadersMsg := new(GetHeadersMessage)
		if err := gob.NewDecoder(bytes.NewReader(msg.Data)).Decode(getHeadersMsg); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: getHeadersMsg,
		}, nil

	case MessageTypeHeaders:
		headersMsg := new(HeadersMessage)
		if err := gob.NewDecoder(bytes.NewReader(msg.Data)).Decode(headersMsg); err != nil {
			return nil, err
		}
		return &DecodedMessage{
			From: rpc.Form,
			Data: headersMsg,
		}, nil

	default:
		return nil, fmt.Errorf("invalid message header %x", msg.Header)
	}
}

// RPCHandler 定义处理原始未解码 RPC 消息的接口。
type RPCHandler interface {
	HandlerRPC(rpc RPC) error
}

// RPCProcessor 定义处理已解码强类型 P2P 消息的业务分发接口。
type RPCProcessor interface {
	ProcessorMessage(dec *DecodedMessage) error
}
