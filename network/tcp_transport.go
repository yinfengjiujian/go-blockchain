package network

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"sync"
)

type TCPPeer struct {
	conn         net.Conn
	outgoing     bool
	mu           sync.Mutex
	onDisconnect func(net.Addr)
}

func (p *TCPPeer) Send(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	_, err := p.conn.Write(data)
	if err != nil && p.onDisconnect != nil {
		p.onDisconnect(p.conn.RemoteAddr())
	}
	return err
}

func (p *TCPPeer) readLoop(rpcCh chan RPC) {
	buf := make([]byte, 2048)
	for {
		n, err := p.conn.Read(buf)
		if err != nil {
			addr := p.conn.RemoteAddr()
			if err == io.EOF {
				fmt.Printf("peer %s closed connection\n", addr)
			} else {
				fmt.Printf("read error from %s: %v\n", addr, err)
			}
			p.conn.Close()
			if p.onDisconnect != nil {
				p.onDisconnect(addr)
			}
			return
		}
		msgCopy := make([]byte, n)
		copy(msgCopy, buf[:n])

		rpcCh <- RPC{
			Form:    p.conn.RemoteAddr(),
			Payload: bytes.NewBuffer(msgCopy),
		}
	}

}

type TCPTransport struct {
	peerCh     chan *TCPPeer
	listenAddr string
	listener   net.Listener
}

func NewTCPTransport(addr string, peerCh chan *TCPPeer) *TCPTransport {
	return &TCPTransport{
		listenAddr: addr,
		peerCh:     peerCh,
	}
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
			fmt.Printf("accept error from :  %+v\n", err)
			continue
		}

		peer := &TCPPeer{
			conn: conn,
		}

		t.peerCh <- peer
	}
}
