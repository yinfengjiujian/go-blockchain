package core

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
	bolt "go.etcd.io/bbolt"
)

// bbolt 数据库使用的桶（Bucket）名称及元信息键名常量。
var (
	bucketBlocks        = []byte("blocks")         // blockHash -> Gob 编码的 Block
	bucketHeightIndex   = []byte("height_index")   // 4 字节大端序高度 -> blockHash
	bucketTxIndex       = []byte("tx_index")       // txHash -> storedTxRecord（交易本体 + 回执）
	bucketAddressTxs    = []byte("address_txs")    // 旧版 20 字节地址 -> Gob([]Hash)（保留以兼容升级前历史数据）
	bucketAddressTxIdx  = []byte("address_tx_idx") // 新版定长追加索引：addr(20B)||height(4B)||txIndex(4B) -> txHash(32B)
	bucketLogs          = []byte("logs")           // height(4B)||logIndex(4B) -> EthLog
	bucketMeta          = []byte("meta")           // 链元信息桶
	bucketAccounts      = []byte("accounts")       // 20 字节地址 -> Account 状态
	bucketTokens        = []byte("tokens")         // 20 字节代币合约地址 -> TokenInfo
	bucketTokenBalances = []byte("token_balances") // token(20B)||owner(20B) -> 余额大端字节
	bucketAllowances    = []byte("allowances")     // token(20B)||owner(20B)||spender(20B) -> 授权额度字节
	bucketCollections   = []byte("collections")    // txHash -> StoredCollection
	bucketMints         = []byte("mints")          // txHash -> MintTx
	bucketContractState = []byte("contract_state") // 合约 KV 键 -> 值字节
	bucketCheckpoints   = []byte("checkpoints")    // 4 字节高度 -> WorldStateCheckpoint（分叉重组检查点）

	metaLatestHeight = []byte("latest_height") // 最新已提交区块高度的元信息键
	metaGenesisHash  = []byte("genesis_hash")  // 创世区块哈希的元信息键
	metaGenesisAlloc = []byte("genesis_alloc") // 创世初始余额分配表的元信息键（用于分叉重组重放）
)

const (
	// CheckpointInterval 定义每隔多少个区块保存一次世界状态检查点，以加速链重组回溯并降低磁盘写入膨胀。
	CheckpointInterval uint32 = 500
	// maxRetainedCheckpoints 限制磁盘中最多保留的检查点数量（4 * 500 = 覆盖最近约 2000 个区块）。
	maxRetainedCheckpoints = 4
)

// EthLog 表示兼容以太坊 JSON-RPC eth_getLogs 规范的事件日志条目。
type EthLog struct {
	Address     types.Address // 触发事件的合约地址
	Topics      []types.Hash  // 索引主题列表（Topics[0] 通常为事件签名哈希）
	Data        []byte        // 非索引参数 ABI 编码字节数据
	BlockHeight uint32        // 所在区块高度
	BlockHash   types.Hash    // 所在区块哈希
	TxHash      types.Hash    // 所属交易哈希
	TxIndex     uint32        // 在区块内的交易下标
	LogIndex    uint32        // 在区块内的全局日志序号
}

// TxReceipt 记录单笔交易的执行结果、Gas 消耗、可读摘要及触发的事件日志。
type TxReceipt struct {
	TxHash          types.Hash     // 交易哈希
	TxIndex         uint32         // 交易在区块中的索引位置
	BlockHeight     uint32         // 打包该交易的区块高度
	BlockHash       types.Hash     // 打包该交易的区块哈希
	From            types.Address  // 交易发送方地址
	To              *types.Address // 交易接收方或合约地址
	ContractAddress *types.Address // 若为创建代币/部署合约交易，记录新生成的合约地址
	Value           *big.Int       // 原生代币转账金额（Wei）
	GasUsed         uint64         // 实际消耗的 Gas 数量
	EffectiveGas    *big.Int       // 实际生效的 Gas 单价（Wei）
	Success         bool           // 交易是否执行成功（false 表示执行失败并已回滚状态）
	Error           string         // 失败时的错误信息
	Kind            string          // 交易业务分类（native_transfer / create_token / token_transfer / vm_exec 等）
	Summary         string          // 面向区块浏览器展示的可读执行摘要
	Logs            []EthLog        // 该交易执行过程中产生的所有事件日志
	Participants    []types.Address // 该交易涉及的全部地址参与方（用于分叉重组时精确清理地址历史索引）
}

// StoredCollection 将原生 NFT 合集创建交易与其创建者公钥绑定存储。
type StoredCollection struct {
	Tx    CollectionTx     // 合集创建交易内容
	Owner crypto.PublicKey // 合集拥有者公钥
}

// storedTxRecord 为持久化存储在 tx_index 桶中的复合记录，同时保存原始交易与执行回执。
type storedTxRecord struct {
	Tx      *Transaction // 原始交易对象
	Receipt TxReceipt    // 对应的交易执行回执
}

// AddressTxEntry 表示写入 O(1) 定长追加地址交易索引 bucketAddressTxIdx 的单条记录。
type AddressTxEntry struct {
	Address     types.Address // 参与交易的账户或合约地址
	BlockHeight uint32        // 交易所在区块高度
	TxIndex     uint32        // 交易在区块内的序号
	TxHash      types.Hash    // 交易哈希
}

// StateDelta 记录单个区块执行期间产生的增量脏数据，用于向持久化数据库提交增量更新。
type StateDelta struct {
	Accounts         map[types.Address]Account          // 发生变更的账户状态
	Tokens           []TokenInfo                        // 本区块新创建的 ERC-20 代币列表
	TokenBalances    map[TokenBalanceKey]*big.Int       // 发生变更的代币余额条目
	Allowances       map[TokenAllowanceKey]*big.Int     // 发生变更的代币授权额度条目
	Collections      map[types.Hash]*StoredCollection   // 本区块新建的 NFT 合集
	Mints            map[types.Hash]*MintTx             // 本区块新铸造的 NFT 记录
	ContractKV       map[string][]byte                  // 发生变更的 VM 合约键值对
	AddressTxs       map[types.Address][]types.Hash     // 旧版地址索引（保留兼容）
	AddressTxEntries []AddressTxEntry                   // 新版 O(1) 追加地址交易索引条目
	Logs             []EthLog                           // 本区块产生的全部事件日志
	GenesisAlloc     map[types.Address]*big.Int         // 创世初始余额分配（仅在提交创世块时可选携带）
	Checkpoint       *WorldStateCheckpoint              // 可选的定期世界状态检查点（与本区块原子写入）
}

// WorldStateCheckpoint 保存特定区块高度的完整世界状态快照，使链重组无需每次从创世块 0 重放。
type WorldStateCheckpoint struct {
	Height        uint32                             // 检查点对应的区块高度
	BlockHash     types.Hash                         // 检查点对应区块哈希
	Accounts      map[types.Address]Account          // 账户状态快照
	Tokens        map[types.Address]*TokenInfo       // 代币元数据快照
	TokenBalances map[TokenBalanceKey]*big.Int       // 代币余额快照
	Allowances    map[TokenAllowanceKey]*big.Int     // 代币授权额度快照
	Collections   map[types.Hash]*StoredCollection   // NFT 合集快照
	Mints         map[types.Hash]*MintTx             // NFT 铸造快照
	ContractKV    map[string][]byte                  // VM 合约键值快照
}

