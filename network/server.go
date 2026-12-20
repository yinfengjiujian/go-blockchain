package network

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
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
	defaultBlockTime    = 2 * time.Second        // 默认 PoA 出块间隔（2 秒）
	defaultSyncInterval = 500 * time.Millisecond // 区块同步超时退避重试间隔（正常由 syncWakeCh 事件驱动立刻拉取下一批）
	maxSyncBatchSize    = uint32(50)             // 单次同步请求最多拉取的区块数量上限
	maxHeaderBatchSize  = uint32(200)            // 单次分叉回溯最多请求的区块头数量上限
	maxPeers            = 64                     // 允许同时保持的最大 P2P 对等节点连接数
	maxPeersPerIP       = 16                     // 单个远端 IP 允许建立的最大连接数（防止单机连接洪水）
)

// ServerOpts 封装启动单个区块链节点 Server 所需的全部配置参数。
type ServerOpts struct {
	APIListenAddr     string                     // HTTP / Ethereum JSON-RPC / 浏览器 UI 监听地址
	SeedNodes         []string                   // 初始引导种子节点 P2P TCP 地址列表
	ID                string                     // 节点可读标识 ID（如 node0）
	ChainID           *big.Int                   // 链 ID（默认 13370）
	ChainName         string                     // 链名称（用于前端展示与元信息）
	NativeSymbol      string                     // 原生代币符号（默认 DUAN）
	Logger            log.Logger                 // 结构化日志记录器
	ListenAddr        string                     // P2P TCP 服务监听地址
	DataDir           string                     // bbolt 持久化数据库存储根目录（为空则纯内存模式）
	Store             core.Storage               // 自定义持久化存储接口（可选）
	Genesis           *core.Block                // 创世区块（为空则使用 DefaultGenesisBlock）
	GenesisAllocation map[types.Address]*big.Int // 创世初始账户余额分配表
	Validators        []crypto.PublicKey         // PoA 授权验证者公钥列表
	FaucetKey         *crypto.PrivateKey         // 水龙头私钥（用于 Web UI 领水接口）
	RPCDecodeFunc     RPCDecodeFunc              // P2P RPC 解码函数（默认 DefaultRPCDecodeFunc）
	RPCProcessor      RPCProcessor               // P2P 解码后消息的处理器（默认为 Server 自身）
	BlockTime         time.Duration              // PoA 出块周期
	MinGasPrice       *big.Int                   // 节点接受交易的最低 Gas 单价（Wei）
	TokenCreateFee    *big.Int                   // 创建代币需扣除的手续费（Wei）
	PrivateKey        *crypto.PrivateKey         // 本节点验证者私钥（非 nil 表示该节点参与 PoA 出块）
}

