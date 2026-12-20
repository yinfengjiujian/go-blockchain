package core

import (
	"bytes"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// 各类链上操作的基础 Gas 消耗定额常量。
const (
	GasTransfer      uint64 = 21_000  // 普通原生代币转账 Gas 消耗
	GasERC20Transfer uint64 = 65_000  // ERC-20 代币调用（transfer/approve/transferFrom）Gas 消耗
	GasCreateToken   uint64 = 120_000 // 通过 TokenFactory 创建新代币的 Gas 消耗
	GasContractCall  uint64 = 50_000  // 合约或 VM 字节码执行基础 Gas 消耗

	hotBlockCacheLimit uint32 = 256 // 内存中保留的最新热区块与区块头窗口上限（历史冷数据直接查询底层 Storage）
)

// BlockChainConfig 封装初始化 BlockChain 实例所需的配置项。
type BlockChainConfig struct {
	Logger            log.Logger                 // 结构化日志记录器
	Genesis           *Block                     // 创世区块对象（高度 0）
	Store             Storage                    // 持久化存储引擎（nil 时默认使用 MemoryStore）
	Validators        []crypto.PublicKey         // PoA 验证者公钥有序列表
	GenesisAllocation map[types.Address]*big.Int // 创世初始账户余额分配表（Wei）
	ChainID           *big.Int                   // 链 ID（默认 13370）
	BlockInterval     time.Duration              // PoA 出块间隔（默认 2 秒）
	MinGasPrice       *big.Int                   // 网络最低 Gas 单价限制（Wei）
	TokenCreateFee    *big.Int                   // 创建新代币的协议级手续费（Wei）
}

// BlockChain 是区块链核心状态机与账本管理器，负责维护区块头/区块存储、PoA 验证、
// 交易执行与回滚、账户状态、ERC-20 代币状态、原生 NFT 状态、合约 VM 状态及磁盘持久化协调。
type BlockChain struct {
	logger            log.Logger                      // 日志记录器
	chainID           *big.Int                        // 链 ID
	blockInterval     time.Duration                   // PoA 出块时间间隔
	minGasPrice       *big.Int                        // 最低 Gas 单价
	tokenCreateFee    *big.Int                        // 创建代币手续费
	genesisAllocation map[types.Address]*big.Int      // 创世初始余额分配副本（用于分叉重组重放）
	hasBlocks         bool                            // 链上是否至少已提交创世区块
	latestHeight      uint32                          // 当前主链最新高度
	genesisBlock      *Block                          // 创世区块指针缓存
	hotHeaders        map[uint32]*Header              // 最近热区块头缓存（含创世块 0）
	hotBlocks         map[uint32]*Block               // 最近热区块缓存（含创世块 0）
	hotBlocksByHash   map[types.Hash]*Block           // 热区块哈希索引缓存
	store             Storage                         // 持久化存储接口
	validator         Validator                       // 区块验证器实例
	validators        []crypto.PublicKey              // PoA 授权验证者公钥列表
	AccountState      *AccountState                   // 原生账户余额与 Nonce 状态
	TokenState        *TokenState                     // ERC-20 代币合约、余额与授权状态
	collectionState   map[types.Hash]*StoredCollection // 原生 NFT 合集状态（txHash -> StoredCollection）
	mintState         map[types.Hash]*MintTx          // 原生 NFT 铸造交易状态（txHash -> MintTx）
	mintedNFTs        map[types.Hash]*MintTx          // 已铸造 NFT 去重索引（NFT ID -> MintTx）
	lock              sync.RWMutex                    // 保护高度、热缓存等元数据并发读写的锁
	stateLock         sync.RWMutex                    // 保护区块提交与世界状态变更串行化的锁
	contractState     *State                          // 自定义 VM 合约键值状态
}

// NewBlockChain 使用默认内存存储和给定创世区块快速构造 BlockChain 实例。
func NewBlockChain(logger log.Logger, genesis *Block) (*BlockChain, error) {
	return NewBlockChainWithConfig(BlockChainConfig{
		Logger:  logger,
		Genesis: genesis,
		Store:   NewMemoryStore(),
	})
}

// NewBlockChainWithConfig 根据完整配置初始化区块链：
// 若磁盘存储中已有历史数据则校验创世哈希并恢复内存状态；否则应用创世余额分配并提交创世区块。
func NewBlockChainWithConfig(cfg BlockChainConfig) (*BlockChain, error) {
	if cfg.Store == nil {
		cfg.Store = NewMemoryStore()
	}
	if cfg.Logger == nil {
		cfg.Logger = log.NewNopLogger()
	}
	chainID := cfg.ChainID
	if chainID == nil || chainID.Sign() <= 0 {
		chainID = big.NewInt(13370)
	}
	blockInterval := cfg.BlockInterval
	if blockInterval <= 0 {
		blockInterval = 2 * time.Second
	}

	minGasPrice := big.NewInt(0)
	if cfg.MinGasPrice != nil && cfg.MinGasPrice.Sign() > 0 {
		minGasPrice = new(big.Int).Set(cfg.MinGasPrice)
	}
	tokenCreateFee := big.NewInt(0)
	if cfg.TokenCreateFee != nil && cfg.TokenCreateFee.Sign() > 0 {
		tokenCreateFee = new(big.Int).Set(cfg.TokenCreateFee)
	}

	accountState := NewAccountState()
	tokenState := NewTokenState()
	genAlloc := cloneAllocMap(cfg.GenesisAllocation)
	bc := &BlockChain{
		chainID:           new(big.Int).Set(chainID),
		blockInterval:     blockInterval,
		minGasPrice:       minGasPrice,
		tokenCreateFee:    tokenCreateFee,
		genesisAllocation: genAlloc,
		hotHeaders:        make(map[uint32]*Header),
		hotBlocks:         make(map[uint32]*Block),
		hotBlocksByHash:   make(map[types.Hash]*Block),
		store:             cfg.Store,
		logger:            cfg.Logger,
		validators:        cfg.Validators,
		contractState:     NewState(),
		AccountState:      accountState,
		TokenState:        tokenState,
		collectionState:   make(map[types.Hash]*StoredCollection),
		mintState:         make(map[types.Hash]*MintTx),
		mintedNFTs:        make(map[types.Hash]*MintTx),
	}
	bc.validator = NewBlockValidator(bc)

	persisted, err := cfg.Store.LoadStartupState(hotBlockCacheLimit)
	if err != nil {
		return nil, fmt.Errorf("load persisted chain: %w", err)
	}

	if persisted != nil && persisted.HasData {
		expectedGenesisHash := cfg.Genesis.HashBlock(BlockHasher{})
		if persisted.GenesisHash != expectedGenesisHash {
			return nil, fmt.Errorf("genesis hash mismatch: disk=%s config=%s", persisted.GenesisHash.Hex(), expectedGenesisHash.Hex())
		}
		if len(bc.genesisAllocation) == 0 && len(persisted.GenesisAllocation) > 0 {
			bc.genesisAllocation = cloneAllocMap(persisted.GenesisAllocation)
		}
		bc.restoreFromStartupState(persisted)
		bc.logger.Log(
			"msg", "restored blockchain from disk",
			"height", bc.Height(),
			"hotBlocks", len(bc.hotBlocks),
			"tokens", len(bc.TokenState.ListTokens()),
		)
		return bc, nil
	}

	coinbase := crypto.PublicKey{}
	accountState.CreateAccount(coinbase.Address())
	for addr, bal := range cfg.GenesisAllocation {
		accountState.SetBalance(addr, bal)
	}

	if err := bc.addBlockWithoutValidation(cfg.Genesis); err != nil {
		return nil, err
	}

	return bc, nil
}

// restoreFromStartupState 根据启动加载的 PersistedStartupState 恢复最新世界状态与热区块窗口。
func (bc *BlockChain) restoreFromStartupState(p *PersistedStartupState) {
	bc.AccountState.Restore(p.Accounts)
	bc.TokenState.Load(p.Tokens, p.TokenBalances, p.Allowances)
	bc.contractState.Restore(p.ContractKV)
	bc.collectionState = p.Collections
	if bc.collectionState == nil {
		bc.collectionState = make(map[types.Hash]*StoredCollection)
	}
	bc.mintState = p.Mints
	if bc.mintState == nil {
		bc.mintState = make(map[types.Hash]*MintTx)
	}
	bc.mintedNFTs = make(map[types.Hash]*MintTx, len(bc.mintState))
	for _, mint := range bc.mintState {
		bc.mintedNFTs[mint.NFT] = mint
	}

	bc.lock.Lock()
	bc.hasBlocks = true
	bc.latestHeight = p.LatestHeight
	if p.GenesisBlock != nil {
		bc.cacheHotBlockLocked(p.GenesisBlock)
	}
	for _, b := range p.HotBlocks {
		if b != nil {
			bc.cacheHotBlockLocked(b)
		}
	}
	bc.latestHeight = p.LatestHeight
	bc.lock.Unlock()
}

// cacheHotBlockLocked 将区块放入热内存缓存并淘汰超出 hotBlockCacheLimit 窗口的旧块（调用方需持有 bc.lock 写锁）。
func (bc *BlockChain) cacheHotBlockLocked(b *Block) {
	if b == nil {
		return
	}
	bc.hasBlocks = true
	if b.Height == 0 {
		bc.genesisBlock = b
	}
	if b.Height > bc.latestHeight {
		bc.latestHeight = b.Height
	}
	bh := b.HashBlock(BlockHasher{})
	bc.hotHeaders[b.Height] = b.Header
	bc.hotBlocks[b.Height] = b
	bc.hotBlocksByHash[bh] = b

	if b.Height > hotBlockCacheLimit {
		evictH := b.Height - hotBlockCacheLimit
		if evictH > 0 {
			if old, ok := bc.hotBlocks[evictH]; ok && old != nil {
				delete(bc.hotBlocksByHash, old.HashBlock(BlockHasher{}))
			}
			delete(bc.hotBlocks, evictH)
			delete(bc.hotHeaders, evictH)
		}
	}
}

// Close 关闭区块链关联的底层持久化存储连接。
func (bc *BlockChain) Close() error {
	if bc.store != nil {
		return bc.store.Close()
	}
	return nil
}

// ChainID 返回当前区块链配置的 ChainID 副本。
func (bc *BlockChain) ChainID() *big.Int {
	return new(big.Int).Set(bc.chainID)
}

// BlockInterval 返回 PoA 共识出块间隔。
func (bc *BlockChain) BlockInterval() time.Duration {
	return bc.blockInterval
}

// MinGasPrice 返回链上允许的最低 Gas 单价副本（Wei）。
func (bc *BlockChain) MinGasPrice() *big.Int {
	return new(big.Int).Set(bc.minGasPrice)
}

// TokenCreateFee 返回创建 ERC-20 代币所需支付的协议手续费副本（Wei）。
func (bc *BlockChain) TokenCreateFee() *big.Int {
	return new(big.Int).Set(bc.tokenCreateFee)
}

// SetValidator 替换当前链使用的区块验证器（常用于测试场景注入自定义验证逻辑）。
func (bc *BlockChain) SetValidator(v Validator) {
	bc.validator = v
}

// ExpectedValidator 返回指定区块高度在 PoA 轮询规则下的主出块验证者公钥。
func (bc *BlockChain) ExpectedValidator(height uint32) (crypto.PublicKey, bool) {
	if len(bc.validators) == 0 {
		return nil, false
	}
	return bc.validators[int(height)%len(bc.validators)], true
}

// ValidatorSlotOffset 返回给定公钥 pub 在指定高度的轮次偏移量（0=主出块者，1..N-1=顺位备选；非验证者返回 -1）。
func (bc *BlockChain) ValidatorSlotOffset(height uint32, pub crypto.PublicKey) int {
	if len(bc.validators) == 0 {
		return 0
	}
	primaryIdx := int(height) % len(bc.validators)
	for offset := 0; offset < len(bc.validators); offset++ {
		if bytes.Equal(bc.validators[(primaryIdx+offset)%len(bc.validators)], pub) {
			return offset
		}
	}
	return -1
}

// Validators 返回配置的 PoA 验证者公钥集合。
func (bc *BlockChain) Validators() []crypto.PublicKey {
	return bc.validators
}

// AddBlock 对新区块执行完整共识与有效性验证后，将其执行、持久化并追加到主链。
func (bc *BlockChain) AddBlock(b *Block) error {
	if err := bc.validator.ValidateBlock(b); err != nil {
		return err
	}
	return bc.addBlockWithoutValidation(b)
}

// GetBlockByHash 根据区块哈希查询对应的区块对象（优先查热缓存，未命中则查底层 Storage）。
func (bc *BlockChain) GetBlockByHash(hash types.Hash) (*Block, error) {
	bc.lock.RLock()
	block, ok := bc.hotBlocksByHash[hash]
	bc.lock.RUnlock()
	if ok && block != nil {
		return block, nil
	}
	return bc.store.GetBlockByHash(hash)
}

// GetTxByHash 根据交易哈希从底层 Storage 查询已上链的交易对象。
func (bc *BlockChain) GetTxByHash(hash types.Hash) (*Transaction, error) {
	tx, _, err := bc.store.GetTx(hash)
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// GetTxReceipt 根据交易哈希从底层 Storage 查询交易执行回执的拷贝副本；若未找到则返回 false。
func (bc *BlockChain) GetTxReceipt(hash types.Hash) (*TxReceipt, bool) {
	_, r, err := bc.store.GetTx(hash)
	if err != nil || r == nil {
		return nil, false
	}
	copied := *r
	return &copied, true
}

// GetAddressTxHashes 返回指定账户地址参与过的所有已上链交易哈希列表副本。
func (bc *BlockChain) GetAddressTxHashes(addr types.Address) []types.Hash {
	hashes, err := bc.store.GetAddressTxHashes(addr)
	if err != nil {
		return nil
	}
	return hashes
}

// GetLogs 按区块范围 [fromBlock, toBlock]、可选合约地址与可选 topic0 过滤并返回匹配的事件日志列表。
func (bc *BlockChain) GetLogs(fromBlock, toBlock uint32, addrFilter *types.Address, topic0Filter *types.Hash) []EthLog {
	logs, err := bc.store.GetLogs(fromBlock, toBlock, addrFilter, topic0Filter)
	if err != nil {
		return nil
	}
	return logs
}

// GetCollection 根据创建交易哈希查询链上已注册的原生 NFT 合集信息。
func (bc *BlockChain) GetCollection(hash types.Hash) (*StoredCollection, bool) {
	bc.stateLock.RLock()
	defer bc.stateLock.RUnlock()
	col, ok := bc.collectionState[hash]
	return col, ok
}

// GetMint 根据铸造交易哈希或 NFT 哈希查询原生 NFT 的铸造记录。
func (bc *BlockChain) GetMint(hash types.Hash) (*MintTx, bool) {
	bc.stateLock.RLock()
	defer bc.stateLock.RUnlock()
	if m, ok := bc.mintState[hash]; ok {
		return m, true
	}
	if m, ok := bc.mintedNFTs[hash]; ok {
		return m, true
	}
	return nil, false
}

// GetBlock 根据区块高度返回主链上的对应区块（优先热缓存，未命中则查底层 Storage）。
func (bc *BlockChain) GetBlock(height uint32) (*Block, error) {
	bc.lock.RLock()
	if !bc.hasBlocks || height > bc.latestHeight {
		bc.lock.RUnlock()
		return nil, fmt.Errorf("given height (%d) too high", height)
	}
	if b, ok := bc.hotBlocks[height]; ok && b != nil {
		bc.lock.RUnlock()
		return b, nil
	}
	bc.lock.RUnlock()

	return bc.store.GetBlockByHeight(height)
}

// GetHeader 根据区块高度返回对应区块头（优先热缓存，未命中则查底层 Storage）。
func (bc *BlockChain) GetHeader(height uint32) (*Header, error) {
	bc.lock.RLock()
	if !bc.hasBlocks || height > bc.latestHeight {
		bc.lock.RUnlock()
		return nil, fmt.Errorf("given height (%d) too high", height)
	}
	if h, ok := bc.hotHeaders[height]; ok && h != nil {
		bc.lock.RUnlock()
		return h, nil
	}
	bc.lock.RUnlock()

	b, err := bc.store.GetBlockByHeight(height)
	if err != nil {
		return nil, err
	}
	return b.Header, nil
}

// HasBlock 判断指定高度的区块是否已经存在于本地主链中。
func (bc *BlockChain) HasBlock(height uint32) bool {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	return bc.hasBlocks && height <= bc.latestHeight
}

// Height 返回当前主链的最新区块高度（仅有创世区块时为 0）。
func (bc *BlockChain) Height() uint32 {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	if !bc.hasBlocks {
		return 0
	}
	return bc.latestHeight
}

// ValidateTxForPool 在交易进入交易池前执行预校验：
// 检查签名、ChainID、Calldata 大小（<=64KB）、Nonce 是否过期、最低 GasPrice、GasLimit 及账户可用余额是否足够覆盖最小成本。
func (bc *BlockChain) ValidateTxForPool(tx *Transaction) error {
	if err := tx.Verify(); err != nil {
		return err
	}
	if tx.ChainID != nil && tx.ChainID.Sign() > 0 && tx.ChainID.Cmp(bc.chainID) != 0 {
		return fmt.Errorf("wrong chainID: got %s, want %s", tx.ChainID.String(), bc.chainID.String())
	}
	if len(tx.Data) > 64*1024 {
		return fmt.Errorf("transaction calldata exceeds 64KB limit")
	}
	sender := tx.From()
	expected := bc.AccountState.GetNonce(sender)
	if tx.Nonce < expected {
		return fmt.Errorf("stale transaction nonce %d < account nonce %d", tx.Nonce, expected)
	}

	effGas := tx.EffectiveGasPrice(bc.minGasPrice)
	if bc.minGasPrice.Sign() > 0 && effGas.Cmp(bc.minGasPrice) < 0 {
		return fmt.Errorf("gasPrice %s below minimum %s", effGas.String(), bc.minGasPrice.String())
	}

	requiredGas := GasTransfer
	extraFee := big.NewInt(0)
	if tx.To != nil && *tx.To == TokenFactoryAddress {
		requiredGas = GasCreateToken
		extraFee = bc.tokenCreateFee
	} else if tx.To != nil && bc.TokenState.IsTokenContract(*tx.To) {
		requiredGas = GasERC20Transfer
	}
	if tx.GasLimit > 0 && tx.GasLimit < requiredGas {
		return fmt.Errorf("gas limit %d too low, minimum %d", tx.GasLimit, requiredGas)
	}

	minGasCost := new(big.Int).Mul(new(big.Int).SetUint64(requiredGas), effGas)
	totalMinCost := new(big.Int).Add(tx.ValueBig(), minGasCost)
	totalMinCost.Add(totalMinCost, extraFee)

	acc, _ := bc.AccountState.GetAccountReadOnly(sender)
	if acc.BalanceBig().Cmp(totalMinCost) < 0 {
		return fmt.Errorf("insufficient DUAN balance: have %s, need at least %s",
			formatTokenUnits(acc.BalanceBig(), 18), formatTokenUnits(totalMinCost, 18))
	}
	return nil
}

// FilterExecutableTxs 在打包出块阶段基于世界状态快照对候选交易进行试运行（Dry-run），
// 筛选出当前可顺序执行的交易列表，并返回应从交易池永久剔除的无效/过期交易哈希集合；
// 试运行结束后会自动回滚全部世界状态，不会产生副作用。
func (bc *BlockChain) FilterExecutableTxs(candidates []*Transaction, blockHeight uint32, validatorAddr types.Address) (executable []*Transaction, drop []types.Hash) {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	fullSnap := bc.snapshotWorldState()
	defer bc.restoreWorldState(fullSnap)

	executable = make([]*Transaction, 0, len(candidates))
	for _, tx := range candidates {
		txHash := tx.Hash(TxHasher{})
		expectedNonce := bc.AccountState.GetNonce(tx.From())
		if tx.Nonce > expectedNonce {
			continue
		}
		if tx.Nonce < expectedNonce {
			drop = append(drop, txHash)
			continue
		}

		txSnap := bc.snapshotWorldState()
		if _, err := bc.executeTransaction(tx, blockHeight, types.Hash{}, validatorAddr, nil); err != nil {
			bc.restoreWorldState(txSnap)
			drop = append(drop, txHash)
			bc.logger.Log("msg", "dropping invalid/failed tx during block assembly", "hash", txHash.Hex(), "err", err)
			continue
		}
		executable = append(executable, tx)
	}
	return executable, drop
}

// worldStateSnapshot 保存整个区块链世界状态的内存快照，用于区块或交易失败时的原子回滚。
type worldStateSnapshot struct {
	accounts    map[types.Address]Account          // 原生账户状态快照
	tokens      tokenStateSnapshot                 // ERC-20 代币状态快照
	collections map[types.Hash]*StoredCollection   // NFT 合集映射快照
	mints       map[types.Hash]*MintTx             // NFT 铸造记录映射快照
	mintedNFTs  map[types.Hash]*MintTx             // 已铸造 NFT 索引快照
	contractKV  map[string][]byte                  // 合约 VM 键值状态快照
}

// snapshotWorldState 捕获当前时刻全部世界状态的深拷贝快照。
func (bc *BlockChain) snapshotWorldState() worldStateSnapshot {
	cols := make(map[types.Hash]*StoredCollection, len(bc.collectionState))
	for k, v := range bc.collectionState {
		copied := *v
		cols[k] = &copied
	}
	mints := make(map[types.Hash]*MintTx, len(bc.mintState))
	for k, v := range bc.mintState {
		copied := *v
		mints[k] = &copied
	}
	nfts := make(map[types.Hash]*MintTx, len(bc.mintedNFTs))
	for k, v := range bc.mintedNFTs {
		copied := *v
		nfts[k] = &copied
	}
	return worldStateSnapshot{
		accounts:    bc.AccountState.Snapshot(),
		tokens:      bc.TokenState.Snapshot(),
		collections: cols,
		mints:       mints,
		mintedNFTs:  nfts,
		contractKV:  bc.contractState.Snapshot(),
	}
}

// restoreWorldState 使用指定快照将全部世界状态完整还原。
func (bc *BlockChain) restoreWorldState(s worldStateSnapshot) {
	bc.AccountState.Restore(s.accounts)
	bc.TokenState.Restore(s.tokens)
	bc.collectionState = s.collections
	bc.mintState = s.mints
	bc.mintedNFTs = s.mintedNFTs
	bc.contractState.Restore(s.contractKV)
}

// handleNativeNFT 处理内部原生 NFT 交易（创建合集 CollectionTx 或铸造 NFT MintTx），
// 校验权限与费用扣减并更新集合/铸造状态及增量 StateDelta。
func (bc *BlockChain) handleNativeNFT(tx *Transaction, delta *StateDelta) error {
	hash := tx.Hash(TxHasher{})
	sender := tx.From()

	switch t := tx.TxInner.(type) {
	case CollectionTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative collection fee %d", t.Fee)
		}
		if _, exists := bc.collectionState[hash]; exists {
			return fmt.Errorf("collection (%s) already exists", hash.Hex())
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(sender, new(big.Int).SetInt64(t.Fee)); err != nil {
				return err
			}
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
					delta.Accounts[sender] = acc
				}
			}
		}
		col := &StoredCollection{Tx: t, Owner: tx.Form}
		bc.collectionState[hash] = col
		if delta != nil {
			delta.Collections[hash] = col
		}
		bc.logger.Log("msg", "created new NFT collection", "hash", hash.Hex(), "owner", sender.Hex())

	case MintTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative mint fee %d", t.Fee)
		}
		col, ok := bc.collectionState[t.Collection]
		if !ok {
			return fmt.Errorf("collection (%s) does not exist on the blockchain", t.Collection.Hex())
		}
		if !bytes.Equal(col.Owner, tx.Form) {
			return fmt.Errorf("sender (%s) is not owner (%s) of collection (%s)",
				sender.Hex(), col.Owner.Address().Hex(), t.Collection.Hex())
		}
		if _, exists := bc.mintedNFTs[t.NFT]; exists {
			return fmt.Errorf("NFT (%s) already minted", t.NFT.Hex())
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(sender, new(big.Int).SetInt64(t.Fee)); err != nil {
				return err
			}
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
					delta.Accounts[sender] = acc
				}
			}
		}
		copied := t
		bc.mintState[hash] = &copied
		bc.mintedNFTs[t.NFT] = &copied
		if delta != nil {
			delta.Mints[hash] = &copied
		}
		bc.logger.Log("msg", "created new NFT mint", "NFT", t.NFT.Hex(), "collection", t.Collection.Hex())

	default:
		return fmt.Errorf("unsupported tx type %v", t)
	}

	return nil
}