// PersistedStartupState 承载节点启动时所需的最新世界状态与最近热窗口区块（不加载全量历史区块/交易/日志）。
type PersistedStartupState struct {
	HasData           bool                               // 磁盘上是否已有已初始化的链数据
	LatestHeight      uint32                             // 最新已提交区块高度
	GenesisHash       types.Hash                         // 创世区块哈希
	GenesisAllocation map[types.Address]*big.Int         // 创世初始余额分配表
	GenesisBlock      *Block                             // 高度 0 的创世区块
	HotBlocks         []*Block                           // 最近热窗口内的连续区块（按高度升序）
	Accounts          map[types.Address]Account          // 当前最新账户状态
	Tokens            map[types.Address]*TokenInfo       // 当前已部署代币元数据
	TokenBalances     map[TokenBalanceKey]*big.Int       // 当前代币余额表
	Allowances        map[TokenAllowanceKey]*big.Int     // 当前代币授权额度表
	Collections       map[types.Hash]*StoredCollection   // 当前 NFT 合集状态
	Mints             map[types.Hash]*MintTx             // 当前 NFT 铸造记录
	ContractKV        map[string][]byte                  // 当前 VM 合约键值状态
}

// NewStateDelta 初始化一个空的区块增量状态对象 StateDelta。
func NewStateDelta() *StateDelta {
	return &StateDelta{
		Accounts:      make(map[types.Address]Account),
		TokenBalances: make(map[TokenBalanceKey]*big.Int),
		Allowances:    make(map[TokenAllowanceKey]*big.Int),
		Collections:   make(map[types.Hash]*StoredCollection),
		Mints:         make(map[types.Hash]*MintTx),
		ContractKV:    make(map[string][]byte),
		AddressTxs:    make(map[types.Address][]types.Hash),
	}
}

// PersistedChainData 承载节点启动时从持久化存储加载的完整链数据与世界状态。
type PersistedChainData struct {
	HasData           bool                               // 磁盘上是否已有已初始化的链数据
	GenesisHash       types.Hash                         // 磁盘中记录的创世区块哈希（用于防错配校验）
	GenesisAllocation map[types.Address]*big.Int         // 创世初始余额分配表
	Blocks            []*Block                           // 按高度 0..latestHeight 顺序排列的区块切片
	Receipts          map[types.Hash]*TxReceipt          // 全部历史交易回执映射
	AddressTxs        map[types.Address][]types.Hash     // 地址 -> 关联交易哈希历史索引
	Logs              []EthLog                           // 全部历史事件日志
	Accounts          map[types.Address]Account          // 账户余额与 Nonce 状态
	Tokens            map[types.Address]*TokenInfo       // 已部署代币元数据
	TokenBalances     map[TokenBalanceKey]*big.Int       // 代币余额表
	Allowances        map[TokenAllowanceKey]*big.Int     // 代币授权额度表
	Collections       map[types.Hash]*StoredCollection   // NFT 合集状态
	Mints             map[types.Hash]*MintTx             // NFT 铸造记录
	ContractKV        map[string][]byte                  // VM 合约键值状态
	Checkpoints       []*WorldStateCheckpoint            // 可选的检查点列表（Reorg 全量替换时同步持久化）
}

// Storage 定义区块链持久化存储引擎接口（包括内存实现和 bbolt 磁盘实现，均支持冷热分离查询、检查点与尾部分叉重组）。
type Storage interface {
	Put(b *Block) error
	CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error
	ReplaceChain(data *PersistedChainData) error
	ApplyReorg(r *ReorgData) error
	LoadStartupState(hotLimit uint32) (*PersistedStartupState, error)
	LoadAll() (*PersistedChainData, error)
	GetBlockByHeight(height uint32) (*Block, error)
	GetBlockByHash(hash types.Hash) (*Block, error)
	GetTx(hash types.Hash) (*Transaction, *TxReceipt, error)
	GetAddressTxHashes(addr types.Address) ([]types.Hash, error)
	GetLogs(fromBlock, toBlock uint32, addrFilter *types.Address, topic0Filter *types.Hash) ([]EthLog, error)
	GetLatestCheckpointBefore(maxHeight uint32) (*WorldStateCheckpoint, error)
	Close() error
}

// ReorgData 描述一次分叉重组中需要回滚的孤立尾部与需要写入的新规范分支增量数据。
type ReorgData struct {
	AncestorHeight      uint32                              // 公共祖先高度
	OrphanedBlockHashes []types.Hash                        // 被孤立区块的哈希列表
	OrphanedTxHashes    []types.Hash                        // 仅存在于被孤立分支的交易哈希列表
	OrphanedAddrs       map[types.Address]map[types.Hash]bool // 受孤立交易影响的地址 -> 待移除交易哈希集合
	NewBlocks           []*Block                            // 新分支替代区块（按高度升序）
	NewReceipts         map[types.Hash]TxReceipt            // 新分支交易回执
	NewAddressTxs       map[types.Address][]types.Hash        // 旧版地址索引（保留兼容）
	NewAddressTxEntries []AddressTxEntry                      // 新分支新增的 O(1) 地址交易索引条目
	NewLogs             []EthLog                              // 新分支产生的事件日志
	Checkpoints         []*WorldStateCheckpoint             // 新分支跨越检查点间隔生成的新检查点
	FinalState          *WorldStateCheckpoint               // 重组后最新高度的世界状态快照
}

// MemoryStore 是基于内存实现的 Storage，支持单元测试中的区块/交易/日志查询与重组检查点。
type MemoryStore struct {
	mu           sync.RWMutex
	hasData      bool
	latestHeight uint32
	genesisHash  types.Hash
	genesisAlloc map[types.Address]*big.Int
	blocks       []*Block
	blockByHash  map[types.Hash]*Block
	txRecords    map[types.Hash]storedTxRecord
	addressTxs       map[types.Address][]types.Hash
	addressTxEntries []AddressTxEntry
	logs             []EthLog
	checkpoints  map[uint32]*WorldStateCheckpoint
}

// NewMemoryStore 创建一个纯内存 Storage 实例。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		blockByHash: make(map[types.Hash]*Block),
		txRecords:   make(map[types.Hash]storedTxRecord),
		addressTxs:  make(map[types.Address][]types.Hash),
		checkpoints: make(map[uint32]*WorldStateCheckpoint),
	}
}

// Put 将单个区块写入内存存储。
func (s *MemoryStore) Put(b *Block) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putBlockLocked(b)
	return nil
}

// putBlockLocked 在调用方已持有 s.mu 写锁的前提下将区块存入内存索引切片与哈希字典。
func (s *MemoryStore) putBlockLocked(b *Block) {
	s.hasData = true
	if b.Height == 0 {
		s.genesisHash = b.HashBlock(BlockHasher{})
	}
	if b.Height > s.latestHeight || len(s.blocks) == 0 {
		s.latestHeight = b.Height
	}
	for uint32(len(s.blocks)) <= b.Height {
		s.blocks = append(s.blocks, nil)
	}
	s.blocks[b.Height] = b
	s.blockByHash[b.HashBlock(BlockHasher{})] = b
}