// Server 表示一个完整的全节点或验证者节点服务，协调 P2P 网络、交易池、链状态机、PoA 出块循环与 HTTP API。
type Server struct {
	ServerOpts
	mu            sync.RWMutex           // 保护 peerMap、seedPeers、syncTargets 与 peerHeights 的读写锁
	blockMu       sync.Mutex             // 串行化区块产出与区块同步写入的互斥锁
	peerMap       map[net.Addr]*TCPPeer  // 当前已连接的对等节点表
	seedPeers     map[string]net.Addr    // 种子节点拨号地址 -> 当前已连接远端地址的映射
	syncTargets   map[string]uint32      // 各对等节点正在同步的目标高度（key 为 peer.String()）
	peerHeights   map[net.Addr]uint32    // 各在线已校验节点的最新汇报高度（断线立即清理，避免永久卡在同步态）
	syncWakeCh    chan struct{}          // 同步批次提交后的事件唤醒通道（实现无等待连续拉取）
	peerCh        chan *TCPPeer          // 新建立（入站/出站）对等节点的接收通道
	peerLeaveCh   chan *TCPPeer          // 断开连接的对等节点清理通道
	TCPTransport  *TCPTransport          // 底层 TCP 监听传输层
	memTxpool     *TxPool                // 内存待打包交易池
	Chain         *core.BlockChain       // 本地区块链账本与状态机实例
	isValidator   bool                   // 标识本节点是否具备验证者出块身份
	rpcChannel    chan RPC               // 汇总所有 TCPPeer 读循环投递的 RPC 消息通道
	quitChannel   chan struct{}          // 节点优雅停机信号通道
	stopOnce      sync.Once              // 确保 Stop() 仅执行一次资源释放
	txChan        chan *core.Transaction // HTTP/JSON-RPC 注入新交易的内部通道
	apiServer     *api.ServiceAPI        // 内嵌 HTTP/JSON-RPC/WebUI API 服务实例
	startTime     time.Time              // 节点启动时间戳（用于冷启动保护窗口期判断）

	forkMu        sync.Mutex             // 保护分叉重组状态与临时响应通道的互斥锁
	resolvingFork bool                   // 标识当前是否正在执行分叉回溯与链重组
	forkPeer      net.Addr               // 当前分叉重组选定的目标对等节点地址
	forkHeadersCh chan []*core.Header    // 分叉回溯阶段接收区块头批次的临时通道
	forkBlocksCh  chan []*core.Block     // 分叉重组阶段接收替代区块批次的临时通道
	loopWG        sync.WaitGroup         // 跟踪主循环与后台协程退出，保证 Stop() 安全关闭存储
}

// NewService 根据 ServerOpts 初始化存储、区块链账本、HTTP API 服务、TCP 传输层与交易池，返回就绪的 Server。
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
	memTxpool := NewTxPool(1000)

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
		serverApi.PendingNonceFn = func(addr types.Address) uint64 {
			return memTxpool.PendingNonce(addr, chain.AccountState.GetNonce(addr))
		}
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
		peerHeights:  make(map[net.Addr]uint32),
		syncWakeCh:   make(chan struct{}, 1),
		peerCh:       peerCh,
		peerLeaveCh:  peerLeaveCh,
		Chain:        chain,
		memTxpool:    memTxpool,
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

// DefaultGenesisBlock 构造所有节点共享的确定性默认创世区块（高度 0，固定时间戳与种子签名）。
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

// dialSeed 异步向单个种子节点发起 TCP 拨号连接（若已存在活跃连接或目标为自身则跳过）。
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

// bootstrapNetwork 遍历所有配置的 SeedNodes 并发起出站 P2P 连接。
func (s *Server) bootstrapNetwork() {
	for _, addr := range s.SeedNodes {
		s.dialSeed(addr)
	}
}

// reconnectLoop 每隔 5 秒检查并重连断开的种子节点，维持 P2P 网络拓扑连通性。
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

// Start 启动节点主事件循环：开启 TCP 传输层、PoA 出块协程、种子节点重连协程，
// 并持续处理节点上下线、API 新交易注入、P2P RPC 消息及停机信号。
func (s *Server) Start() {
	s.loopWG.Add(1)
	defer s.loopWG.Done()

	if err := s.TCPTransport.Start(); err != nil {
		s.Logger.Log("msg", "failed to start TCP transport", "err", err)
		return
	}

	if s.isValidator {
		s.loopWG.Add(1)
		go func() {
			defer s.loopWG.Done()
			s.ValidatorLoop()
		}()
	}

	time.Sleep(250 * time.Millisecond)
	s.bootstrapNetwork()
	s.loopWG.Add(1)
	go func() {
		defer s.loopWG.Done()
		s.reconnectLoop()
	}()

	s.Logger.Log("msg", "node started", "listen", s.ListenAddr, "height", s.Chain.Height())

needStop:
	for {
		select {
		case peer := <-s.peerCh:
			addr := peer.conn.RemoteAddr()
			remoteIP := extractHostIP(addr)

			s.mu.Lock()
			if len(s.peerMap) >= maxPeers || (remoteIP != "" && s.countPeersForIPLocked(remoteIP) >= maxPeersPerIP) {
				s.mu.Unlock()
				_ = peer.Close()
				s.Logger.Log("msg", "rejected peer due to connection limit", "addr", addr, "ip", remoteIP)
				continue
			}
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
				delete(s.peerHeights, addr)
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
				if !errors.Is(err, core.ErrBlockKnown) {
					s.Logger.Log("msg", "failed to process RPC message", "err", err)
				}
			}

		case <-s.quitChannel:
			s.Logger.Log("msg", "server shutting down")
			break needStop
		}
	}
}

