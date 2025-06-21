package network

import (
	"bytes"
	"fmt"
	"sync"
)

type LocalTransport struct {
	addr        NetAddr
	peers       map[NetAddr]*LocalTransport
	lock        sync.RWMutex
	messageChan chan RPC
}

func NewLocalTransport(addr NetAddr) Transport {
	return &LocalTransport{
		addr:        addr,
		messageChan: make(chan RPC, 1024),
		peers:       make(map[NetAddr]*LocalTransport),
	}
}

func (t *LocalTransport) Consume() <-chan RPC {
	return t.messageChan
}

func (t *LocalTransport) Connect(transport Transport) error {
	t.lock.Lock()
	defer t.lock.Unlock()
	t.peers[transport.Addr()] = transport.(*LocalTransport)
	return nil
}

func (t *LocalTransport) SendMessage(to NetAddr, payload []byte) error {
	t.lock.RLock()
	defer t.lock.RUnlock()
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

func (t *LocalTransport) Broadcast(payload []byte) error {
	for _, peer := range t.peers {
		if err := t.SendMessage(peer.addr, payload); err != nil {
			return err
		}
	}
	return nil
}

func (t *LocalTransport) Addr() NetAddr {
	return t.addr
}