// CommitBlock 将区块、交易回执、地址索引、日志及检查点记录到内存存储中。
func (s *MemoryStore) CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putBlockLocked(b)

	receiptByHash := make(map[types.Hash]TxReceipt, len(receipts))
	for _, r := range receipts {
		receiptByHash[r.TxHash] = r
	}
	for _, tr := range b.Transactions {
		txHash := tr.Hash(TxHasher{})
		s.txRecords[txHash] = storedTxRecord{Tx: tr, Receipt: receiptByHash[txHash]}
	}
	if delta != nil {
		for addr, hashes := range delta.AddressTxs {
			s.addressTxs[addr] = append(s.addressTxs[addr], hashes...)
		}
		for _, ent := range delta.AddressTxEntries {
			s.addressTxs[ent.Address] = append(s.addressTxs[ent.Address], ent.TxHash)
			s.addressTxEntries = append(s.addressTxEntries, ent)
		}
		s.logs = append(s.logs, delta.Logs...)
		if len(delta.GenesisAlloc) > 0 {
			s.genesisAlloc = delta.GenesisAlloc
		}
		if delta.Checkpoint != nil {
			s.checkpoints[delta.Checkpoint.Height] = delta.Checkpoint
		}
	}
	return nil
}

// ReplaceChain 用重组后的规范链数据完整替换内存存储。
func (s *MemoryStore) ReplaceChain(data *PersistedChainData) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.blocks = nil
	s.blockByHash = make(map[types.Hash]*Block, len(data.Blocks))
	s.txRecords = make(map[types.Hash]storedTxRecord)
	s.addressTxs = make(map[types.Address][]types.Hash, len(data.AddressTxs))
	s.logs = append([]EthLog(nil), data.Logs...)
	s.checkpoints = make(map[uint32]*WorldStateCheckpoint)
	s.genesisAlloc = data.GenesisAllocation

	for _, b := range data.Blocks {
		s.putBlockLocked(b)
		for _, tr := range b.Transactions {
			txHash := tr.Hash(TxHasher{})
			var rec TxReceipt
			if r, ok := data.Receipts[txHash]; ok && r != nil {
				rec = *r
			}
			s.txRecords[txHash] = storedTxRecord{Tx: tr, Receipt: rec}
		}
	}
	for addr, hashes := range data.AddressTxs {
		copied := make([]types.Hash, len(hashes))
		copy(copied, hashes)
		s.addressTxs[addr] = copied
	}
	for _, cp := range data.Checkpoints {
		if cp != nil {
			s.checkpoints[cp.Height] = cp
		}
	}
	return nil
}

// ApplyReorg 在内存存储中原子裁剪孤立分支尾部并应用新分支区块与检查点。
func (s *MemoryStore) ApplyReorg(r *ReorgData) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if int(r.AncestorHeight)+1 <= len(s.blocks) {
		s.blocks = s.blocks[:r.AncestorHeight+1]
	}
	s.latestHeight = r.AncestorHeight
	for _, bh := range r.OrphanedBlockHashes {
		delete(s.blockByHash, bh)
	}
	for _, th := range r.OrphanedTxHashes {
		delete(s.txRecords, th)
	}
	for addr, dropSet := range r.OrphanedAddrs {
		orig := s.addressTxs[addr]
		kept := make([]types.Hash, 0, len(orig))
		for _, h := range orig {
			if !dropSet[h] {
				kept = append(kept, h)
			}
		}
		if len(kept) == 0 {
			delete(s.addressTxs, addr)
		} else {
			s.addressTxs[addr] = kept
		}
	}
	keptLogs := make([]EthLog, 0, len(s.logs))
	for _, lg := range s.logs {
		if lg.BlockHeight <= r.AncestorHeight {
			keptLogs = append(keptLogs, lg)
		}
	}
	s.logs = append(keptLogs, r.NewLogs...)

	for h := range s.checkpoints {
		if h > r.AncestorHeight {
			delete(s.checkpoints, h)
		}
	}
	for _, cp := range r.Checkpoints {
		if cp != nil {
			s.checkpoints[cp.Height] = cp
		}
	}

	for _, b := range r.NewBlocks {
		s.putBlockLocked(b)
		for _, tr := range b.Transactions {
			txHash := tr.Hash(TxHasher{})
			s.txRecords[txHash] = storedTxRecord{Tx: tr, Receipt: r.NewReceipts[txHash]}
		}
	}
	for addr, hashes := range r.NewAddressTxs {
		s.addressTxs[addr] = append(s.addressTxs[addr], hashes...)
	}
	for _, ent := range r.NewAddressTxEntries {
		s.addressTxs[ent.Address] = append(s.addressTxs[ent.Address], ent.TxHash)
	}
	return nil
}

// LoadStartupState 返回内存存储中的启动状态。
func (s *MemoryStore) LoadStartupState(hotLimit uint32) (*PersistedStartupState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasData || len(s.blocks) == 0 {
		return &PersistedStartupState{HasData: false}, nil
	}
	start := uint32(0)
	if hotLimit > 0 && s.latestHeight+1 > hotLimit {
		start = s.latestHeight + 1 - hotLimit
	}
	hot := make([]*Block, 0, s.latestHeight-start+1)
	for h := start; h <= s.latestHeight; h++ {
		if int(h) < len(s.blocks) && s.blocks[h] != nil {
			hot = append(hot, s.blocks[h])
		}
	}
	return &PersistedStartupState{
		HasData:           true,
		LatestHeight:      s.latestHeight,
		GenesisHash:       s.genesisHash,
		GenesisAllocation: s.genesisAlloc,
		GenesisBlock:      s.blocks[0],
		HotBlocks:         hot,
	}, nil
}

// LoadAll 返回内存存储中已保存的数据（若尚未初始化则返回 HasData=false）。
func (s *MemoryStore) LoadAll() (*PersistedChainData, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasData {
		return &PersistedChainData{HasData: false}, nil
	}
	receipts := make(map[types.Hash]*TxReceipt, len(s.txRecords))
	for h, rec := range s.txRecords {
		r := rec.Receipt
		receipts[h] = &r
	}
	return &PersistedChainData{
		HasData:           true,
		GenesisHash:       s.genesisHash,
		GenesisAllocation: s.genesisAlloc,
		Blocks:            append([]*Block(nil), s.blocks...),
		Receipts:          receipts,
		AddressTxs:        s.addressTxs,
		Logs:              append([]EthLog(nil), s.logs...),
	}, nil
}

// GetBlockByHeight 按高度从内存存储查询区块。
func (s *MemoryStore) GetBlockByHeight(height uint32) (*Block, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if int(height) >= len(s.blocks) || s.blocks[height] == nil {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}
	return s.blocks[height], nil
}

// GetBlockByHash 按哈希从内存存储查询区块。
func (s *MemoryStore) GetBlockByHash(hash types.Hash) (*Block, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.blockByHash[hash]
	if !ok {
		return nil, fmt.Errorf("block with hash (%s) not found", hash.Hex())
	}
	return b, nil
}

// GetTx 按交易哈希从内存存储查询交易与回执。
func (s *MemoryStore) GetTx(hash types.Hash) (*Transaction, *TxReceipt, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.txRecords[hash]
	if !ok {
		return nil, nil, fmt.Errorf("transaction with hash (%s) not found", hash.Hex())
	}
	r := rec.Receipt
	return rec.Tx, &r, nil
}

