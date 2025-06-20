package network

import (
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

// 测试两个终端能否连接
func TestConnect(t *testing.T) {

	transportA := NewLocalTransport("A")
	tra := transportA.(*LocalTransport)

	transportB := NewLocalTransport("B")
	trb := transportB.(*LocalTransport)

	tra.Connect(trb)

	trb.Connect(tra)

	assert.Equal(t, tra.peers[trb.addr], trb)

	assert.Equal(t, trb.peers[tra.addr], tra)

}

// 测试两个终端互相连接，发送消息
func TestSendMessage(t *testing.T) {

	transportA := NewLocalTransport("A")
	tra := transportA.(*LocalTransport)

	transportB := NewLocalTransport("B")
	trb := transportB.(*LocalTransport)

	tra.Connect(trb)

	trb.Connect(tra)

	msg := []byte("hello duanml go block")

	assert.Nil(t, tra.SendMessage(trb.addr, msg))

	rpc := <-trb.Consume()

	b, err := io.ReadAll(rpc.Payload)
	assert.Nil(t, err)
	assert.Equal(t, b, msg)
	assert.Equal(t, rpc.Form, tra.addr)
}

func TestBroadcastMessage(t *testing.T) {
	tra := NewLocalTransport("A")
	trb := NewLocalTransport("B")
	trc := NewLocalTransport("C")

	tra.Connect(trb)
	tra.Connect(trc)

	msg := []byte("this is ETH Chain")
	assert.Nil(t, tra.Broadcast(msg))

	rpc := <-trb.Consume()
	b, err := io.ReadAll(rpc.Payload)
	fmt.Println(b)
	assert.Nil(t, err)
	assert.Equal(t, b, msg)

	rpcTrc := <-trc.Consume()
	cmsg, cerr := io.ReadAll(rpcTrc.Payload)
	assert.Nil(t, cerr)
	assert.Equal(t, cmsg, msg)

}