// txExecResult 封装单笔交易执行后产生的元信息结果（用于生成 TxReceipt 与地址索引）。
type txExecResult struct {
	Kind            string          // 交易执行类型标签
	Summary         string          // 可读执行摘要
	GasUsed         uint64          // 实际消耗 Gas
	EffectiveGas    *big.Int        // 生效的 Gas 单价
	ContractAddress *types.Address  // 若创建了代币合约则记录其地址
	Logs            []EthLog        // 执行过程中触发的日志
	Participants    []types.Address // 交易参与方地址列表（用于构建地址交易历史索引）
}

// executeTransaction 在当前世界状态上执行单笔交易：
// 校验 Nonce/ChainID/最低 GasPrice，按目标路由到原生 NFT、代币工厂、ERC-20 合约、VM 字节码或原生转账分支，
// 并结算 Gas 费用给验证者、递增发送方 Nonce 且记录增量变更到 delta。
func (bc *BlockChain) executeTransaction(
	tx *Transaction,
	blockHeight uint32,
	blockHash types.Hash,
	validatorAddr types.Address,
	delta *StateDelta,
) (txExecResult, error) {
	sender := tx.From()
	expectedNonce := bc.AccountState.GetNonce(sender)
	if tx.Nonce != expectedNonce {
		return txExecResult{}, fmt.Errorf("invalid nonce for %s: got %d, want %d", sender.Hex(), tx.Nonce, expectedNonce)
	}
	if tx.ChainID != nil && tx.ChainID.Sign() > 0 && tx.ChainID.Cmp(bc.chainID) != 0 {
		return txExecResult{}, fmt.Errorf("wrong chainID: got %s, want %s", tx.ChainID.String(), bc.chainID.String())
	}

	effGas := tx.EffectiveGasPrice(bc.minGasPrice)
	if bc.minGasPrice.Sign() > 0 && effGas.Cmp(bc.minGasPrice) < 0 {
		return txExecResult{}, fmt.Errorf("gasPrice %s below minimum %s", effGas.String(), bc.minGasPrice.String())
	}

	res := txExecResult{
		Kind:         "native_transfer",
		GasUsed:      GasTransfer,
		EffectiveGas: effGas,
		Participants: []types.Address{sender},
	}

	// Determine execution branch:
	// 1) Native NFT internal tx
	// 2) Call to TokenFactoryAddress -> create ERC-20 token
	// 3) Call to an existing ERC-20 token contract -> transfer/approve/transferFrom
	// 4) Native value transfer + optional VM bytecode
	switch {
	case tx.TxInner != nil:
		res.Kind = "nft_action"
		res.GasUsed = GasContractCall
		if err := bc.handleNativeNFT(tx, delta); err != nil {
			return res, err
		}
		if _, ok := tx.TxInner.(CollectionTx); ok {
			res.Kind = "nft_collection"
			res.Summary = "Created NFT Collection"
		} else {
			res.Kind = "nft_mint"
			res.Summary = "Minted NFT"
		}

	case tx.To != nil && *tx.To == TokenFactoryAddress:
		res.Kind = "create_token"
		res.GasUsed = GasCreateToken
		res.Participants = append(res.Participants, TokenFactoryAddress)
		if bc.tokenCreateFee.Sign() > 0 {
			if err := bc.AccountState.Debit(sender, bc.tokenCreateFee); err != nil {
				return res, fmt.Errorf("insufficient balance for %s DUAN token creation fee: %w",
					formatTokenUnits(bc.tokenCreateFee, 18), err)
			}
		}
		tok, logs, err := bc.TokenState.ExecuteFactoryCall(sender, tx.Nonce, blockHeight, tx.Hash(TxHasher{}), tx.Data)
		if err != nil {
			return res, err
		}
		addr := tok.Address
		res.ContractAddress = &addr
		res.Logs = logs
		res.Participants = append(res.Participants, tok.Address)
		res.Summary = fmt.Sprintf("Create Token %s (%s), Supply %s", tok.Name, tok.Symbol, formatTokenUnits(tok.TotalSupply, tok.Decimals))
		if delta != nil {
			delta.Tokens = append(delta.Tokens, tok)
			delta.TokenBalances[TokenBalanceKey{Token: tok.Address, Owner: sender}] = bc.TokenState.BalanceOf(tok.Address, sender)
		}

	case tx.To != nil && bc.TokenState.IsTokenContract(*tx.To):
		res.GasUsed = GasERC20Transfer
		res.Participants = append(res.Participants, *tx.To)
		kind, summary, logs, err := bc.TokenState.ExecuteERC20Call(*tx.To, sender, tx.Data)
		if err != nil {
			return res, err
		}
		res.Kind = kind
		res.Summary = summary
		res.Logs = logs
		if delta != nil {
			// Record dirty token balances/allowances for participants in logs
			for _, lg := range logs {
				if len(lg.Topics) >= 3 {
					a1 := types.AddressFromBytes(lg.Topics[1][12:32])
					a2 := types.AddressFromBytes(lg.Topics[2][12:32])
					delta.TokenBalances[TokenBalanceKey{Token: *tx.To, Owner: a1}] = bc.TokenState.BalanceOf(*tx.To, a1)
					delta.TokenBalances[TokenBalanceKey{Token: *tx.To, Owner: a2}] = bc.TokenState.BalanceOf(*tx.To, a2)
					if lg.Topics[0] == TopicApproval {
						delta.Allowances[TokenAllowanceKey{Token: *tx.To, Owner: a1, Spender: a2}] = bc.TokenState.Allowance(*tx.To, a1, a2)
					}
					if a2 != sender {
						res.Participants = append(res.Participants, a2)
					}
				}
			}
		}

	default:
		if len(tx.Data) > 0 && tx.To == nil {
			res.Kind = "vm_exec"
			res.GasUsed = GasContractCall
			vm := NewVm(tx.Data, bc.contractState)
			if err := vm.Run(); err != nil {
				return res, err
			}
			res.Summary = fmt.Sprintf("Executed VM bytecode (%d bytes)", len(tx.Data))
			if delta != nil {
				for k, v := range bc.contractState.Snapshot() {
					delta.ContractKV[k] = v
				}
			}
		}
		val := tx.ValueBig()
		if val.Sign() > 0 && tx.To != nil {
			res.Participants = append(res.Participants, *tx.To)
			if err := bc.AccountState.Transfer(sender, *tx.To, val); err != nil {
				return res, err
			}
			res.Kind = "native_transfer"
			res.Summary = fmt.Sprintf("Transfer %s DUAN -> %s", formatTokenUnits(val, 18), tx.To.Hex())
		} else if res.Summary == "" && tx.To != nil {
			res.Kind = "contract_call"
			res.Summary = fmt.Sprintf("Call %s", tx.To.Hex())
		}
	}

	// Charge gas fee (when gas price > 0 and sender has funds or GasLimit >= GasUsed)
	if tx.GasLimit > 0 && tx.GasLimit < res.GasUsed {
		return res, fmt.Errorf("out of gas: limit %d < required %d", tx.GasLimit, res.GasUsed)
	}
	if res.EffectiveGas != nil && res.EffectiveGas.Sign() > 0 {
		fee := new(big.Int).Mul(new(big.Int).SetUint64(res.GasUsed), res.EffectiveGas)
		if err := bc.AccountState.Debit(sender, fee); err != nil {
			return res, fmt.Errorf("insufficient balance for gas fee: %w", err)
		}
		if !validatorAddr.IsZero() {
			bc.AccountState.Credit(validatorAddr, fee)
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(validatorAddr); ok {
					delta.Accounts[validatorAddr] = acc
				}
			}
		}
	}

	bc.AccountState.IncrementNonce(sender)
	if delta != nil {
		if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
			delta.Accounts[sender] = acc
		}
		if tx.To != nil {
			if acc, ok := bc.AccountState.GetAccountReadOnly(*tx.To); ok {
				delta.Accounts[*tx.To] = acc
			}
		}
	}

	return res, nil
}