// GetAddressTxHashes 查询指定地址参与过的交易哈希列表。
func (s *MemoryStore) GetAddressTxHashes(addr types.Address) ([]types.Hash, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.addressTxs[addr]
	out := make([]types.Hash, len(src))
	copy(out, src)
	return out, nil
}

// GetLogs 按范围与过滤条件从内存日志切片中查询事件日志。
func (s *MemoryStore) GetLogs(fromBlock, toBlock uint32, addrFilter *types.Address, topic0Filter *types.Hash) ([]EthLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]EthLog, 0)
	for _, lg := range s.logs {
		if lg.BlockHeight < fromBlock || lg.BlockHeight > toBlock {
			continue
		}
		if addrFilter != nil && lg.Address != *addrFilter {
			continue
		}
		if topic0Filter != nil {
			if len(lg.Topics) == 0 || lg.Topics[0] != *topic0Filter {
				continue
			}
		}
		out = append(out, lg)
	}
	return out, nil
}

// GetLatestCheckpointBefore 查找不超过 maxHeight 的最新检查点快照。
func (s *MemoryStore) GetLatestCheckpointBefore(maxHeight uint32) (*WorldStateCheckpoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best *WorldStateCheckpoint
	for h, cp := range s.checkpoints {
		if h <= maxHeight && (best == nil || h > best.Height) {
			best = cp
		}
	}
	return best, nil
}

// Close 为 MemoryStore 的空实现，直接返回 nil。
func (s *MemoryStore) Close() error {
	return nil
}

// BoltStore 基于 etcd-io/bbolt 嵌入式键值数据库实现区块、交易索引与世界状态的原子增量持久化。
type BoltStore struct {
	db   *bolt.DB // 底层 bbolt 数据库句柄
	path string   // 数据库文件磁盘路径
}

// NewBoltStore 在指定路径 dbPath 打开或创建 bbolt 数据库，并确保所有必需的 Bucket 已创建。
func NewBoltStore(dbPath string) (*BoltStore, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create db dir %s: %w", dir, err)
	}

	db, err := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open bbolt db %s: %w", dbPath, err)
	}

	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range allBucketNames() {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	return &BoltStore{db: db, path: dbPath}, nil
}

// Path 返回底层 bbolt 数据库文件的磁盘路径。
func (s *BoltStore) Path() string {
	return s.path
}

// CompactBoltDB 对已关闭的 bbolt 数据库文件执行离线压缩以回收 freelist 空闲页并原子替换原文件。
// 返回压缩前后的文件字节大小；若临时文件反而未缩小则保持原文件不变。
func CompactBoltDB(dbPath string) (beforeBytes, afterBytes int64, err error) {
	info, err := os.Stat(dbPath)
	if err != nil {
		return 0, 0, err
	}
	beforeBytes = info.Size()

	src, err := bolt.Open(dbPath, 0o600, &bolt.Options{ReadOnly: true, Timeout: 2 * time.Second})
	if err != nil {
		return beforeBytes, 0, fmt.Errorf("open source db for compact: %w", err)
	}
	defer func() { _ = src.Close() }()

	tmpPath := dbPath + ".compact.tmp"
	_ = os.Remove(tmpPath)
	dst, err := bolt.Open(tmpPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return beforeBytes, 0, fmt.Errorf("open temp db for compact: %w", err)
	}

	compactErr := bolt.Compact(dst, src, 65536)
	closeDstErr := dst.Close()
	_ = src.Close()
	if compactErr != nil {
		_ = os.Remove(tmpPath)
		return beforeBytes, 0, fmt.Errorf("compact db: %w", compactErr)
	}
	if closeDstErr != nil {
		_ = os.Remove(tmpPath)
		return beforeBytes, 0, fmt.Errorf("close compacted db: %w", closeDstErr)
	}

	afterInfo, err := os.Stat(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return beforeBytes, 0, err
	}
	afterBytes = afterInfo.Size()
	if afterBytes >= beforeBytes {
		_ = os.Remove(tmpPath)
		return beforeBytes, beforeBytes, nil
	}
	if err := os.Rename(tmpPath, dbPath); err != nil {
		_ = os.Remove(tmpPath)
		return beforeBytes, 0, fmt.Errorf("replace compacted db: %w", err)
	}
	return beforeBytes, afterBytes, nil
}

// Put 开启读写事务并将单个区块及其高度索引写入 bbolt（不更新交易索引与世界状态）。
func (s *BoltStore) Put(b *Block) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return s.putBlockInTx(tx, b)
	})
}

// putBlockInTx 在给定的 bbolt 事务内序列化并保存区块数据、高度索引、最新高度及创世区块哈希。
func (s *BoltStore) putBlockInTx(tx *bolt.Tx, b *Block) error {
	blockHash := b.HashBlock(BlockHasher{})
	buf := &bytes.Buffer{}
	if err := b.Encode(NewGobBlockEncoder(buf)); err != nil {
		return fmt.Errorf("encode block %d: %w", b.Height, err)
	}

	if err := tx.Bucket(bucketBlocks).Put(blockHash.ToSlice(), buf.Bytes()); err != nil {
		return err
	}

	var heightKey [4]byte
	binary.BigEndian.PutUint32(heightKey[:], b.Height)
	if err := tx.Bucket(bucketHeightIndex).Put(heightKey[:], blockHash.ToSlice()); err != nil {
		return err
	}

	meta := tx.Bucket(bucketMeta)
	if err := meta.Put(metaLatestHeight, heightKey[:]); err != nil {
		return err
	}
	if b.Height == 0 {
		if err := meta.Put(metaGenesisHash, blockHash.ToSlice()); err != nil {
			return err
		}
	}
	return nil
}

// CommitBlock 在单个 bbolt 原子事务中增量持久化区块本体、交易回执索引、地址交易历史、事件日志及所有脏世界状态。
func (s *BoltStore) CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := s.putBlockInTx(tx, b); err != nil {
			return err
		}

		txBucket := tx.Bucket(bucketTxIndex)
		receiptByHash := make(map[types.Hash]TxReceipt, len(receipts))
		for _, r := range receipts {
			receiptByHash[r.TxHash] = r
		}
		for _, tr := range b.Transactions {
			txHash := tr.Hash(TxHasher{})
			rec := storedTxRecord{
				Tx:      tr,
				Receipt: receiptByHash[txHash],
			}
			encoded, err := gobEncode(rec)
			if err != nil {
				return err
			}
			if err := txBucket.Put(txHash.ToSlice(), encoded); err != nil {
				return err
			}
		}

		if delta == nil {
			return nil
		}

		// 新版 O(1) 追加写定长复合键：addr(20B) || blockHeight(4B BE) || txIndex(4B BE) -> txHash(32B)
		if len(delta.AddressTxEntries) > 0 {
			idxBkt := tx.Bucket(bucketAddressTxIdx)
			for _, ent := range delta.AddressTxEntries {
				var k [28]byte
				copy(k[0:20], ent.Address[:])
				binary.BigEndian.PutUint32(k[20:24], ent.BlockHeight)
				binary.BigEndian.PutUint32(k[24:28], ent.TxIndex)
				if err := idxBkt.Put(k[:], ent.TxHash.ToSlice()); err != nil {
					return err
				}
			}
		}

		// 兼容旧版直接写 delta.AddressTxs 的调用方
		if len(delta.AddressTxs) > 0 {
			addrTxBkt := tx.Bucket(bucketAddressTxs)
			for addr, hashes := range delta.AddressTxs {
				var existing []types.Hash
				if raw := addrTxBkt.Get(addr.ToSlice()); len(raw) > 0 {
					if err := gobDecode(raw, &existing); err != nil {
						return err
					}
				}
				existing = append(existing, hashes...)
				encoded, err := gobEncode(existing)
				if err != nil {
					return err
				}
				if err := addrTxBkt.Put(addr.ToSlice(), encoded); err != nil {
					return err
				}
			}
		}

		if len(delta.GenesisAlloc) > 0 {
			encoded, err := gobEncode(delta.GenesisAlloc)
			if err != nil {
				return err
			}
			if err := tx.Bucket(bucketMeta).Put(metaGenesisAlloc, encoded); err != nil {
				return err
			}
		}

		if delta.Checkpoint != nil {
			if err := putCheckpointInTx(tx, delta.Checkpoint); err != nil {
				return err
			}
		}

		return writeWorldEntriesInTx(
			tx,
			delta.Logs,
			delta.Accounts,
			delta.Tokens,
			delta.TokenBalances,
			delta.Allowances,
			delta.Collections,
			delta.Mints,
			delta.ContractKV,
		)
	})
}