// Stop 优雅关闭节点：发出停机信号、关闭 TCP 传输层与 HTTP API 服务、断开所有对等节点并关闭 bbolt 存储。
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
			delete(s.peerHeights, addr)
		}
		s.mu.Unlock()

		s.loopWG.Wait()

		if err := s.Chain.Close(); err != nil {
			s.Logger.Log("msg", "error closing blockchain storage", "err", err)
		}
	})
}

// IsSyncing 判断当前节点是否正在追赶在线对等节点的更高区块或正在执行分叉重组（用于同步期间暂停本地出块）。
func (s *Server) IsSyncing() bool {
	curHeight := s.Chain.Height()
	s.mu.RLock()
	syncing := len(s.syncTargets) > 0
	if !syncing {
		for addr, h := range s.peerHeights {
			if _, alive := s.peerMap[addr]; alive && h > curHeight {
				syncing = true
				break
			}
		}
	}
	s.mu.RUnlock()
	return syncing || s.isResolvingFork()
}

// isResolvingFork 线程安全地返回当前是否正处于分叉重组流程中。
func (s *Server) isResolvingFork() bool {
	s.forkMu.Lock()
	defer s.forkMu.Unlock()
	return s.resolvingFork
}

// ValidatorLoop 是 PoA 验证者出块主循环：按 BlockTime/4 周期轮询，
// 计算当前节点在下一高度的顺位偏移量（0=主出块，>0=超时补位），并在满足时间间隔且未处于同步状态时触发出块。
func (s *Server) ValidatorLoop() {
	pollInterval := s.BlockTime / 4
	if pollInterval > 200*time.Millisecond {
		pollInterval = 200 * time.Millisecond
	}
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

	wakeRef := s.startTime
	lastTick := time.Now()

	for {
		select {
		case <-ticker.C:
			now := time.Now()
			// 若系统刚从休眠/挂起恢复（相邻 tick 跨度异常超过 2 个出块周期），重置本地基准时间避免多节点同时超时抢块导致分叉
			if now.Sub(lastTick) > 2*s.BlockTime {
				wakeRef = now
				s.Logger.Log("msg", "detected clock/sleep jump, resetting PoA reference time", "gap", now.Sub(lastTick).String())
			}
			lastTick = now

			// 启动初期留出状态握手窗口，且同步/分叉重组期间禁止出块
			if time.Since(wakeRef) < 2*time.Second || s.IsSyncing() {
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

			// 无论当前处于创世还是任意历史高度，若上一块时间戳早于本地启动或唤醒基准时间，均以 wakeRef 为准，彻底防止重启/唤醒后全员同时出块分叉
			refTime := time.Unix(0, prevHeader.Timestamp)
			if refTime.Before(wakeRef) {
				refTime = wakeRef
			}

			requiredDelay := time.Duration(offset+1) * s.BlockTime
			if time.Since(refTime) < requiredDelay {
				continue
			}

			if err := s.createNewBlock(); err != nil {
				if !errors.Is(err, core.ErrBlockKnown) {
					s.Logger.Log("msg", "failed to create block", "err", err)
				}
			}
		case <-s.quitChannel:
			s.Logger.Log("msg", "validator loop exiting")
			return
		}
	}
}

// ProcessorMessage 根据已解码消息的具体类型路由到对应的业务处理方法。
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
	case *GetHeadersMessage:
		return s.ProcessGetHeadersMessage(msg.From, data)
	case *HeadersMessage:
		return s.ProcessHeadersMessage(msg.From, data)
	default:
		return fmt.Errorf("unknown message type: %T", data)
	}
}

