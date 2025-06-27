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
	"github.com/yinfengjiujian/blockChain/api"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

var (
	defaultBlockTime = 5 * time.Second
	prevaKey         = crypto.GeneratePrivateKey()
)

type ServerOpts struct {
	APIListenAddr string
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
	txChan       chan *core.Transaction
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

	// channel being used to communicate between this JSON RPC server
	// and the node that will process this message
	txChan := make(chan *core.Transaction, 1000)

	if len(opt.APIListenAddr) > 0 {
		cfg := &api.ServerConfig{
			Logger:     opt.Logger,
			ListenAddr: opt.APIListenAddr,
		}
		serverApi := api.NewServerAPI(*cfg, chain, txChan)
		go serverApi.StartAPI()
		opt.Logger.Log("msg", "JSON API Server running", "port:", opt.APIListenAddr)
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
		txChan:       txChan,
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
				conn:     conn,
				outgoing: true,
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
			addr := peer.conn.RemoteAddr()
			s.mu.Lock()
			s.peerMap[addr] = peer
			s.mu.Unlock()

			go peer.readLoop(s.rpcChannel)

			if err := s.sendGetStatusMessage(peer); err != nil {
				s.Logger.Log("msg", "failed to send getStatus", "addr", addr, "err", err)
				continue
			}

			s.Logger.Log("msg", "peer added to the server", "outgoing", peer.outgoing,
				"addr", peer.conn.RemoteAddr())
		case tx := <-s.txChan:
			if err := s.ProcessorTransaction(tx); err != nil {
				s.Logger.Log("process Tx error", err)
			}
		case rpc := <-s.rpcChannel:
			msg, err := s.RPCDecodeFunc(rpc)
			if err != nil {
				s.Logger.Log("msg", "failed to decode RPC", "err", err)
				continue
			}
			if err := s.RPCProcessor.ProcessorMessage(msg); err != nil {
				if err != core.ErrBlockKnown {
					s.Logger.Log("msg", "failed to process RPC message", "err", err)
				}
			}
		case <-s.quitChannel:
			s.Logger.Log("msg", "server shutting down")
			break needStop
		}
	}

	s.Logger.Log("msg", "Server is shutting down")
}

func (s *Server) ValidatorLoop() {
	ticker := time.NewTicker(s.BlockTime)
	defer ticker.Stop()

	s.Logger.Log(
		"msg",
		"Starting validator loop",
		"blockTime",
		s.BlockTime,
	)

	for {
		select {
		case <-ticker.C:
			if err := s.createNewBlock(); err != nil {
				s.Logger.Log("msg", "failed to create block", "err", err)
			}
		case <-s.quitChannel:
			s.Logger.Log("msg", "validator loop exiting")
			return
		}
	}
}

func (s *Server) ProcessorMessage(msg *DecodedMessage) error {
	switch data := msg.Data.(type) {
	case *core.Transaction:
		return s.ProcessorTransaction(data)
	case *core.Block:
		return s.ProcessorBlock(data)
	case *GetStatusMessage:
		return s.ProcessorGetStatusMessage(msg.From, data)
	case *StatusMessage:
		return s.ProcessStatusMessage(msg.From, data)
	case *GetBlocksMessage:
		return s.ProcessGetBlocksMessage(msg.From, data)
	case *BlocksMessage:
		return s.ProcessBlocksMessage(msg.From, data)
	default:
		return fmt.Errorf("unknown message type: %T", data)
	}
}