// putCheckpointInTx 将世界状态检查点写入 bucketCheckpoints 并按 maxRetainedCheckpoints 裁剪过旧检查点。
func putCheckpointInTx(tx *bolt.Tx, cp *WorldStateCheckpoint) error {
	bkt := tx.Bucket(bucketCheckpoints)
	if bkt == nil || cp == nil {
		return nil
	}
	var key [4]byte
	binary.BigEndian.PutUint32(key[:], cp.Height)
	encoded, err := gobEncode(cp)
	if err != nil {
		return err
	}
	if err := bkt.Put(key[:], encoded); err != nil {
		return err
	}
	for bkt.Stats().KeyN > maxRetainedCheckpoints {
		k, _ := bkt.Cursor().First()
		if k == nil {
			break
		}
		if err := bkt.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

// allBucketNames 返回 BoltStore 使用的全部 bbolt Bucket 名称切片。
func allBucketNames() [][]byte {
	return [][]byte{
		bucketBlocks,
		bucketHeightIndex,
		bucketTxIndex,
		bucketAddressTxs,
		bucketAddressTxIdx,
		bucketLogs,
		bucketMeta,
		bucketAccounts,
		bucketTokens,
		bucketTokenBalances,
		bucketAllowances,
		bucketCollections,
		bucketMints,
		bucketContractState,
		bucketCheckpoints,
	}
}

// writeWorldEntriesInTx 将事件日志及各类世界状态条目统一写入当前 bbolt 事务的对应 Bucket。
func writeWorldEntriesInTx(
	tx *bolt.Tx,
	logs []EthLog,
	accounts map[types.Address]Account,
	tokens []TokenInfo,
	tokenBalances map[TokenBalanceKey]*big.Int,
	allowances map[TokenAllowanceKey]*big.Int,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) error {
	// Persist emitted logs keyed by blockHeight(4B) || logIndex(4B)
	logsBkt := tx.Bucket(bucketLogs)
	for _, lg := range logs {
		var logKey [8]byte
		binary.BigEndian.PutUint32(logKey[0:4], lg.BlockHeight)
		binary.BigEndian.PutUint32(logKey[4:8], lg.LogIndex)
		encoded, err := gobEncode(lg)
		if err != nil {
			return err
		}
		if err := logsBkt.Put(logKey[:], encoded); err != nil {
			return err
		}
	}

	accBkt := tx.Bucket(bucketAccounts)
	for addr, acc := range accounts {
		encoded, err := gobEncode(acc)
		if err != nil {
			return err
		}
		if err := accBkt.Put(addr.ToSlice(), encoded); err != nil {
			return err
		}
	}

	tokBkt := tx.Bucket(bucketTokens)
	for _, tok := range tokens {
		encoded, err := gobEncode(tok)
		if err != nil {
			return err
		}
		if err := tokBkt.Put(tok.Address.ToSlice(), encoded); err != nil {
			return err
		}
	}

	tokBalBkt := tx.Bucket(bucketTokenBalances)
	for key, bal := range tokenBalances {
		var k [40]byte
		copy(k[0:20], key.Token[:])
		copy(k[20:40], key.Owner[:])
		if err := tokBalBkt.Put(k[:], bal.Bytes()); err != nil {
			return err
		}
	}

	allowBkt := tx.Bucket(bucketAllowances)
	for key, amt := range allowances {
		var k [60]byte
		copy(k[0:20], key.Token[:])
		copy(k[20:40], key.Owner[:])
		copy(k[40:60], key.Spender[:])
		if err := allowBkt.Put(k[:], amt.Bytes()); err != nil {
			return err
		}
	}

	colBkt := tx.Bucket(bucketCollections)
	for h, col := range collections {
		encoded, err := gobEncode(col)
		if err != nil {
			return err
		}
		if err := colBkt.Put(h.ToSlice(), encoded); err != nil {
			return err
		}
	}

	mintBkt := tx.Bucket(bucketMints)
	for h, mint := range mints {
		encoded, err := gobEncode(mint)
		if err != nil {
			return err
		}
		if err := mintBkt.Put(h.ToSlice(), encoded); err != nil {
			return err
		}
	}

	csBkt := tx.Bucket(bucketContractState)
	for k, v := range contractKV {
		if err := csBkt.Put([]byte(k), v); err != nil {
			return err
		}
	}

	return nil
}

// ReplaceChain 在单个 bbolt 原子事务中清空旧链分叉数据并全量写入重组后的规范链区块、索引与世界状态。
func (s *BoltStore) ReplaceChain(data *PersistedChainData) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		for _, name := range allBucketNames() {
			_ = tx.DeleteBucket(name)
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}

		if len(data.GenesisAllocation) > 0 {
			encoded, err := gobEncode(data.GenesisAllocation)
			if err != nil {
				return err
			}
			if err := tx.Bucket(bucketMeta).Put(metaGenesisAlloc, encoded); err != nil {
				return err
			}
		}

		txBucket := tx.Bucket(bucketTxIndex)
		for _, b := range data.Blocks {
			if err := s.putBlockInTx(tx, b); err != nil {
				return err
			}
			for _, tr := range b.Transactions {
				txHash := tr.Hash(TxHasher{})
				var rec TxReceipt
				if r, ok := data.Receipts[txHash]; ok && r != nil {
					rec = *r
				}
				encoded, err := gobEncode(storedTxRecord{
					Tx:      tr,
					Receipt: rec,
				})
				if err != nil {
					return err
				}
				if err := txBucket.Put(txHash.ToSlice(), encoded); err != nil {
					return err
				}
			}
		}

		addrTxBkt := tx.Bucket(bucketAddressTxs)
		for addr, hashes := range data.AddressTxs {
			encoded, err := gobEncode(hashes)
			if err != nil {
				return err
			}
			if err := addrTxBkt.Put(addr.ToSlice(), encoded); err != nil {
				return err
			}
		}

		tokens := make([]TokenInfo, 0, len(data.Tokens))
		for _, tok := range data.Tokens {
			if tok != nil {
				tokens = append(tokens, *tok)
			}
		}

		for _, cp := range data.Checkpoints {
			if err := putCheckpointInTx(tx, cp); err != nil {
				return err
			}
		}

		return writeWorldEntriesInTx(
			tx,
			data.Logs,
			data.Accounts,
			tokens,
			data.TokenBalances,
			data.Allowances,
			data.Collections,
			data.Mints,
			data.ContractKV,
		)
	})
}