// currentWorldStateRoot 在已持有 stateLock 的前提下以零拷贝流式方式计算当前世界状态的规范 Keccak-256 根哈希。
func (bc *BlockChain) currentWorldStateRoot() types.Hash {
	return ComputeStateRootZeroCopy(
		bc.AccountState,
		bc.TokenState,
		bc.collectionState,
		bc.mintState,
		bc.contractState,
	)
}

// exportWorldCheckpoint 在已持有 stateLock 的前提下导出当前完整世界状态快照，供定期检查点或重组落盘使用。
func (bc *BlockChain) exportWorldCheckpoint(height uint32, blockHash types.Hash) *WorldStateCheckpoint {
	toks, tokBals, tokAllows := bc.TokenState.ExportState()
	cols := make(map[types.Hash]*StoredCollection, len(bc.collectionState))
	for k, v := range bc.collectionState {
		copied := *v
		cols[k] = &copied
	}
	mints := make(map[types.Hash]*MintTx, len(bc.mintState))
	for k, v := range bc.mintState {
		copied := *v
		mints[k] = &copied
	}
	return &WorldStateCheckpoint{
		Height:        height,
		BlockHash:     blockHash,
		Accounts:      bc.AccountState.Snapshot(),
		Tokens:        toks,
		TokenBalances: tokBals,
		Allowances:    tokAllows,
		Collections:   cols,
		Mints:         mints,
		ContractKV:    bc.contractState.Snapshot(),
	}
}

