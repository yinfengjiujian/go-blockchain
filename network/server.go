package network

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

var defaultBlockTime = 5 * time.Second

type ServerOpts struct {
	SeedNodes     []string
	ID            string
	Logger        log.Logger
	ListenAddr    string
	TCPTransport  *TCPTransport
	RPCDecodeFunc RPCDecodeFunc
	RPCProcessor  RPCProcessor
	BlockTime     time.Duration
	PrivateKey    *crypto.PrivateKey
}

type Server struct {
	ServerOpts
	mu           sync.RWMutex
	peerMap      map[net.Addr]*TCPPeer
	peerCh       chan *TCPPeer
	TCPTransport *TCPTransport
	memTxpool    *TxPool
	chain        *core.BlockChain
	isValidator  bool
	rpcChannel   chan RPC
	quitChannel  chan struct{}
}

func NewService(opt ServerOpts) (*Server, error) {
	if opt.BlockTime == time.Duration(0) {
		opt.BlockTime = defaultBlockTime
	}

	if opt.RPCDecodeFunc == nil {
		opt.RPCDecodeFunc = DefaultRPCDecodeFunc
	}

	if opt.Logger == nil {
		opt.Logger = log.NewLogfmtLogger(os.Stderr)
		opt.Logger = log.With(opt.Logger, "addr", opt.ID)
	}

	chain, err := core.NewBlockChain(opt.Logger, genesisBlock())
	if err != nil {
		return nil, err
	}

	peerCh := make(chan *TCPPeer)
	tr := NewTCPTransport(opt.ListenAddr, peerCh)
	s := &Server{
		ServerOpts:   opt,
		TCPTransport: tr,
		peerMap:      make(map[net.Addr]*TCPPeer),
		peerCh:       peerCh,
		chain:        chain,
		memTxpool:    NewTxPool(1000),
		isValidator:  opt.PrivateKey != nil,
		rpcChannel:   make(chan RPC, 1024),
		quitChannel:  make(chan struct{}, 1),
	}

	s.TCPTransport.peerCh = peerCh

	if s.RPCProcessor == nil {
		s.RPCProcessor = s
	}

	if s.isValidator {
		go s.ValidatorLoop()
	}
	return s, nil
}

func (s *Server) bootstrapNetwork() {
	for _, addr := range s.SeedNodes {
		fmt.Println("trying to connect to ", addr)

		go func(addr string) {
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				fmt.Printf("could not connect to %+v\n", conn)
				return
			}

			s.peerCh <- &TCPPeer{
				conn: conn,
			}

		}(addr)

	}
}

func (s *Server) Start() {
	s.TCPTransport.Start()

	time.Sleep(1 * time.Second)

	s.bootstrapNetwork()

	s.Logger.Log("msg", "accepting TCP connection on", "addr", s.ListenAddr, "id", s.ID)

needStop:
	for {
		select {
		case peer := <-s.peerCh:
			s.peerMap[peer.conn.RemoteAddr()] = peer

			go peer.readLoop(s.rpcChannel)

			if err := s.sendGetStatusMessage(peer); err != nil {
				s.Logger.Log("err", err)
				continue
			}

			fmt.Printf("new peer => %+v\n", peer)

		case rpc := <-s.rpcChannel:
			msg, err := s.RPCDecodeFunc(rpc)
			if err != nil {
				s.Logger.Log("error", err)
				continue
			}
			if err := s.RPCProcessor.ProcessorMessage(msg); err != nil {
				if err != core.ErrBlockKnown {
					s.Logger.Log("error", err)
				}
			}
		case <-s.quitChannel:
			break needStop
		}
	}

	s.Logger.Log("msg", "Server is shutting down")
}

func (s *Server) ValidatorLoop() {
	ticker := time.NewTicker(s.BlockTime)

	s.Logger.Log(
		"msg",
		"Starting validator loop",
		"blockTime",
		s.BlockTime,
	)

	for {
		<-ticker.C
		s.createNewBlock()
	}
}

func (s *Server) ProcessorMessage(msg *DecodedMessage) error {
	switch t := msg.Data.(type) {
	case *core.Transaction:
		return s.ProcessorTransaction(t)
	case *core.Block:
		return s.ProcessorBlock(t)
	case *GetStatusMessage:
		return s.ProcessorGetStatusMessage(msg.From, t)
	case *StatusMessage:
		// return s.ProcessStatusMessage(msg.From, t)
	case *GetBlocksMessage:
		return s.ProcessGetBlockMessage(msg.From, t)
	}
	return nil
}

