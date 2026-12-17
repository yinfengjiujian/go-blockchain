package network

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/api"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

const (
	defaultBlockTime    = 2 * time.Second
	defaultSyncInterval = 500 * time.Millisecond
	maxSyncBatchSize    = uint32(20)
)

type ServerOpts struct {
	APIListenAddr     string
	SeedNodes         []string
	ID                string
	ChainID           *big.Int
	ChainName         string
	NativeSymbol      string
	Logger            log.Logger
	ListenAddr        string
	DataDir           string
	Store             core.Storage
	Genesis           *core.Block
	GenesisAllocation map[types.Address]*big.Int
	Validators        []crypto.PublicKey
	FaucetKey         *crypto.PrivateKey
	RPCDecodeFunc     RPCDecodeFunc
	RPCProcessor      RPCProcessor
	BlockTime         time.Duration
	MinGasPrice       *big.Int
	TokenCreateFee    *big.Int
	PrivateKey        *crypto.PrivateKey
}

type Server struct {
	ServerOpts
	mu            sync.RWMutex
	blockMu       sync.Mutex
	peerMap       map[net.Addr]*TCPPeer
	seedPeers     map[string]net.Addr
	syncTargets   map[string]uint32
	maxPeerHeight uint32
	peerCh        chan *TCPPeer
	peerLeaveCh  chan *TCPPeer
	TCPTransport *TCPTransport
	memTxpool    *TxPool
	Chain        *core.BlockChain
	isValidator  bool
	rpcChannel   chan RPC
	quitChannel  chan struct{}
	stopOnce     sync.Once
	txChan       chan *core.Transaction
	apiServer    *api.ServiceAPI
	startTime    time.Time
}

func NewService(opt ServerOpts) (*Server, error) {
	if opt.BlockTime == time.Duration(0) {
		opt.BlockTime = defaultBlockTime
	}
	if opt.ChainID == nil || opt.ChainID.Sign() <= 0 {
		opt.ChainID = big.NewInt(13370)
	}
	if opt.ChainName == "" {
		opt.ChainName = "duanBlock Testnet"
	}
	if opt.NativeSymbol == "" {
		opt.NativeSymbol = "DUAN"
	}
	if opt.MinGasPrice == nil {
		opt.MinGasPrice = big.NewInt(1_000_000_000) // 1 Gwei minimum
	}
	if opt.TokenCreateFee == nil {
		oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
		opt.TokenCreateFee = new(big.Int).Mul(big.NewInt(10), oneCoin) // 10 DUAN token creation fee
	}

	if opt.RPCDecodeFunc == nil {
		opt.RPCDecodeFunc = DefaultRPCDecodeFunc
	}

	if opt.Logger == nil {
		opt.Logger = log.NewLogfmtLogger(os.Stderr)
		opt.Logger = log.With(opt.Logger, "node", opt.ID)
	}

	store := opt.Store
	if store == nil && opt.DataDir != "" {
		dbPath := filepath.Join(opt.DataDir, "chain.db")
		boltStore, err := core.NewBoltStore(dbPath)
		if err != nil {
			return nil, fmt.Errorf("init disk storage at %s: %w", dbPath, err)
		}
		store = boltStore
		opt.Logger.Log("msg", "initialized bbolt disk storage", "path", dbPath)
	}
	if store == nil {
		store = core.NewMemoryStore()
	}

	genesis := opt.Genesis
	if genesis == nil {
		genesis = DefaultGenesisBlock()
	}

	chain, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:            opt.Logger,
		Genesis:           genesis,
		Store:             store,
		Validators:        opt.Validators,
		GenesisAllocation: opt.GenesisAllocation,
		ChainID:           opt.ChainID,
		BlockInterval:     opt.BlockTime,
		MinGasPrice:       opt.MinGasPrice,
		TokenCreateFee:    opt.TokenCreateFee,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}

	txChan := make(chan *core.Transaction, 1000)

	var serverApi *api.ServiceAPI
	if len(opt.APIListenAddr) > 0 {
		cfg := &api.ServerConfig{
			Logger:       opt.Logger,
			ListenAddr:   opt.APIListenAddr,
			NodeID:       opt.ID,
			ChainName:    opt.ChainName,
			NativeSymbol: opt.NativeSymbol,
			DataDir:      opt.DataDir,
			FaucetKey:    opt.FaucetKey,
		}
		serverApi = api.NewServerAPI(*cfg, chain, txChan)
		go func() {
			if err := serverApi.StartAPI(); err != nil && err != http.ErrServerClosed {
				opt.Logger.Log("msg", "HTTP API server stopped", "err", err)
			}
		}()
		opt.Logger.Log("msg", "HTTP/RPC API server running", "port", opt.APIListenAddr)
	}

	peerCh := make(chan *TCPPeer, 32)
	peerLeaveCh := make(chan *TCPPeer, 32)
	tr := NewTCPTransport(opt.ListenAddr, peerCh)
	s := &Server{
		ServerOpts:   opt,
		TCPTransport: tr,
		peerMap:      make(map[net.Addr]*TCPPeer),
		seedPeers:    make(map[string]net.Addr),
		syncTargets:  make(map[string]uint32),
		peerCh:       peerCh,
		peerLeaveCh:  peerLeaveCh,
		Chain:        chain,
		memTxpool:    NewTxPool(1000),
		isValidator:  opt.PrivateKey != nil,
		rpcChannel:   make(chan RPC, 1024),
		quitChannel:  make(chan struct{}),
		txChan:       txChan,
		apiServer:    serverApi,
		startTime:    time.Now(),
	}

	if s.RPCProcessor == nil {
		s.RPCProcessor = s
	}

	return s, nil
}