// mergeDelta 将单笔成功交易产生的状态增量 txDelta 合并至区块级 delta，确保失败交易不会污染磁盘 delta。
func mergeDelta(dst, src *StateDelta) {
	if dst == nil || src == nil {
		return
	}
	for addr, acc := range src.Accounts {
		dst.Accounts[addr] = acc
	}
	dst.Tokens = append(dst.Tokens, src.Tokens...)
	for k, v := range src.TokenBalances {
		dst.TokenBalances[k] = v
	}
	for k, v := range src.Allowances {
		dst.Allowances[k] = v
	}
	for k, v := range src.Collections {
		dst.Collections[k] = v
	}
	for k, v := range src.Mints {
		dst.Mints[k] = v
	}
	for k, v := range src.ContractKV {
		dst.ContractKV[k] = v
	}
}

// executeBlockTxs 在当前世界状态上顺序执行区块交易切片并生成回执列表。
// 每笔交易使用独立快照与独立 txDelta，交易失败时不仅回滚内存状态，也丢弃 txDelta 防止脏数据写入存储。
func (bc *BlockChain) executeBlockTxs(
	height uint32,
	blockHash types.Hash,
	validatorAddr types.Address,
	txs []*Transaction,
	delta *StateDelta,
) []TxReceipt {
	receipts := make([]TxReceipt, 0, len(txs))
	var logIdx uint32

	for i := 0; i < len(txs); i++ {
		tx := txs[i]
		txHash := tx.Hash(TxHasher{})
		txSnap := bc.snapshotWorldState()

		var txDelta *StateDelta
		if delta != nil {
			txDelta = NewStateDelta()
		}

		res, err := bc.executeTransaction(tx, height, blockHash, validatorAddr, txDelta)
		if err != nil {
			bc.restoreWorldState(txSnap)
			bc.logger.Log("msg", "transaction execution failed and rolled back", "tx", txHash.Hex(), "err", err.Error())
			rec := TxReceipt{
				TxHash:       txHash,
				TxIndex:      uint32(i),
				BlockHeight:  height,
				BlockHash:    blockHash,
				From:         tx.From(),
				To:           tx.To,
				Value:        new(big.Int).Set(tx.ValueBig()),
				GasUsed:      res.GasUsed,
				EffectiveGas: res.EffectiveGas,
				Success:      false,
				Error:        err.Error(),
				Kind:         res.Kind,
				Summary:      "Failed: " + err.Error(),
			}
			receipts = append(receipts, rec)
			if delta != nil {
				if from := tx.From(); !from.IsZero() {
					delta.AddressTxEntries = append(delta.AddressTxEntries, AddressTxEntry{
						Address:     from,
						BlockHeight: height,
						TxIndex:     uint32(i),
						TxHash:      txHash,
					})
				}
			}
			continue
		}

		mergeDelta(delta, txDelta)

		for j := range res.Logs {
			res.Logs[j].BlockHeight = height
			res.Logs[j].BlockHash = blockHash
			res.Logs[j].TxHash = txHash
			res.Logs[j].TxIndex = uint32(i)
			res.Logs[j].LogIndex = logIdx
			logIdx++
			if delta != nil {
				delta.Logs = append(delta.Logs, res.Logs[j])
			}
		}

		if delta != nil {
			seenAddr := make(map[types.Address]bool)
			for _, p := range res.Participants {
				if p.IsZero() || seenAddr[p] {
					continue
				}
				seenAddr[p] = true
				delta.AddressTxEntries = append(delta.AddressTxEntries, AddressTxEntry{
					Address:     p,
					BlockHeight: height,
					TxIndex:     uint32(i),
					TxHash:      txHash,
				})
			}
		}

		rec := TxReceipt{
			TxHash:          txHash,
			TxIndex:         uint32(i),
			BlockHeight:     height,
			BlockHash:       blockHash,
			From:            tx.From(),
			To:              tx.To,
			ContractAddress: res.ContractAddress,
			Value:           new(big.Int).Set(tx.ValueBig()),
			GasUsed:         res.GasUsed,
			EffectiveGas:    res.EffectiveGas,
			Success:         true,
			Kind:            res.Kind,
			Summary:         res.Summary,
			Logs:            res.Logs,
			Participants:    dedupParticipants(res.Participants),
		}
		receipts = append(receipts, rec)
	}
	return receipts
}