// ApplyReorg 在单个 bbolt 事务中仅移除公共祖先之后的孤立尾部并写入新规范分支与最新世界状态，避免全库重写。
func (s *BoltStore) ApplyReorg(r *ReorgData) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		blocksBkt := tx.Bucket(bucketBlocks)
		for _, bh := range r.OrphanedBlockHashes {
			if err := blocksBkt.Delete(bh.ToSlice()); err != nil {
				return err
			}
		}

		// 删除 height > AncestorHeight 的高度索引
		var minKey [4]byte
		binary.BigEndian.PutUint32(minKey[:], r.AncestorHeight+1)
		hBkt := tx.Bucket(bucketHeightIndex)
		for k, _ := hBkt.Cursor().Seek(minKey[:]); k != nil; k, _ = hBkt.Cursor().Seek(minKey[:]) {
			if err := hBkt.Delete(k); err != nil {
				return err
			}
		}

		txBkt := tx.Bucket(bucketTxIndex)
		for _, th := range r.OrphanedTxHashes {
			if err := txBkt.Delete(th.ToSlice()); err != nil {
				return err
			}
		}

		// 删除 BlockHeight > AncestorHeight 的事件日志
		var minLogKey [8]byte
		binary.BigEndian.PutUint32(minLogKey[0:4], r.AncestorHeight+1)
		logsBkt := tx.Bucket(bucketLogs)
		for k, _ := logsBkt.Cursor().Seek(minLogKey[:]); k != nil; k, _ = logsBkt.Cursor().Seek(minLogKey[:]) {
			if err := logsBkt.Delete(k); err != nil {
				return err
			}
		}

		// 从受影响地址的历史记录中移除孤立交易哈希，并追加新分支交易哈希
		addrTxBkt := tx.Bucket(bucketAddressTxs)
		for addr, dropSet := range r.OrphanedAddrs {
			if raw := addrTxBkt.Get(addr.ToSlice()); len(raw) > 0 {
				var existing []types.Hash
				if err := gobDecode(raw, &existing); err != nil {
					return err
				}
				kept := make([]types.Hash, 0, len(existing))
				for _, h := range existing {
					if !dropSet[h] {
						kept = append(kept, h)
					}
				}
				if len(kept) == 0 {
					if err := addrTxBkt.Delete(addr.ToSlice()); err != nil {
						return err
					}
				} else {
					encoded, err := gobEncode(kept)
					if err != nil {
						return err
					}
					if err := addrTxBkt.Put(addr.ToSlice(), encoded); err != nil {
						return err
					}
				}
			}
		}
		for addr, hashes := range r.NewAddressTxs {
			var existing []types.Hash
			if raw := addrTxBkt.Get(addr.ToSlice()); len(raw) > 0 {
				if err := gobDecode(raw, &existing); err != nil {
					return err
				}
			}
			existing = append(existing, hashes...)
			encoded, err := gobEncode(existing)
			if err != nil {
				return err
			}
			if err := addrTxBkt.Put(addr.ToSlice(), encoded); err != nil {
				return err
			}
		}

		// 删除受影响地址在新版追加索引 bucketAddressTxIdx 中 height > AncestorHeight 的记录，并写入新分支条目
		if idxBkt := tx.Bucket(bucketAddressTxIdx); idxBkt != nil {
			for addr := range r.OrphanedAddrs {
				var startKey [28]byte
				copy(startKey[0:20], addr[:])
				binary.BigEndian.PutUint32(startKey[20:24], r.AncestorHeight+1)
				for {
					k, _ := idxBkt.Cursor().Seek(startKey[:])
					if k == nil || len(k) < 28 || !bytes.Equal(k[0:20], addr[:]) {
						break
					}
					if err := idxBkt.Delete(k); err != nil {
						return err
					}
				}
			}
			for _, ent := range r.NewAddressTxEntries {
				var k [28]byte
				copy(k[0:20], ent.Address[:])
				binary.BigEndian.PutUint32(k[20:24], ent.BlockHeight)
				binary.BigEndian.PutUint32(k[24:28], ent.TxIndex)
				if err := idxBkt.Put(k[:], ent.TxHash.ToSlice()); err != nil {
					return err
				}
			}
		}

		// 删除 height > AncestorHeight 的过时检查点并写入新检查点
		cpBkt := tx.Bucket(bucketCheckpoints)
		if cpBkt != nil {
			for k, _ := cpBkt.Cursor().Seek(minKey[:]); k != nil; k, _ = cpBkt.Cursor().Seek(minKey[:]) {
				if err := cpBkt.Delete(k); err != nil {
					return err
				}
			}
		}
		for _, cp := range r.Checkpoints {
			if err := putCheckpointInTx(tx, cp); err != nil {
				return err
			}
		}

		// 写入新分支区块与交易回执
		for _, b := range r.NewBlocks {
			if err := s.putBlockInTx(tx, b); err != nil {
				return err
			}
			for _, tr := range b.Transactions {
				txHash := tr.Hash(TxHasher{})
				rec := r.NewReceipts[txHash]
				encoded, err := gobEncode(storedTxRecord{Tx: tr, Receipt: rec})
				if err != nil {
					return err
				}
				if err := txBkt.Put(txHash.ToSlice(), encoded); err != nil {
					return err
				}
			}
		}

		// 仅重置世界状态桶并写入 FinalState 与新分支日志
		stateBuckets := [][]byte{
			bucketAccounts,
			bucketTokens,
			bucketTokenBalances,
			bucketAllowances,
			bucketCollections,
			bucketMints,
			bucketContractState,
		}
		for _, name := range stateBuckets {
			_ = tx.DeleteBucket(name)
			if _, err := tx.CreateBucket(name); err != nil {
				return err
			}
		}
		tokens := make([]TokenInfo, 0, len(r.FinalState.Tokens))
		for _, tok := range r.FinalState.Tokens {
			if tok != nil {
				tokens = append(tokens, *tok)
			}
		}
		return writeWorldEntriesInTx(
			tx,
			r.NewLogs,
			r.FinalState.Accounts,
			tokens,
			r.FinalState.TokenBalances,
			r.FinalState.Allowances,
			r.FinalState.Collections,
			r.FinalState.Mints,
			r.FinalState.ContractKV,
		)
	})
}

