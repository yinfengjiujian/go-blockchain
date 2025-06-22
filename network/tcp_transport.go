package network

import (
	"bytes"
	"fmt"
	"net"
)

type TCPPeer struct {
	conn     net.Conn
	outgoing bool
}

func (p *TCPPeer) Send(data []byte) error {
	_, err := p.conn.Write(data)
	return err
}

func (p *TCPPeer) readLoop(rpcCh chan RPC) {
	buf := make([]byte, 2048)
	for {
		n, err := p.conn.Read(buf)
		if err != nil {
			fmt.Printf("read error :  %s\n", err)
			continue
		}
		msg := buf[:n]
		rpcCh <- RPC{
			Form:    p.conn.RemoteAddr(),
			Payload: bytes.NewBuffer(msg),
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

func (t *TCPTransport) readLoop(peer *TCPPeer) {
	buf := make([]byte, 1024)
	for {
		n, err := peer.conn.Read(buf)
		if err != nil {
			fmt.Printf("read error :  %s\n", err)
			continue
		}
		msg := buf[:n]
		fmt.Println(string(msg))
		// handler message todo
	}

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

		fmt.Printf("new incoming TCP connection => %+v\n", conn)

		t.peerCh <- peer

		// go t.readLoop(peer)
	}
}