// AssembleNextBlock 将交易筛选（FilterExecutableTxs）与新区块状态根计算（BuildNextBlock）合并为单次状态快照试运行：
// 跳过未来 Nonce 交易、标记丢弃过期或失败交易，并直接生成携带真实 StateRoot 与 ReceiptsRoot 的 Header.Version=2 区块。
func (bc *BlockChain) AssembleNextBlock(prevHeader *Header, candidates []*Transaction, validatorAddr types.Address) (block *Block, validTxs []*Transaction, dropHashes []types.Hash, err error) {
	blockHeight := prevHeader.Height + 1

	bc.stateLock.Lock()
	fullSnap := bc.snapshotWorldState()

	validTxs = make([]*Transaction, 0, len(candidates))
	receipts := make([]TxReceipt, 0, len(candidates))
	var logIdx uint32

	for _, tx := range candidates {
		txHash := tx.Hash(TxHasher{})
		expectedNonce := bc.AccountState.GetNonce(tx.From())
		if tx.Nonce > expectedNonce {
			continue
		}
		if tx.Nonce < expectedNonce {
			dropHashes = append(dropHashes, txHash)
			continue
		}

		txSnap := bc.snapshotWorldState()
		res, execErr := bc.executeTransaction(tx, blockHeight, types.Hash{}, validatorAddr, nil)
		if execErr != nil {
			bc.restoreWorldState(txSnap)
			dropHashes = append(dropHashes, txHash)
			bc.logger.Log("msg", "dropping invalid/failed tx during block assembly", "hash", txHash.Hex(), "err", execErr)
			continue
		}

		txIndex := uint32(len(validTxs))
		for j := range res.Logs {
			res.Logs[j].BlockHeight = blockHeight
			res.Logs[j].TxHash = txHash
			res.Logs[j].TxIndex = txIndex
			res.Logs[j].LogIndex = logIdx
			logIdx++
		}
		receipts = append(receipts, TxReceipt{
			TxHash:          txHash,
			TxIndex:         txIndex,
			BlockHeight:     blockHeight,
			From:            tx.From(),
			To:              tx.To,
			ContractAddress: res.ContractAddress,
			Value:           new(big.Int).Set(tx.ValueBig()),
			GasUsed:         res.GasUsed,
			EffectiveGas:    res.EffectiveGas,
			Success:         true,
			Kind:            res.Kind,
			Summary:         res.Summary,
			Logs:            res.Logs,
		})
		validTxs = append(validTxs, tx)
	}

	stateRoot := bc.currentWorldStateRoot()
	receiptsRoot := ComputeReceiptsRoot(receipts)
	bc.restoreWorldState(fullSnap)
	bc.stateLock.Unlock()

	dataHash, err := CalculateDataHash(validTxs)
	if err != nil {
		return nil, nil, nil, err
	}
	header := &Header{
		Version:       2,
		DataHash:      dataHash,
		PrevBlockHash: BlockHasher{}.Hash(prevHeader),
		Timestamp:     time.Now().UnixNano(),
		Height:        blockHeight,
		StateRoot:     stateRoot,
		ReceiptsRoot:  receiptsRoot,
	}
	block, err = NewBlock(header, validTxs)
	if err != nil {
		return nil, nil, nil, err
	}
	return block, validTxs, dropHashes, nil
}