// ProcessGetHeadersMessage 响应对等节点的区块头回溯请求，读取本地指定高度区间 [From, To] 的区块头（受 maxHeaderBatchSize 限制）并回传 HeadersMessage。
func (s *Server) ProcessGetHeadersMessage(from net.Addr, data *GetHeadersMessage) error {
	ourHeight := s.Chain.Height()
	if data.From > ourHeight {
		return nil
	}
	endHeight := data.To
	if endHeight > ourHeight {
		endHeight = ourHeight
	}
	if endHeight < data.From {
		return nil
	}
	if endHeight-data.From+1 > maxHeaderBatchSize {
		endHeight = data.From + maxHeaderBatchSize - 1
	}

	headers := make([]*core.Header, 0, endHeight-data.From+1)
	for i := data.From; i <= endHeight; i++ {
		hdr, err := s.Chain.GetHeader(i)
		if err != nil {
			return err
		}
		headers = append(headers, hdr)
	}

	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(&HeadersMessage{Headers: headers}); err != nil {
		return err
	}

	s.mu.RLock()
	peer, ok := s.peerMap[from]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("peer %s not known", from)
	}
	return peer.Send(NewMessage(MessageTypeHeaders, buf.Bytes()).Bytes())
}

// ProcessHeadersMessage 将对等节点返回的区块头批次投递给正在运行的异步分叉回溯协程。
func (s *Server) ProcessHeadersMessage(from net.Addr, data *HeadersMessage) error {
	s.forkMu.Lock()
	ch := s.forkHeadersCh
	active := s.resolvingFork && s.forkPeer != nil && from != nil && s.forkPeer.String() == from.String() && ch != nil
	s.forkMu.Unlock()

	if active {
		select {
		case ch <- data.Headers:
		default:
		}
	}
	return nil
}

// ProcessGetBlocksMessage 响应对等节点的区块同步请求，读取本地指定高度区间的区块（受 maxSyncBatchSize 限制）并回传 BlocksMessage。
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

// ProcessBlocksMessage 处理从对等节点拉取到的批量区块：
// 若当前正在进行分叉重组，则优先将来自目标节点的区块批次转发给重组协程；
// 否则按顺序验证并上链，遇到 ErrInvalidPrevHash 时自动触发向更长链的分叉重组。
func (s *Server) ProcessBlocksMessage(from net.Addr, data *BlocksMessage) error {
	s.forkMu.Lock()
	ch := s.forkBlocksCh
	active := s.resolvingFork && s.forkPeer != nil && from != nil && s.forkPeer.String() == from.String() && ch != nil
	s.forkMu.Unlock()

	if active {
		select {
		case ch <- data.Blocks:
		default:
		}
		return nil
	}

	s.Logger.Log("msg", "received blocks batch", "from", from, "count", len(data.Blocks))

	s.blockMu.Lock()
	addedHashes := make([]types.Hash, 0)
	forkDetected := false
	committedCount := 0
	for _, block := range data.Blocks {
		if err := s.Chain.AddBlock(block); err != nil {
			if errors.Is(err, core.ErrBlockKnown) {
				continue
			}
			s.Logger.Log("msg", "adding synced block error", "height", block.Height, "err", err)
			if errors.Is(err, core.ErrInvalidPrevHash) {
				forkDetected = true
			}
			break
		}
		committedCount++
		for _, tx := range block.Transactions {
			addedHashes = append(addedHashes, tx.Hash(core.TxHasher{}))
		}
	}
	if len(addedHashes) > 0 {
		s.memTxpool.RemovePending(addedHashes...)
	}
	s.blockMu.Unlock()

	if forkDetected && from != nil {
		s.mu.RLock()
		target := s.syncTargets[from.String()]
		s.mu.RUnlock()
		if len(data.Blocks) > 0 {
			lastH := data.Blocks[len(data.Blocks)-1].Height
			if lastH > target {
				target = lastH
			}
		}
		if target > s.Chain.Height() {
			s.triggerForkResolve(from, target)
		}
	} else if committedCount > 0 {
		// 事件驱动：刚提交一批有效同步区块后立即唤醒拉取循环请求下一批，无需干等 500ms 定时器
		select {
		case s.syncWakeCh <- struct{}{}:
		default:
		}
	}
	return nil
}