// DefaultGenesisBlock creates a deterministic genesis block shared across all nodes.
func DefaultGenesisBlock() *core.Block {
	genesisKey := crypto.NewPrivateKeyFromSeed("duanBlock-deterministic-genesis-v2")
	dataHash, _ := core.CalculateDataHash(nil)
	header := &core.Header{
		Version:   1,
		DataHash:  dataHash,
		Height:    0,
		Timestamp: 1700000000000000000,
	}

	b, _ := core.NewBlock(header, nil)
	if err := b.Sign(genesisKey); err != nil {
		panic(err)
	}
	return b
}

func (s *Server) dialSeed(addr string) {
	if addr == "" || addr == s.ListenAddr {
		return
	}
	s.mu.RLock()
	existingAddr, already := s.seedPeers[addr]
	if already {
		if _, ok := s.peerMap[existingAddr]; ok {
			s.mu.RUnlock()
			return
		}
	}
	s.mu.RUnlock()

	go func() {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			return
		}
		peer := &TCPPeer{
			conn:     conn,
			outgoing: true,
		}
		s.mu.Lock()
		s.seedPeers[addr] = conn.RemoteAddr()
		s.mu.Unlock()
		select {
		case s.peerCh <- peer:
		case <-s.quitChannel:
			_ = conn.Close()
		}
	}()
}

func (s *Server) bootstrapNetwork() {
	for _, addr := range s.SeedNodes {
		s.dialSeed(addr)
	}
}

func (s *Server) reconnectLoop() {
	if len(s.SeedNodes) == 0 {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.bootstrapNetwork()
		case <-s.quitChannel:
			return
		}
	}
}

func (s *Server) Start() {
	if err := s.TCPTransport.Start(); err != nil {
		s.Logger.Log("msg", "failed to start TCP transport", "err", err)
		return
	}

	if s.isValidator {
		go s.ValidatorLoop()
	}

	time.Sleep(250 * time.Millisecond)
	s.bootstrapNetwork()
	go s.reconnectLoop()

	s.Logger.Log("msg", "node started", "listen", s.ListenAddr, "height", s.Chain.Height())

needStop:
	for {
		select {
		case peer := <-s.peerCh:
			addr := peer.conn.RemoteAddr()
			s.mu.Lock()
			s.peerMap[addr] = peer
			s.mu.Unlock()

			go peer.readLoop(s.rpcChannel, s.peerLeaveCh)

			if err := s.sendGetStatusMessage(peer); err != nil {
				s.Logger.Log("msg", "failed to send getStatus", "addr", addr, "err", err)
				continue
			}

			s.Logger.Log("msg", "peer connected", "outgoing", peer.outgoing, "addr", addr)

		case peer := <-s.peerLeaveCh:
			if peer != nil && peer.conn != nil {
				addr := peer.conn.RemoteAddr()
				s.mu.Lock()
				delete(s.peerMap, addr)
				delete(s.syncTargets, addr.String())
				for seed, remAddr := range s.seedPeers {
					if remAddr == addr {
						delete(s.seedPeers, seed)
					}
				}
				s.mu.Unlock()
				s.Logger.Log("msg", "peer disconnected", "addr", addr)
			}

		case tx := <-s.txChan:
			if err := s.ProcessorTransaction(tx); err != nil {
				s.Logger.Log("msg", "process tx failed", "err", err)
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
}

func (s *Server) Stop() {
	s.stopOnce.Do(func() {
		close(s.quitChannel)
		_ = s.TCPTransport.Close()

		if s.apiServer != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.apiServer.Shutdown(ctx)
			cancel()
		}

		s.mu.Lock()
		for addr, peer := range s.peerMap {
			_ = peer.Close()
			delete(s.peerMap, addr)
		}
		s.mu.Unlock()

		if err := s.Chain.Close(); err != nil {
			s.Logger.Log("msg", "error closing blockchain storage", "err", err)
		}
	})
}

func (s *Server) IsSyncing() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.syncTargets) > 0 || s.Chain.Height() < s.maxPeerHeight
}