func (s *Server) ProcessGetBlocksMessage(from net.Addr, data *GetBlocksMessage) error {
	s.Logger.Log("msg", "received getBlocks message", "from", from)

	var (
		blocks    = []*core.Block{}
		ourHeight = s.chain.Height()
	)
	if data.To == 0 {
		for i := data.Form; i <= ourHeight; i++ {
			block, err := s.chain.GetBlock(i)
			if err != nil {
				return err
			}
			blocks = append(blocks, block)
		}
	}

	blocksMsg := &BlocksMessage{
		Blocks: blocks,
	}

	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(blocksMsg); err != nil {
		return err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	msg := NewMessage(MessageTypeBlocks, buf.Bytes())
	peer, ok := s.peerMap[from]
	if !ok {
		return fmt.Errorf("peer %s not known", peer.conn.RemoteAddr())
	}

	return peer.Send(msg.Bytes())
}

func (s *Server) ProcessBlocksMessage(from net.Addr, data *BlocksMessage) error {
	s.Logger.Log("msg", "received blocks message", "from", from)
	s.mu.Lock()
	defer s.mu.Unlock()

	for index, block := range data.Blocks {
		if err := s.chain.AddBlock(block); err != nil {
			fmt.Printf("adding  block error (%v) with %+v\n", index, err)
			continue
		}
	}
	return nil
}

// 接到块同步消息，进行同步操作
func (s *Server) ProcessStatusMessage(from net.Addr, data *StatusMessage) error {
	s.Logger.Log("msg", "received status message", "from", from)

	if data.CurrentHeight <= s.chain.Height() {
		// 接到的消息对应的块高度比我这个节点还要低，那么不需要操作了
		s.Logger.Log("msg", "cannot sync blockHeight to low",
			"my-height", s.chain.Height(),
			"remote-height", data.CurrentHeight,
			"addr", from)
		return nil
	}

	go s.requestBlocksLoop(from)

	return nil
}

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
	peer, ok := s.peerMap[from]
	if !ok {
		return fmt.Errorf("peer %s not known", peer.conn.RemoteAddr())
	}
	msg := NewMessage(MessageTypeStatus, buf.Bytes())

	return peer.Send(msg.Bytes())
}

func (s *Server) ProcessorBlock(block *core.Block) error {
	s.mu.Lock()
	defer s.mu.Unlock()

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
	peers := make(map[net.Addr]*TCPPeer, len(s.peerMap))
	for addr, peer := range s.peerMap {
		peers[addr] = peer
	}
	s.mu.RUnlock()

	for addr, peer := range peers {
		// 发送前判断连接是否已经关闭（防御性）
		if peer.conn == nil {
			continue
		}

		if err := peer.Send(payload); err != nil {
			s.Logger.Log("msg", "broadcast error, removing peer", "peer", addr, "err", err)
		}
	}
	return nil
}

func (s *Server) createNewBlock() error {
	s.mu.Lock()
	defer s.mu.Unlock()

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
	if err := b.Sign(prevaKey); err != nil {
		panic(err)
	}
	return b
}

// TODO: Find a way to make sure we dont keep syncing when we are at the highest
// block height in the network.
func (s *Server) requestBlocksLoop(peer net.Addr) error {
	ticker := time.NewTicker(3 * time.Second)

	s.mu.RLock()
	peers := make(map[net.Addr]*TCPPeer, len(s.peerMap))
	for addr, peer := range s.peerMap {
		peers[addr] = peer
	}
	s.mu.RUnlock()

	for {
		ourHeight := s.chain.Height()

		s.Logger.Log("msg", "requesting new blocks", "requesting-height", ourHeight+1)

		// In this case we are 100% sure that the node has blocks heigher than us.
		getBlocksMessage := &GetBlocksMessage{
			Form: ourHeight + 1,
			To:   0,
		}

		buf := new(bytes.Buffer)
		if err := gob.NewEncoder(buf).Encode(getBlocksMessage); err != nil {
			return err
		}

		msg := NewMessage(MessageTypeGetBlocks, buf.Bytes())
		peer, ok := peers[peer]
		if !ok {
			return fmt.Errorf("peer %s not known", peer.conn.RemoteAddr())
		}

		if err := peer.Send(msg.Bytes()); err != nil {
			s.Logger.Log("error", "failed to send to peer", "err", err, "peer", peer)
		}

		<-ticker.C
	}
}