// ProcessStatusMessage 处理对等节点发来的链高度状态：
// 先校验 ChainID 与 GenesisHash（非零时必须与本链一致，否则踢出并断开节点）；
// 若对方高度高于本地，则记录同步目标并在未同步时启动拉取协程。
func (s *Server) ProcessStatusMessage(from net.Addr, data *StatusMessage) error {
	if data.ChainID != 0 && data.ChainID != s.Chain.ChainID().Uint64() {
		s.dropPeer(from)
		return fmt.Errorf("peer %s chainID mismatch: got %d, want %d", from, data.ChainID, s.Chain.ChainID().Uint64())
	}
	if !data.GenesisHash.IsZero() {
		if genBlock, err := s.Chain.GetBlock(0); err == nil {
			localGenHash := genBlock.HashBlock(core.BlockHasher{})
			if data.GenesisHash != localGenHash {
				s.dropPeer(from)
				return fmt.Errorf("peer %s genesis hash mismatch: got %s, want %s", from, data.GenesisHash.Hex(), localGenHash.Hex())
			}
		}
	}

	ourHeight := s.Chain.Height()
	s.Logger.Log("msg", "received status message", "from", from, "remote-height", data.CurrentHeight, "my-height", ourHeight)

	if data.CurrentHeight <= ourHeight {
		return nil
	}

	peerKey := from.String()
	s.mu.Lock()
	if data.CurrentHeight > s.peerHeights[from] {
		s.peerHeights[from] = data.CurrentHeight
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

// dropPeer 断开并清理指定对等节点连接，用于拦截跨链或恶意握手节点。
func (s *Server) dropPeer(addr net.Addr) {
	if addr == nil {
		return
	}
	s.mu.Lock()
	peer := s.peerMap[addr]
	delete(s.peerMap, addr)
	delete(s.peerHeights, addr)
	delete(s.syncTargets, addr.String())
	for seed, remAddr := range s.seedPeers {
		if remAddr == addr {
			delete(s.seedPeers, seed)
		}
	}
	s.mu.Unlock()
	if peer != nil {
		_ = peer.Close()
	}
}

// extractHostIP 从 net.Addr 中提取纯 IP 字符串用于单 IP 连接数统计。
func extractHostIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

// countPeersForIPLocked 统计当前已连接节点中来自指定 IP 的数量（调用方需持有 s.mu 锁）。
func (s *Server) countPeersForIPLocked(ip string) int {
	n := 0
	for addr := range s.peerMap {
		if extractHostIP(addr) == ip {
			n++
		}
	}
	return n
}

// ProcessorGetStatusMessage 响应对等节点的状态查询请求，将本节点高度、ChainID 与创世哈希封装为 StatusMessage 回传。
func (s *Server) ProcessorGetStatusMessage(from net.Addr, data *GetStatusMessage) error {
	var genHash types.Hash
	if genBlock, err := s.Chain.GetBlock(0); err == nil {
		genHash = genBlock.HashBlock(core.BlockHasher{})
	}
	statusMessage := &StatusMessage{
		CurrentHeight: s.Chain.Height(),
		ID:            s.ID,
		Version:       2,
		ChainID:       s.Chain.ChainID().Uint64(),
		GenesisHash:   genHash,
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

// ProcessorBlock 处理对等节点广播过来的单个新区块：
// 若高度领先本地超过 1 块则触发追赶同步；若遭遇父哈希分叉且对方高度更高，则触发同步与分叉重组；
// 否则验证并上链、清理交易池后继续向其他节点转发广播。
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
		if errors.Is(err, core.ErrInvalidPrevHash) && from != nil && block.Height > ourHeight {
			_ = s.ProcessStatusMessage(from, &StatusMessage{CurrentHeight: block.Height})
			s.triggerForkResolve(from, block.Height)
		}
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

// ProcessorTransaction 处理来自本地 API 或对等节点的新交易：
// 去重后校验链上规则（签名、Nonce、最低 GasPrice、余额），加入交易池并向全网广播。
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

// sendGetStatusMessage 向指定对等节点发送 GetStatusMessage 握手请求，以获取对方链高度。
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

// BroadcastBlock 将区块序列化并封装为 MessageTypeBlock 后广播给所有已连接的对等节点。
func (s *Server) BroadcastBlock(b *core.Block) error {
	buf := &bytes.Buffer{}
	if err := b.Encode(core.NewGobBlockEncoder(buf)); err != nil {
		return err
	}

	msg := NewMessage(MessageTypeBlock, buf.Bytes())
	return s.Broadcast(msg.Bytes())
}

// BroadcastTx 将交易序列化并封装为 MessageTypeTx 后广播给所有已连接的对等节点。
func (s *Server) BroadcastTx(tr *core.Transaction) error {
	buf := &bytes.Buffer{}
	if err := tr.Encode(core.NewGobTxEncoder(buf)); err != nil {
		return err
	}
	msg := NewMessage(MessageTypeTx, buf.Bytes())
	return s.Broadcast(msg.Bytes())
}

// Broadcast 将原始消息字节载荷并发安全地发送给 peerMap 中所有在线的对等节点。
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

// createNewBlock 执行本地 PoA 出块流程：
// 从交易池取出最多 200 笔待打包交易，通过 AssembleNextBlock 单次试运行同时完成交易筛选与 Version=2 状态根/回执根计算，
// 签名并提交至本地区块链后从交易池移除已打包及永久失效交易并广播该区块。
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

	block, validTxs, dropHashes, err := s.Chain.AssembleNextBlock(currentHeader, candidates, s.PrivateKey.PublicKey().Address())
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

// requestBlocksLoop 针对目标节点持续按批拉取缺失的区块（每批最多 maxSyncBatchSize 个），直到本地高度追平 targetHeight 或节点断开。
func (s *Server) requestBlocksLoop(from net.Addr) {
	peerKey := from.String()
	defer func() {
		s.mu.Lock()
		delete(s.syncTargets, peerKey)
		s.mu.Unlock()
	}()

	ticker := time.NewTicker(defaultSyncInterval)
	defer ticker.Stop()

	lastHeight := s.Chain.Height()
	stalledRounds := 0
	const maxStalledRounds = 12

	for {
		if s.isResolvingFork() {
			select {
			case <-ticker.C:
				continue
			case <-s.quitChannel:
				return
			}
		}

		ourHeight := s.Chain.Height()
		if ourHeight > lastHeight {
			lastHeight = ourHeight
			stalledRounds = 0
		} else {
			stalledRounds++
			if stalledRounds > maxStalledRounds {
				s.Logger.Log("msg", "block sync stalled, stopping sync loop", "peer", from, "height", ourHeight)
				return
			}
		}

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

		if stalledRounds == 0 || stalledRounds == 1 {
			s.Logger.Log("msg", "requesting blocks batch", "fromHeight", ourHeight+1, "toHeight", toHeight, "target", targetHeight)
		}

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
		case <-s.syncWakeCh:
		case <-ticker.C:
		case <-s.quitChannel:
			return
		}
	}
}

// triggerForkResolve 触发针对指定对等节点的异步分叉回溯与重组任务（同一时刻仅允许一个重组协程运行）。
func (s *Server) triggerForkResolve(from net.Addr, targetHeight uint32) {
	s.forkMu.Lock()
	if s.resolvingFork {
		s.forkMu.Unlock()
		return
	}
	s.resolvingFork = true
	s.forkPeer = from
	s.forkHeadersCh = make(chan []*core.Header, 8)
	s.forkBlocksCh = make(chan []*core.Block, 8)
	s.forkMu.Unlock()

	s.loopWG.Add(1)
	go func() {
		defer s.loopWG.Done()
		s.resolveFork(from, targetHeight)
	}()
}

// resolveFork 从对等节点回溯区块头定位公共祖先高度，拉取更长合法分支的替代区块，
// 验证后原子执行 Chain.Reorg 并将孤立分支的有效交易放回内存池。
func (s *Server) resolveFork(from net.Addr, targetHeight uint32) {
	defer func() {
		s.forkMu.Lock()
		s.resolvingFork = false
		s.forkPeer = nil
		s.forkHeadersCh = nil
		s.forkBlocksCh = nil
		s.forkMu.Unlock()
	}()

	ourHeight := s.Chain.Height()
	if targetHeight <= ourHeight {
		return
	}

	s.mu.RLock()
	peer, ok := s.peerMap[from]
	s.mu.RUnlock()
	if !ok || peer == nil {
		return
	}

	s.Logger.Log("msg", "fork detected, locating common ancestor", "peer", from, "ourHeight", ourHeight, "targetHeight", targetHeight)

	// 1. 从本地当前高度逆向分批拉取区块头，寻找首个哈希相同的公共祖先高度
	hasher := core.BlockHasher{}
	ancestorHeight := uint32(0)
	foundAncestor := false
	probeEnd := ourHeight
	for {
		var probeStart uint32
		if probeEnd+1 > maxHeaderBatchSize {
			probeStart = probeEnd - maxHeaderBatchSize + 1
		}
		headers, err := s.requestHeadersBatch(peer, probeStart, probeEnd)
		if err != nil {
			s.Logger.Log("msg", "fork header probe failed", "err", err, "from", probeStart, "to", probeEnd)
			return
		}
		for i := len(headers) - 1; i >= 0; i-- {
			remoteHdr := headers[i]
			localHdr, err := s.Chain.GetHeader(remoteHdr.Height)
			if err != nil {
				continue
			}
			if hasher.Hash(remoteHdr) == hasher.Hash(localHdr) {
				ancestorHeight = remoteHdr.Height
				foundAncestor = true
				break
			}
		}
		if foundAncestor || probeStart == 0 {
			break
		}
		probeEnd = probeStart - 1
	}

	if !foundAncestor {
		s.Logger.Log("msg", "cannot resolve fork: no common ancestor (genesis mismatch)", "peer", from)
		return
	}

	// 2. 计算本次重组的拉取目标高度（至少超过 ourHeight 以满足最长链规则，且若分叉较长则先拉取最多 200 块切回主链，剩余由常规同步继续补齐）
	fetchTarget := ourHeight + 1
	if targetHeight > fetchTarget {
		capTarget := ancestorHeight + maxHeaderBatchSize
		if capTarget > targetHeight {
			capTarget = targetHeight
		}
		if capTarget > fetchTarget {
			fetchTarget = capTarget
		}
	}

	s.Logger.Log("msg", "common ancestor found, fetching replacement blocks", "ancestor", ancestorHeight, "fetchTarget", fetchTarget)

	replacement := make([]*core.Block, 0, fetchTarget-ancestorHeight)
	nextHeight := ancestorHeight + 1
	for nextHeight <= fetchTarget {
		batchEnd := nextHeight + maxSyncBatchSize - 1
		if batchEnd > fetchTarget {
			batchEnd = fetchTarget
		}
		blocks, err := s.requestForkBlocksBatch(peer, nextHeight, batchEnd)
		if err != nil {
			s.Logger.Log("msg", "fork block fetch failed", "err", err, "from", nextHeight, "to", batchEnd)
			return
		}
		prevNextHeight := nextHeight
		for _, b := range blocks {
			if b.Height == nextHeight {
				replacement = append(replacement, b)
				nextHeight++
			}
		}
		if nextHeight == prevNextHeight {
			s.Logger.Log("msg", "fork block fetch made no progress, aborting reorg", "expectedHeight", nextHeight)
			return
		}
	}

	// 3. 在 blockMu 保护下执行原子链重组并回补被孤立分支上的有效交易
	s.blockMu.Lock()
	orphanedTxs, err := s.Chain.Reorg(ancestorHeight, replacement)
	s.blockMu.Unlock()
	if err != nil {
		s.Logger.Log("msg", "chain reorg failed", "err", err, "ancestor", ancestorHeight)
		return
	}

	for _, tx := range orphanedTxs {
		if err := s.Chain.ValidateTxForPool(tx); err == nil {
			tx.SetFirstSeen(time.Now().UnixNano())
			s.memTxpool.Requeue(tx)
		}
	}
}

// requestHeadersBatch 向指定对等节点请求 [fromHeight, toHeight] 的区块头并等待最多 3 秒响应。
func (s *Server) requestHeadersBatch(peer *TCPPeer, fromHeight, toHeight uint32) ([]*core.Header, error) {
	s.forkMu.Lock()
	ch := s.forkHeadersCh
	s.forkMu.Unlock()
	if ch == nil {
		return nil, fmt.Errorf("fork header channel closed")
	}

	// 清空通道中可能残留的旧批次
	for len(ch) > 0 {
		<-ch
	}

	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(&GetHeadersMessage{From: fromHeight, To: toHeight}); err != nil {
		return nil, err
	}
	if err := peer.Send(NewMessage(MessageTypeGetHeaders, buf.Bytes()).Bytes()); err != nil {
		return nil, err
	}

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	for {
		select {
		case headers := <-ch:
			if len(headers) > 0 && headers[0].Height == fromHeight {
				return headers, nil
			}
		case <-timer.C:
			return nil, fmt.Errorf("timeout waiting headers [%d..%d]", fromHeight, toHeight)
		case <-s.quitChannel:
			return nil, fmt.Errorf("server stopping")
		}
	}
}

// requestForkBlocksBatch 向指定对等节点请求替代分支的区块批次 [fromHeight, toHeight] 并等待匹配起始高度的响应。
func (s *Server) requestForkBlocksBatch(peer *TCPPeer, fromHeight, toHeight uint32) ([]*core.Block, error) {
	s.forkMu.Lock()
	ch := s.forkBlocksCh
	s.forkMu.Unlock()
	if ch == nil {
		return nil, fmt.Errorf("fork blocks channel closed")
	}

	for len(ch) > 0 {
		<-ch
	}

	buf := new(bytes.Buffer)
	if err := gob.NewEncoder(buf).Encode(&GetBlocksMessage{Form: fromHeight, To: toHeight}); err != nil {
		return nil, err
	}
	if err := peer.Send(NewMessage(MessageTypeGetBlocks, buf.Bytes()).Bytes()); err != nil {
		return nil, err
	}

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	for {
		select {
		case blocks := <-ch:
			if len(blocks) > 0 && blocks[0].Height == fromHeight {
				return blocks, nil
			}
		case <-timer.C:
			return nil, fmt.Errorf("timeout waiting fork blocks [%d..%d]", fromHeight, toHeight)
		case <-s.quitChannel:
			return nil, fmt.Errorf("server stopping")
		}
	}
}