// LoadStartupState 在节点启动时仅加载最新世界状态与最近 hotLimit 个热区块（加上高度 0 创世区块），
// 避免将全部历史区块、交易索引和日志常驻内存。
func (s *BoltStore) LoadStartupState(hotLimit uint32) (*PersistedStartupState, error) {
	out := &PersistedStartupState{
		Accounts:      make(map[types.Address]Account),
		Tokens:        make(map[types.Address]*TokenInfo),
		TokenBalances: make(map[TokenBalanceKey]*big.Int),
		Allowances:    make(map[TokenAllowanceKey]*big.Int),
		Collections:   make(map[types.Hash]*StoredCollection),
		Mints:         make(map[types.Hash]*MintTx),
		ContractKV:    make(map[string][]byte),
	}

	err := s.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(bucketMeta)
		latestBytes := meta.Get(metaLatestHeight)
		if len(latestBytes) != 4 {
			return nil
		}
		latestHeight := binary.BigEndian.Uint32(latestBytes)
		out.LatestHeight = latestHeight
		out.HasData = true

		genesisBytes := meta.Get(metaGenesisHash)
		if len(genesisBytes) == 32 {
			gHash, err := types.HashFromBytes(genesisBytes)
			if err != nil {
				return err
			}
			out.GenesisHash = gHash
		}

		if allocRaw := meta.Get(metaGenesisAlloc); len(allocRaw) > 0 {
			var alloc map[types.Address]*big.Int
			if err := gobDecode(allocRaw, &alloc); err != nil {
				return err
			}
			out.GenesisAllocation = alloc
		}

		genBlock, err := getBlockByHeightInTx(tx, 0)
		if err != nil {
			return err
		}
		out.GenesisBlock = genBlock

		start := uint32(0)
		if hotLimit > 0 && latestHeight+1 > hotLimit {
			start = latestHeight + 1 - hotLimit
		}
		out.HotBlocks = make([]*Block, 0, latestHeight-start+1)
		for h := start; h <= latestHeight; h++ {
			b, err := getBlockByHeightInTx(tx, h)
			if err != nil {
				return err
			}
			out.HotBlocks = append(out.HotBlocks, b)
		}

		return loadWorldStateInTx(tx, out.Accounts, out.Tokens, out.TokenBalances, out.Allowances, out.Collections, out.Mints, out.ContractKV)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// getBlockByHeightInTx 在给定只读事务内按高度读取并解码区块。
func getBlockByHeightInTx(tx *bolt.Tx, height uint32) (*Block, error) {
	var hKey [4]byte
	binary.BigEndian.PutUint32(hKey[:], height)
	hashBytes := tx.Bucket(bucketHeightIndex).Get(hKey[:])
	if len(hashBytes) != 32 {
		return nil, fmt.Errorf("missing height index for height %d", height)
	}
	rawBlock := tx.Bucket(bucketBlocks).Get(hashBytes)
	if len(rawBlock) == 0 {
		return nil, fmt.Errorf("missing block data at height %d", height)
	}
	b := new(Block)
	if err := b.Decode(NewGobBlockDecoder(bytes.NewReader(rawBlock))); err != nil {
		return nil, fmt.Errorf("decode block at height %d: %w", height, err)
	}
	return b, nil
}

// loadWorldStateInTx 从只读事务的各个状态 Bucket 读取最新的世界状态映射。
func loadWorldStateInTx(
	tx *bolt.Tx,
	accounts map[types.Address]Account,
	tokens map[types.Address]*TokenInfo,
	tokenBalances map[TokenBalanceKey]*big.Int,
	allowances map[TokenAllowanceKey]*big.Int,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) error {
	if err := tx.Bucket(bucketAccounts).ForEach(func(k, v []byte) error {
		if len(k) != 20 {
			return fmt.Errorf("invalid account key length %d", len(k))
		}
		addr := types.AddressFromBytes(k)
		var acc Account
		if err := gobDecode(v, &acc); err != nil {
			return err
		}
		accounts[addr] = acc
		return nil
	}); err != nil {
		return err
	}

	if err := tx.Bucket(bucketTokens).ForEach(func(k, v []byte) error {
		if len(k) != 20 {
			return nil
		}
		addr := types.AddressFromBytes(k)
		var tok TokenInfo
		if err := gobDecode(v, &tok); err != nil {
			return err
		}
		tokens[addr] = &tok
		return nil
	}); err != nil {
		return err
	}

	if err := tx.Bucket(bucketTokenBalances).ForEach(func(k, v []byte) error {
		if len(k) != 40 {
			return nil
		}
		key := TokenBalanceKey{
			Token: types.AddressFromBytes(k[0:20]),
			Owner: types.AddressFromBytes(k[20:40]),
		}
		tokenBalances[key] = new(big.Int).SetBytes(v)
		return nil
	}); err != nil {
		return err
	}

	if err := tx.Bucket(bucketAllowances).ForEach(func(k, v []byte) error {
		if len(k) != 60 {
			return nil
		}
		key := TokenAllowanceKey{
			Token:   types.AddressFromBytes(k[0:20]),
			Owner:   types.AddressFromBytes(k[20:40]),
			Spender: types.AddressFromBytes(k[40:60]),
		}
		allowances[key] = new(big.Int).SetBytes(v)
		return nil
	}); err != nil {
		return err
	}

	if err := tx.Bucket(bucketCollections).ForEach(func(k, v []byte) error {
		h, err := types.HashFromBytes(k)
		if err != nil {
			return err
		}
		var col StoredCollection
		if err := gobDecode(v, &col); err != nil {
			return err
		}
		collections[h] = &col
		return nil
	}); err != nil {
		return err
	}

	if err := tx.Bucket(bucketMints).ForEach(func(k, v []byte) error {
		h, err := types.HashFromBytes(k)
		if err != nil {
			return err
		}
		var mint MintTx
		if err := gobDecode(v, &mint); err != nil {
			return err
		}
		mints[h] = &mint
		return nil
	}); err != nil {
		return err
	}

	return tx.Bucket(bucketContractState).ForEach(func(k, v []byte) error {
		valCopy := make([]byte, len(v))
		copy(valCopy, v)
		contractKV[string(k)] = valCopy
		return nil
	})
}

// GetBlockByHeight 按高度直接从 bbolt 索引查询并解码单个冷区块。
func (s *BoltStore) GetBlockByHeight(height uint32) (*Block, error) {
	var blk *Block
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		blk, err = getBlockByHeightInTx(tx, height)
		return err
	})
	return blk, err
}

// GetBlockByHash 按区块哈希直接从 bbolt 查询并解码单个冷区块。
func (s *BoltStore) GetBlockByHash(hash types.Hash) (*Block, error) {
	var blk *Block
	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketBlocks).Get(hash.ToSlice())
		if len(raw) == 0 {
			return fmt.Errorf("block with hash (%s) not found", hash.Hex())
		}
		b := new(Block)
		if err := b.Decode(NewGobBlockDecoder(bytes.NewReader(raw))); err != nil {
			return err
		}
		blk = b
		return nil
	})
	return blk, err
}

// GetTx 按交易哈希从 bbolt tx_index 桶读取交易本体及执行回执。
func (s *BoltStore) GetTx(hash types.Hash) (*Transaction, *TxReceipt, error) {
	var (
		outTx  *Transaction
		outRec *TxReceipt
	)
	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketTxIndex).Get(hash.ToSlice())
		if len(raw) == 0 {
			return fmt.Errorf("transaction with hash (%s) not found", hash.Hex())
		}
		var rec storedTxRecord
		if err := gobDecode(raw, &rec); err != nil {
			return err
		}
		outTx = rec.Tx
		r := rec.Receipt
		outRec = &r
		return nil
	})
	return outTx, outRec, err
}