// BuildNextBlock 基于当前世界状态试执行交易切片并构造 Header.Version=2 的新区块（填充真实 StateRoot 与 ReceiptsRoot），
// 试运行结束后自动恢复世界状态，由调用方签名后再通过 AddBlock 正式提交。
func (bc *BlockChain) BuildNextBlock(prevHeader *Header, txs []*Transaction, validatorAddr types.Address) (*Block, error) {
	dataHash, err := CalculateDataHash(txs)
	if err != nil {
		return nil, err
	}

	bc.stateLock.Lock()
	snap := bc.snapshotWorldState()
	receipts := bc.executeBlockTxs(prevHeader.Height+1, types.Hash{}, validatorAddr, txs, nil)
	stateRoot := bc.currentWorldStateRoot()
	receiptsRoot := ComputeReceiptsRoot(receipts)
	bc.restoreWorldState(snap)
	bc.stateLock.Unlock()

	header := &Header{
		Version:       2,
		DataHash:      dataHash,
		PrevBlockHash: BlockHasher{}.Hash(prevHeader),
		Timestamp:     time.Now().UnixNano(),
		Height:        prevHeader.Height + 1,
		StateRoot:     stateRoot,
		ReceiptsRoot:  receiptsRoot,
	}
	return NewBlock(header, txs)
}