func (s *Server) ProcessGetBlockMessage(from net.Addr, data *GetBlocksMessage) error {
	fmt.Printf("got get blocks message =========> %+v\n", data)
	return nil
}

// 接到块同步消息，进行同步操作
// func (s *Server) ProcessStatusMessage(from NetAddr, data *StatusMessage) error {
// 	if data.CurrentHeight <= s.chain.Height() {
// 		// 接到的消息对应的块高度比我这个节点还要低，那么不需要操作了
// 		s.Logger.Log("msg", "cannot sync blockHeight to low",
// 			"my-height", s.chain.Height(),
// 			"remote-height", data.CurrentHeight,
// 			"addr", from)
// 		return nil
// 	}

// 	// 比我的块高度要高，同步搞起
// 	getBlocksMessage := &GetBlocksMessage{
// 		Form: s.chain.Height(),
// 		To:   0,
// 	}
// 	buf := new(bytes.Buffer)
// 	if err := gob.NewEncoder(buf).Encode(getBlocksMessage); err != nil {
// 		return err
// 	}
// 	msg := NewMessage(MessageTypeGetBlocks, buf.Bytes())
// 	return s.Transport.SendMessage(from, msg.Bytes())
// }

// 请求进行区块同步消息处理  这个家伙是后来的，要同步别人
func (s *Server) ProcessorGetStatusMessage(from net.Addr, data *GetStatusMessage) error {
	s.Logger.Log("msg", "received getStatus message", "from", from)
	statusMessage := &StatusMessage{
		CurrentHeight: s.chain.Height(),
		ID:            s.ID,
	}
	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(statusMessage); err != nil {
		return err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	peer := s.peerMap[from]
	msg := NewMessage(MessageTypeStatus, buf.Bytes())

	return peer.Send(msg.Bytes())
}

func (s *Server) ProcessorBlock(block *core.Block) error {
	if err := s.chain.AddBlock(block); err != nil {
		return err
	}
	go s.BroadcastBlock(block)
	return nil
}

func (s *Server) ProcessorTransaction(tx *core.Transaction) error {

	hash := tx.Hash(core.TxHasher{})

	if s.memTxpool.Contains(hash) {
		return nil
	}

	if err := tx.Verify(); err != nil {
		return err
	}

	tx.SetFirstSeen(time.Now().UnixNano())

	// 广播消息
	go s.BroadcastTx(tx)

	s.memTxpool.Add(tx)

	return nil
}

func (s *Server) sendGetStatusMessage(peer *TCPPeer) error {
	var (
		getStatusMsg = new(GetStatusMessage)
		buf          = new(bytes.Buffer)
	)
	if err := gob.NewEncoder(buf).Encode(getStatusMsg); err != nil {
		return err
	}
	msg := NewMessage(MessageTypeGetStatus, buf.Bytes())
	return peer.Send(msg.Bytes())
}

func (s *Server) BroadcastBlock(b *core.Block) error {
	buf := &bytes.Buffer{}
	if err := b.Encode(core.NewGobBlockEncoder(buf)); err != nil {
		return err
	}

	msg := NewMessage(MessageTypeBlock, buf.Bytes())

	return s.Broadcast(msg.Bytes())
}

func (s *Server) BroadcastTx(tr *core.Transaction) error {
	// fmt.Println("进行了广播发送：：：>>>>>>>")
	buf := &bytes.Buffer{}
	if err := tr.Encode(core.NewGobTxEncoder(buf)); err != nil {
		return err
	}
	msg := NewMessage(MessageTypeTx, buf.Bytes())
	return s.Broadcast(msg.Bytes())
}

// 广播交易
func (s *Server) Broadcast(payload []byte) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for netAddr, peer := range s.peerMap {
		if err := peer.Send(payload); err != nil {
			fmt.Printf("peer send error => addr %s [err: %s]\n", netAddr, err)
		}
	}
	return nil
}

func (s *Server) createNewBlock() error {
	currentHeader, err := s.chain.GetHeader(s.chain.Height())
	if err != nil {
		return err
	}

	trs := s.memTxpool.Pending()

	block, err := core.NewBlockFormPreHeader(currentHeader, trs)
	if err != nil {
		return err
	}

	if err := block.Sign(*s.PrivateKey); err != nil {
		return err
	}

	if err := s.chain.AddBlock(block); err != nil {
		return err
	}

	s.memTxpool.ClearPending()

	go s.BroadcastBlock(block)

	return nil
}

func genesisBlock() *core.Block {
	header := &core.Header{
		Version:   1,
		DataHash:  types.Hash{},
		Height:    0,
		Timestamp: 000000,
	}

	b, _ := core.NewBlock(header, nil)
	return b
}