func (s *Server) ValidatorLoop() {
	pollInterval := s.BlockTime / 4
	if pollInterval < 100*time.Millisecond {
		pollInterval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	s.Logger.Log(
		"msg", "starting PoA validator loop",
		"blockTime", s.BlockTime,
		"validator", s.PrivateKey.PublicKey().Address().Hex(),
	)

	for {
		select {
		case <-ticker.C:
			// Give peers a brief window after startup to exchange status before producing,
			// and never produce competing blocks while catching up to a higher peer.
			if time.Since(s.startTime) < 2*time.Second || s.IsSyncing() {
				continue
			}

			curHeight := s.Chain.Height()
			prevHeader, err := s.Chain.GetHeader(curHeight)
			if err != nil {
				continue
			}

			nextHeight := curHeight + 1
			offset := s.Chain.ValidatorSlotOffset(nextHeight, s.PrivateKey.PublicKey())
			if offset < 0 {
				continue
			}

			// Avoid genesis past-timestamp stampede at startup: reference local startTime when height==0.
			refTime := time.Unix(0, prevHeader.Timestamp)
			if curHeight == 0 && refTime.Before(s.startTime) {
				refTime = s.startTime
			}

			requiredDelay := time.Duration(offset+1) * s.BlockTime
			if time.Since(refTime) < requiredDelay {
				continue
			}

			if err := s.createNewBlock(); err != nil {
				if err != core.ErrBlockKnown {
					s.Logger.Log("msg", "failed to create block", "err", err)
				}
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
		return s.ProcessorBlock(msg.From, data)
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
	ourHeight := s.Chain.Height()
	if data.Form > ourHeight {
		return nil
	}

	endHeight := data.To
	if endHeight == 0 || endHeight > ourHeight {
		endHeight = ourHeight
	}
	if endHeight-data.Form+1 > maxSyncBatchSize {
		endHeight = data.Form + maxSyncBatchSize - 1
	}

	blocks := make([]*core.Block, 0, endHeight-data.Form+1)
	for i := data.Form; i <= endHeight; i++ {
		block, err := s.Chain.GetBlock(i)
		if err != nil {
			return err
		}
		blocks = append(blocks, block)
	}

	s.Logger.Log("msg", "sending blocks batch", "to", from, "fromHeight", data.Form, "toHeight", endHeight, "count", len(blocks))

	blocksMsg := &BlocksMessage{
		Blocks: blocks,
	}

	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(blocksMsg); err != nil {
		return err
	}

	s.mu.RLock()
	peer, ok := s.peerMap[from]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("peer %s not known", from)
	}

	msg := NewMessage(MessageTypeBlocks, buf.Bytes())
	return peer.Send(msg.Bytes())
}

func (s *Server) ProcessBlocksMessage(from net.Addr, data *BlocksMessage) error {
	s.Logger.Log("msg", "received blocks batch", "from", from, "count", len(data.Blocks))

	s.blockMu.Lock()
	defer s.blockMu.Unlock()

	addedHashes := make([]types.Hash, 0)
	for _, block := range data.Blocks {
		if err := s.Chain.AddBlock(block); err != nil {
			if err == core.ErrBlockKnown {
				continue
			}
			s.Logger.Log("msg", "adding synced block error", "height", block.Height, "err", err)
			break
		}
		for _, tx := range block.Transactions {
			addedHashes = append(addedHashes, tx.Hash(core.TxHasher{}))
		}
	}
	if len(addedHashes) > 0 {
		s.memTxpool.RemovePending(addedHashes...)
	}
	return nil
}

func (s *Server) ProcessStatusMessage(from net.Addr, data *StatusMessage) error {
	ourHeight := s.Chain.Height()
	s.Logger.Log("msg", "received status message", "from", from, "remote-height", data.CurrentHeight, "my-height", ourHeight)

	if data.CurrentHeight <= ourHeight {
		return nil
	}

	peerKey := from.String()
	s.mu.Lock()
	if data.CurrentHeight > s.maxPeerHeight {
		s.maxPeerHeight = data.CurrentHeight
	}
	prevTarget, alreadySyncing := s.syncTargets[peerKey]
	if data.CurrentHeight > prevTarget {
		s.syncTargets[peerKey] = data.CurrentHeight
	}
	s.mu.Unlock()

	if !alreadySyncing {
		go s.requestBlocksLoop(from)
	}

	return nil
}

func (s *Server) ProcessorGetStatusMessage(from net.Addr, data *GetStatusMessage) error {
	statusMessage := &StatusMessage{
		CurrentHeight: s.Chain.Height(),
		ID:            s.ID,
	}
	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(statusMessage); err != nil {
		return err
	}

	s.mu.RLock()
	peer, ok := s.peerMap[from]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("peer %s not known", from)
	}
	msg := NewMessage(MessageTypeStatus, buf.Bytes())
	return peer.Send(msg.Bytes())
}

func (s *Server) ProcessorBlock(from net.Addr, block *core.Block) error {
	s.blockMu.Lock()
	ourHeight := s.Chain.Height()
	if block.Height > ourHeight+1 && from != nil {
		s.blockMu.Unlock()
		return s.ProcessStatusMessage(from, &StatusMessage{CurrentHeight: block.Height})
	}
	err := s.Chain.AddBlock(block)
	if err != nil {
		s.blockMu.Unlock()
		return err
	}

	txHashes := make([]types.Hash, len(block.Transactions))
	for i, tx := range block.Transactions {
		txHashes[i] = tx.Hash(core.TxHasher{})
	}
	s.memTxpool.RemovePending(txHashes...)
	s.blockMu.Unlock()

	go s.BroadcastBlock(block)
	return nil
}

func (s *Server) ProcessorTransaction(tx *core.Transaction) error {
	hash := tx.Hash(core.TxHasher{})

	if s.memTxpool.Contains(hash) {
		return nil
	}

	if err := s.Chain.ValidateTxForPool(tx); err != nil {
		return err
	}

	tx.SetFirstSeen(time.Now().UnixNano())
	s.memTxpool.Add(tx)

	go s.BroadcastTx(tx)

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

func (s *Server) Broadcast(payload []byte) error {
	s.mu.RLock()
	peers := make(map[net.Addr]*TCPPeer, len(s.peerMap))
	for addr, peer := range s.peerMap {
		peers[addr] = peer
	}
	s.mu.RUnlock()

	for addr, peer := range peers {
		if peer == nil || peer.conn == nil {
			continue
		}
		if err := peer.Send(payload); err != nil {
			s.Logger.Log("msg", "broadcast error", "peer", addr, "err", err)
		}
	}
	return nil
}

func (s *Server) createNewBlock() error {
	s.blockMu.Lock()
	defer s.blockMu.Unlock()

	curHeight := s.Chain.Height()
	currentHeader, err := s.Chain.GetHeader(curHeight)
	if err != nil {
		return err
	}

	candidates := s.memTxpool.Pending()
	if len(candidates) > 200 {
		candidates = candidates[:200]
	}
	validTxs, dropHashes := s.Chain.FilterExecutableTxs(candidates, curHeight+1, s.PrivateKey.PublicKey().Address())

	block, err := core.NewBlockFormPreHeader(currentHeader, validTxs)
	if err != nil {
		return err
	}

	if err := block.Sign(*s.PrivateKey); err != nil {
		return err
	}

	if err := s.Chain.AddBlock(block); err != nil {
		return err
	}

	toRemove := make([]types.Hash, 0, len(validTxs)+len(dropHashes))
	for _, tx := range validTxs {
		toRemove = append(toRemove, tx.Hash(core.TxHasher{}))
	}
	toRemove = append(toRemove, dropHashes...)
	if len(toRemove) > 0 {
		s.memTxpool.RemovePending(toRemove...)
	}

	go s.BroadcastBlock(block)

	return nil
}

func (s *Server) requestBlocksLoop(from net.Addr) {
	peerKey := from.String()
	defer func() {
		s.mu.Lock()
		delete(s.syncTargets, peerKey)
		s.mu.Unlock()
	}()

	ticker := time.NewTicker(defaultSyncInterval)
	defer ticker.Stop()

	for {
		ourHeight := s.Chain.Height()

		s.mu.RLock()
		targetHeight, hasTarget := s.syncTargets[peerKey]
		peer, hasPeer := s.peerMap[from]
		s.mu.RUnlock()

		if !hasPeer || !hasTarget || ourHeight >= targetHeight {
			s.Logger.Log("msg", "block sync caught up", "height", ourHeight, "target", targetHeight)
			return
		}

		toHeight := ourHeight + maxSyncBatchSize
		if toHeight > targetHeight {
			toHeight = targetHeight
		}

		s.Logger.Log("msg", "requesting blocks batch", "fromHeight", ourHeight+1, "toHeight", toHeight, "target", targetHeight)

		getBlocksMessage := &GetBlocksMessage{
			Form: ourHeight + 1,
			To:   toHeight,
		}

		buf := new(bytes.Buffer)
		if err := gob.NewEncoder(buf).Encode(getBlocksMessage); err != nil {
			return
		}

		msg := NewMessage(MessageTypeGetBlocks, buf.Bytes())
		if err := peer.Send(msg.Bytes()); err != nil {
			s.Logger.Log("msg", "failed to send GetBlocks", "err", err, "peer", from)
			return
		}

		select {
		case <-ticker.C:
		case <-s.quitChannel:
			return
		}
	}
}