// addBlockWithoutValidation 在跳过区块头共识验证的情况下将区块提交至本地区块链：
// 逐笔在事务与独立 delta 保护下执行交易并生成 TxReceipt，若为 Version >= 2 则校验 StateRoot 与 ReceiptsRoot，
// 并按 CheckpointInterval 原子写入状态检查点与区块数据到 Storage，同时更新热缓存。
func (bc *BlockChain) addBlockWithoutValidation(b *Block) error {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	blockSnap := bc.snapshotWorldState()
	blockHash := b.HashBlock(BlockHasher{})
	validatorAddr := b.Validator.Address()
	delta := NewStateDelta()

	// On genesis block, record initial account allocations in delta so bbolt persists them.
	if b.Height == 0 {
		for addr, acc := range bc.AccountState.Snapshot() {
			delta.Accounts[addr] = acc
		}
		if len(bc.genesisAllocation) > 0 {
			delta.GenesisAlloc = cloneAllocMap(bc.genesisAllocation)
		}
	}

	receipts := bc.executeBlockTxs(b.Height, blockHash, validatorAddr, b.Transactions, delta)

	if b.Header.Version >= 2 {
		actualStateRoot := bc.currentWorldStateRoot()
		if actualStateRoot != b.Header.StateRoot {
			bc.restoreWorldState(blockSnap)
			return fmt.Errorf("block %d state root mismatch: got %s, want %s", b.Height, actualStateRoot.Hex(), b.Header.StateRoot.Hex())
		}
		actualReceiptsRoot := ComputeReceiptsRoot(receipts)
		if actualReceiptsRoot != b.Header.ReceiptsRoot {
			bc.restoreWorldState(blockSnap)
			return fmt.Errorf("block %d receipts root mismatch: got %s, want %s", b.Height, actualReceiptsRoot.Hex(), b.Header.ReceiptsRoot.Hex())
		}
	}

	if b.Height == 0 || b.Height%CheckpointInterval == 0 {
		delta.Checkpoint = bc.exportWorldCheckpoint(b.Height, blockHash)
	}

	if err := bc.store.CommitBlock(b, receipts, delta); err != nil {
		bc.restoreWorldState(blockSnap)
		return fmt.Errorf("commit block %d to storage: %w", b.Height, err)
	}

	bc.lock.Lock()
	bc.cacheHotBlockLocked(b)
	bc.lock.Unlock()

	bc.logger.Log(
		"msg", "new block committed",
		"height", b.Height,
		"hash", blockHash.Hex(),
		"validator", validatorAddr.Hex(),
		"txs", len(b.Transactions),
	)

	return nil
}

