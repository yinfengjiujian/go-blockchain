package network

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"io"

	"github.com/yinfengjiujian/blockChain/core"
)

type MessageType byte

const (
	MessageTypeTx   MessageType = 0x62
	MessageTypeBock MessageType = 0x2
)

type RPC struct {
	Form    NetAddr
	Payload io.Reader
}

type Message struct {
	Header MessageType
	Data   []byte
}

func NewMessage(t MessageType, data []byte) *Message {
	return &Message{
		Header: t,
		Data:   data,
	}
}

func (msg *Message) Bytes() []byte {
	buf := &bytes.Buffer{}
	gob.NewEncoder(buf).Encode(msg)
	return buf.Bytes()
}

type DecodedMessage struct {
	From NetAddr
	Data any
}

type RPCDecodeFunc func(RPC) (*DecodedMessage, error)

func DefaultRPCDecodeFunc(rpc RPC) (*DecodedMessage, error) {
	msg := Message{}
	if err := gob.NewDecoder(rpc.Payload).Decode(&msg); err != nil {
		return nil, fmt.Errorf("failed to decode message from %s: %s", rpc.Form, err)
	}

	// logrus.WithFields(logrus.Fields{
	// 	"from": rpc.Form,
	// 	"type": msg.Header,
	// }).Info("new incoming message")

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
	default:
		return nil, fmt.Errorf("invalid message header %x", msg.Header)
	}
}

type RPCHandler interface {
	HandlerRPC(rpc RPC) error
}

type RPCProcessor interface {
	ProcessorMessage(dec *DecodedMessage) error
}