// GetAddressTxHashes 合并读取旧版 address_txs 切片与新版 O(1) 追加索引 address_tx_idx 中该地址的全部交易哈希（按时间升序）。
func (s *BoltStore) GetAddressTxHashes(addr types.Address) ([]types.Hash, error) {
	var hashes []types.Hash
	err := s.db.View(func(tx *bolt.Tx) error {
		if raw := tx.Bucket(bucketAddressTxs).Get(addr.ToSlice()); len(raw) > 0 {
			if err := gobDecode(raw, &hashes); err != nil {
				return err
			}
		}
		if idxBkt := tx.Bucket(bucketAddressTxIdx); idxBkt != nil {
			prefix := addr.ToSlice()
			c := idxBkt.Cursor()
			for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
				if len(v) == 32 {
					h, err := types.HashFromBytes(v)
					if err == nil {
						hashes = append(hashes, h)
					}
				}
			}
		}
		return nil
	})
	return hashes, err
}

// GetLogs 利用 bbolt 游标在 [fromBlock, toBlock] 键区间内做范围扫描并返回匹配的事件日志。
func (s *BoltStore) GetLogs(fromBlock, toBlock uint32, addrFilter *types.Address, topic0Filter *types.Hash) ([]EthLog, error) {
	out := make([]EthLog, 0)
	err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(bucketLogs)
		if bkt == nil {
			return nil
		}
		var startKey [8]byte
		binary.BigEndian.PutUint32(startKey[0:4], fromBlock)
		c := bkt.Cursor()
		for k, v := c.Seek(startKey[:]); k != nil; k, v = c.Next() {
			if len(k) < 4 {
				continue
			}
			h := binary.BigEndian.Uint32(k[0:4])
			if h > toBlock {
				break
			}
			var lg EthLog
			if err := gobDecode(v, &lg); err != nil {
				return err
			}
			if addrFilter != nil && lg.Address != *addrFilter {
				continue
			}
			if topic0Filter != nil {
				if len(lg.Topics) == 0 || lg.Topics[0] != *topic0Filter {
					continue
				}
			}
			out = append(out, lg)
		}
		return nil
	})
	return out, err
}

// GetLatestCheckpointBefore 查找并返回高度不超过 maxHeight 的最新世界状态检查点；若不存在则返回 nil, nil。
func (s *BoltStore) GetLatestCheckpointBefore(maxHeight uint32) (*WorldStateCheckpoint, error) {
	var best *WorldStateCheckpoint
	err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(bucketCheckpoints)
		if bkt == nil {
			return nil
		}
		var targetKey [4]byte
		binary.BigEndian.PutUint32(targetKey[:], maxHeight)
		c := bkt.Cursor()
		k, v := c.Seek(targetKey[:])
		if k == nil {
			k, v = c.Last()
		} else if binary.BigEndian.Uint32(k[:4]) > maxHeight {
			k, v = c.Prev()
		}
		if k == nil || len(v) == 0 {
			return nil
		}
		var cp WorldStateCheckpoint
		if err := gobDecode(v, &cp); err != nil {
			return err
		}
		best = &cp
		return nil
	})
	return best, err
}

// LoadAll 在节点启动时以只读事务从 bbolt 中完整读取所有历史区块、回执、日志及各类状态，供内存状态重建。
func (s *BoltStore) LoadAll() (*PersistedChainData, error) {
	data := &PersistedChainData{
		Receipts:      make(map[types.Hash]*TxReceipt),
		AddressTxs:    make(map[types.Address][]types.Hash),
		Accounts:      make(map[types.Address]Account),
		Tokens:        make(map[types.Address]*TokenInfo),
		TokenBalances: make(map[TokenBalanceKey]*big.Int),
		Allowances:    make(map[TokenAllowanceKey]*big.Int),
		Collections:   make(map[types.Hash]*StoredCollection),
		Mints:         make(map[types.Hash]*MintTx),
		ContractKV:    make(map[string][]byte),
	}

	err := s.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(bucketMeta)
		latestBytes := meta.Get(metaLatestHeight)
		if len(latestBytes) != 4 {
			return nil
		}
		latestHeight := binary.BigEndian.Uint32(latestBytes)

		genesisBytes := meta.Get(metaGenesisHash)
		if len(genesisBytes) == 32 {
			gHash, err := types.HashFromBytes(genesisBytes)
			if err != nil {
				return err
			}
			data.GenesisHash = gHash
		}

		if allocRaw := meta.Get(metaGenesisAlloc); len(allocRaw) > 0 {
			var alloc map[types.Address]*big.Int
			if err := gobDecode(allocRaw, &alloc); err != nil {
				return err
			}
			data.GenesisAllocation = alloc
		}

		data.HasData = true
		heightIdx := tx.Bucket(bucketHeightIndex)
		blocksBkt := tx.Bucket(bucketBlocks)

		data.Blocks = make([]*Block, 0, latestHeight+1)
		for h := uint32(0); h <= latestHeight; h++ {
			var hKey [4]byte
			binary.BigEndian.PutUint32(hKey[:], h)
			hashBytes := heightIdx.Get(hKey[:])
			if len(hashBytes) != 32 {
				return fmt.Errorf("missing height index for height %d", h)
			}
			rawBlock := blocksBkt.Get(hashBytes)
			if len(rawBlock) == 0 {
				return fmt.Errorf("missing block data at height %d", h)
			}
			b := new(Block)
			if err := b.Decode(NewGobBlockDecoder(bytes.NewReader(rawBlock))); err != nil {
				return fmt.Errorf("decode block at height %d: %w", h, err)
			}
			data.Blocks = append(data.Blocks, b)
		}

		if err := tx.Bucket(bucketTxIndex).ForEach(func(k, v []byte) error {
			txHash, err := types.HashFromBytes(k)
			if err != nil {
				return err
			}
			var rec storedTxRecord
			if err := gobDecode(v, &rec); err != nil {
				return err
			}
			r := rec.Receipt
			data.Receipts[txHash] = &r
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketAddressTxs).ForEach(func(k, v []byte) error {
			if len(k) != 20 {
				return nil
			}
			addr := types.AddressFromBytes(k)
			var hashes []types.Hash
			if err := gobDecode(v, &hashes); err != nil {
				return err
			}
			data.AddressTxs[addr] = hashes
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketLogs).ForEach(func(k, v []byte) error {
			var lg EthLog
			if err := gobDecode(v, &lg); err != nil {
				return err
			}
			data.Logs = append(data.Logs, lg)
			return nil
		}); err != nil {
			return err
		}

		return loadWorldStateInTx(tx, data.Accounts, data.Tokens, data.TokenBalances, data.Allowances, data.Collections, data.Mints, data.ContractKV)
	})
	if err != nil {
		return nil, err
	}

	return data, nil
}

// Close 安全关闭底层 bbolt 数据库句柄。
func (s *BoltStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// gobEncode 使用 encoding/gob 将任意结构体编码为字节切片。
func gobEncode(v any) ([]byte, error) {
	buf := &bytes.Buffer{}
	if err := gob.NewEncoder(buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gobDecode 使用 encoding/gob 将字节切片反序列化到目标指针 dst 中。
func gobDecode(data []byte, dst any) error {
	return gob.NewDecoder(bytes.NewReader(data)).Decode(dst)
}