// dedupParticipants 去除零地址与重复地址，生成写入回执的稳定参与方列表。
func dedupParticipants(in []types.Address) []types.Address {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[types.Address]struct{}, len(in))
	out := make([]types.Address, 0, len(in))
	for _, a := range in {
		if a.IsZero() {
			continue
		}
		if _, dup := seen[a]; dup {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}

// cloneAllocMap 返回创世余额分配映射的深拷贝副本，避免共享 *big.Int 指针。
func cloneAllocMap(src map[types.Address]*big.Int) map[types.Address]*big.Int {
	if len(src) == 0 {
		return nil
	}
	out := make(map[types.Address]*big.Int, len(src))
	for addr, bal := range src {
		if bal != nil {
			out[addr] = new(big.Int).Set(bal)
		} else {
			out[addr] = big.NewInt(0)
		}
	}
	return out
}

// Reorg 将本地区块链从公共祖先高度 ancestorHeight 回滚并重组到更长的合法分支 newBlocks：
// 1. 优先从 Storage 查找不超过 ancestorHeight 的最近世界状态检查点，仅重放检查点至 ancestorHeight 的少量区块；
//    若无检查点则回退到创世状态重放；
// 2. 在纯内存临时链 tempBC 上逐块通过完整 PoA 验证与 StateRoot/ReceiptsRoot 校验执行 newBlocks；
// 3. 只有当整条新分支完全合法且最终高度严格大于当前高度时，才调用 store.ApplyReorg 原子替换尾部数据并切换内存状态。
func (bc *BlockChain) Reorg(ancestorHeight uint32, newBlocks []*Block) ([]*Transaction, error) {
	if len(newBlocks) == 0 {
		return nil, fmt.Errorf("reorg requires at least one replacement block")
	}

	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	if !bc.HasBlock(0) {
		return nil, fmt.Errorf("cannot reorg empty chain")
	}
	oldHeight := bc.Height()
	if ancestorHeight > oldHeight {
		return nil, fmt.Errorf("ancestor height %d exceeds current height %d", ancestorHeight, oldHeight)
	}

	newHeadHeight := newBlocks[len(newBlocks)-1].Height
	if newHeadHeight <= oldHeight {
		return nil, fmt.Errorf("candidate fork height %d is not longer than current height %d", newHeadHeight, oldHeight)
	}
	if newBlocks[0].Height != ancestorHeight+1 {
		return nil, fmt.Errorf("reorg first block height %d != ancestor+1 (%d)", newBlocks[0].Height, ancestorHeight+1)
	}

	// 读取将被回滚孤立的旧尾部区块
	orphanedBlocks := make([]*Block, 0, oldHeight-ancestorHeight)
	for h := ancestorHeight + 1; h <= oldHeight; h++ {
		ob, err := bc.GetBlock(h)
		if err != nil {
			return nil, fmt.Errorf("load orphaned block %d: %w", h, err)
		}
		orphanedBlocks = append(orphanedBlocks, ob)
	}

	genBlock, err := bc.GetBlock(0)
	if err != nil {
		return nil, fmt.Errorf("load genesis block: %w", err)
	}

	// 初始化临时内存链：优先使用不超过 ancestorHeight 的最近检查点以跳过全量重放
	tempStore := NewMemoryStore()
	cp, cpErr := bc.store.GetLatestCheckpointBefore(ancestorHeight)
	var tempBC *BlockChain
	var replayFrom uint32

	if cpErr == nil && cp != nil && cp.Height <= ancestorHeight {
		cpBlock, bErr := bc.GetBlock(cp.Height)
		if bErr == nil {
			tempBC = &BlockChain{
				logger:            log.NewNopLogger(),
				chainID:           new(big.Int).Set(bc.chainID),
				blockInterval:     bc.blockInterval,
				minGasPrice:       new(big.Int).Set(bc.minGasPrice),
				tokenCreateFee:    new(big.Int).Set(bc.tokenCreateFee),
				genesisAllocation: cloneAllocMap(bc.genesisAllocation),
				hotHeaders:        make(map[uint32]*Header),
				hotBlocks:         make(map[uint32]*Block),
				hotBlocksByHash:   make(map[types.Hash]*Block),
				store:             tempStore,
				validators:        bc.validators,
				AccountState:      NewAccountState(),
				TokenState:        NewTokenState(),
				contractState:     NewState(),
				collectionState:   make(map[types.Hash]*StoredCollection),
				mintState:         make(map[types.Hash]*MintTx),
				mintedNFTs:        make(map[types.Hash]*MintTx),
			}
			tempBC.validator = NewBlockValidator(tempBC)
			tempBC.AccountState.Restore(cp.Accounts)
			tempBC.TokenState.Load(cp.Tokens, cp.TokenBalances, cp.Allowances)
			tempBC.contractState.Restore(cp.ContractKV)
			for k, v := range cp.Collections {
				copied := *v
				tempBC.collectionState[k] = &copied
			}
			for k, v := range cp.Mints {
				copied := *v
				tempBC.mintState[k] = &copied
				tempBC.mintedNFTs[copied.NFT] = &copied
			}
			tempBC.cacheHotBlockLocked(genBlock)
			tempBC.cacheHotBlockLocked(cpBlock)
			_ = tempStore.Put(cpBlock)
			replayFrom = cp.Height + 1
		}
	}

	if tempBC == nil {
		tempBC, err = NewBlockChainWithConfig(BlockChainConfig{
			Logger:            log.NewNopLogger(),
			Genesis:           genBlock,
			Store:             tempStore,
			Validators:        bc.validators,
			GenesisAllocation: bc.genesisAllocation,
			ChainID:           bc.chainID,
			BlockInterval:     bc.blockInterval,
			MinGasPrice:       bc.minGasPrice,
			TokenCreateFee:    bc.tokenCreateFee,
		})
		if err != nil {
			return nil, fmt.Errorf("init temp reorg chain: %w", err)
		}
		replayFrom = 1
	}

	for h := replayFrom; h <= ancestorHeight; h++ {
		blk, err := bc.GetBlock(h)
		if err != nil {
			return nil, fmt.Errorf("load ancestor block %d: %w", h, err)
		}
		if err := tempBC.addBlockWithoutValidation(blk); err != nil {
			return nil, fmt.Errorf("replay ancestor block %d: %w", h, err)
		}
	}

	// 清空 tempStore 中祖先阶段累积的辅助增量，只采集 newBlocks 产生的新分支数据
	tempStore.mu.Lock()
	tempStore.addressTxs = make(map[types.Address][]types.Hash)
	tempStore.addressTxEntries = nil
	tempStore.logs = nil
	tempStore.checkpoints = make(map[uint32]*WorldStateCheckpoint)
	tempStore.mu.Unlock()

	for _, b := range newBlocks {
		if err := tempBC.AddBlock(b); err != nil {
			return nil, fmt.Errorf("validate fork block %d: %w", b.Height, err)
		}
	}

	// 构建尾部重组数据 ReorgData
	newTxSet := make(map[types.Hash]bool)
	newReceipts := make(map[types.Hash]TxReceipt)
	for _, b := range newBlocks {
		for _, tx := range b.Transactions {
			h := tx.Hash(TxHasher{})
			newTxSet[h] = true
			if _, rec, rErr := tempStore.GetTx(h); rErr == nil && rec != nil {
				newReceipts[h] = *rec
			}
		}
	}

	orphanedBlockHashes := make([]types.Hash, len(orphanedBlocks))
	var orphanedTxHashes []types.Hash
	var orphanedTxs []*Transaction
	orphanedAddrs := make(map[types.Address]map[types.Hash]bool)
	for i, ob := range orphanedBlocks {
		orphanedBlockHashes[i] = ob.HashBlock(BlockHasher{})
		for _, tx := range ob.Transactions {
			h := tx.Hash(TxHasher{})
			if newTxSet[h] {
				continue
			}
			orphanedTxHashes = append(orphanedTxHashes, h)
			orphanedTxs = append(orphanedTxs, tx)

			addOrphanAddr := func(addr types.Address) {
				if addr.IsZero() {
					return
				}
				if orphanedAddrs[addr] == nil {
					orphanedAddrs[addr] = make(map[types.Hash]bool)
				}
				orphanedAddrs[addr][h] = true
			}
			addOrphanAddr(tx.From())
			if tx.To != nil {
				addOrphanAddr(*tx.To)
			}
			if _, rec, rErr := bc.store.GetTx(h); rErr == nil && rec != nil {
				if rec.ContractAddress != nil {
					addOrphanAddr(*rec.ContractAddress)
				}
				for _, p := range rec.Participants {
					addOrphanAddr(p)
				}
				for _, lg := range rec.Logs {
					addOrphanAddr(lg.Address)
				}
			}
		}
	}

	tempStore.mu.RLock()
	newAddrEntries := append([]AddressTxEntry(nil), tempStore.addressTxEntries...)
	newLogs := append([]EthLog(nil), tempStore.logs...)
	newCheckpoints := make([]*WorldStateCheckpoint, 0, len(tempStore.checkpoints))
	for _, cpItem := range tempStore.checkpoints {
		newCheckpoints = append(newCheckpoints, cpItem)
	}
	tempStore.mu.RUnlock()

	headBlock := newBlocks[len(newBlocks)-1]
	finalState := tempBC.exportWorldCheckpoint(headBlock.Height, headBlock.HashBlock(BlockHasher{}))

	if err := bc.store.ApplyReorg(&ReorgData{
		AncestorHeight:      ancestorHeight,
		OrphanedBlockHashes: orphanedBlockHashes,
		OrphanedTxHashes:    orphanedTxHashes,
		OrphanedAddrs:       orphanedAddrs,
		NewBlocks:           newBlocks,
		NewReceipts:         newReceipts,
		NewAddressTxEntries: newAddrEntries,
		NewLogs:             newLogs,
		Checkpoints:         newCheckpoints,
		FinalState:          finalState,
	}); err != nil {
		return nil, fmt.Errorf("persist reorg chain: %w", err)
	}

	// 原子切换内存世界状态与热缓存
	bc.AccountState.Restore(finalState.Accounts)
	bc.TokenState.Load(finalState.Tokens, finalState.TokenBalances, finalState.Allowances)
	bc.contractState.Restore(finalState.ContractKV)

	bc.lock.Lock()
	bc.collectionState = tempBC.collectionState
	bc.mintState = tempBC.mintState
	bc.mintedNFTs = tempBC.mintedNFTs
	bc.hotHeaders = make(map[uint32]*Header)
	bc.hotBlocks = make(map[uint32]*Block)
	bc.hotBlocksByHash = make(map[types.Hash]*Block)
	bc.latestHeight = 0
	bc.cacheHotBlockLocked(genBlock)
	startHot := uint32(0)
	if newHeadHeight+1 > hotBlockCacheLimit {
		startHot = newHeadHeight + 1 - hotBlockCacheLimit
	}
	for h := startHot; h <= newHeadHeight; h++ {
		if b, bErr := tempBC.GetBlock(h); bErr == nil && b != nil {
			bc.cacheHotBlockLocked(b)
		}
	}
	bc.latestHeight = newHeadHeight
	bc.lock.Unlock()

	bc.logger.Log(
		"msg", "reorganized blockchain to longer fork",
		"ancestor", ancestorHeight,
		"oldHeight", oldHeight,
		"newHeight", newHeadHeight,
		"replayedBlocks", len(newBlocks),
	)

	return orphanedTxs, nil
}
