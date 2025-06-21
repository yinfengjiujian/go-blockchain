package network

import (
	"bytes"
	"os"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

var defaultBlockTime = 5 * time.Second

type ServerOpts struct {
	ID            string
	Logger        log.Logger
	RPCDecodeFunc RPCDecodeFunc
	RPCProcessor  RPCProcessor
	Transports    []Transport
	BlockTime     time.Duration
	PrivateKey    *crypto.PrivateKey
}

type Server struct {
	ServerOpts
	memTxpool   *TxPool
	chain       *core.BlockChain
	isValidator bool
	rpcChannel  chan RPC
	quitChannel chan struct{}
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
		opt.Logger = log.With(opt.Logger, "ID", opt.ID)
	}

	chain, err := core.NewBlockChain(opt.Logger, genesisBlock())
	if err != nil {
		return nil, err
	}
	s := &Server{
		ServerOpts:  opt,
		chain:       chain,
		memTxpool:   NewTxPool(1000),
		isValidator: opt.PrivateKey != nil,
		rpcChannel:  make(chan RPC, 1024),
		quitChannel: make(chan struct{}, 1),
	}

	if s.RPCProcessor == nil {
		s.RPCProcessor = s
	}

	if s.isValidator {
		go s.ValidatorLoop()
	}

	return s, nil
}

func (s *Server) Start() {
	s.initTransports()

needStop:
	for {
		select {
		case rpc := <-s.rpcChannel:
			msg, err := s.RPCDecodeFunc(rpc)
			if err != nil {
				s.Logger.Log("error", err)
			}
			if err := s.RPCProcessor.ProcessorMessage(msg); err != nil {
				s.Logger.Log("error", err)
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
	}
	return nil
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

	// s.Logger.Log(
	// 	"msg", "adding new tx to mempool",
	// 	"hash", hash,
	// 	"mempoolPending", s.memTxpool.PendingCount(),
	// )

	// 广播消息
	go s.BroadcastTx(tx)

	s.memTxpool.Add(tx)

	return nil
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

func (s *Server) Broadcast(payload []byte) error {
	for _, tr := range s.Transports {
		if err := tr.Broadcast(payload); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) startTransport(transport Transport) {
	for rpc := range transport.Consume() {
		s.rpcChannel <- rpc
	}
}

func (s *Server) initTransports() {
	// 循环所有的Transport对象，开启携程
	for _, transport := range s.Transports {
		go s.startTransport(transport)
	}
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
