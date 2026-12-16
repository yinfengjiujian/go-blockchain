package core

import (
	"bytes"
	"fmt"
	"sync"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type BlockChainConfig struct {
	Logger            log.Logger
	Genesis           *Block
	Store             Storage
	Validators        []crypto.PublicKey
	GenesisAllocation map[types.Address]uint64
}

type BlockChain struct {
	logger          log.Logger
	headers         []*Header
	blocks          []*Block
	store           Storage
	validator       Validator
	validators      []crypto.PublicKey
	blockStore      map[types.Hash]*Block
	txStore         map[types.Hash]*Transaction
	txReceipts      map[types.Hash]*TxReceipt
	AccountState    *AccountState
	collectionState map[types.Hash]*StoredCollection
	mintState       map[types.Hash]*MintTx
	mintedNFTs      map[types.Hash]*MintTx
	lock            sync.RWMutex
	stateLock       sync.RWMutex
	contractState   *State
}

func NewBlockChain(logger log.Logger, genesis *Block) (*BlockChain, error) {
	return NewBlockChainWithConfig(BlockChainConfig{
		Logger:  logger,
		Genesis: genesis,
		Store:   NewMemoryStore(),
	})
}

func NewBlockChainWithConfig(cfg BlockChainConfig) (*BlockChain, error) {
	if cfg.Store == nil {
		cfg.Store = NewMemoryStore()
	}
	if cfg.Logger == nil {
		cfg.Logger = log.NewNopLogger()
	}

	accountState := NewAccountState()
	bc := &BlockChain{
		headers:         []*Header{},
		blocks:          []*Block{},
		store:           cfg.Store,
		logger:          cfg.Logger,
		validators:      cfg.Validators,
		contractState:   NewState(),
		blockStore:      make(map[types.Hash]*Block),
		txStore:         make(map[types.Hash]*Transaction),
		txReceipts:      make(map[types.Hash]*TxReceipt),
		AccountState:    accountState,
		collectionState: make(map[types.Hash]*StoredCollection),
		mintState:       make(map[types.Hash]*MintTx),
		mintedNFTs:      make(map[types.Hash]*MintTx),
	}
	bc.validator = NewBlockValidator(bc)

	persisted, err := cfg.Store.LoadAll()
	if err != nil {
		return nil, fmt.Errorf("load persisted chain: %w", err)
	}

	if persisted != nil && persisted.HasData {
		expectedGenesisHash := cfg.Genesis.HashBlock(BlockHasher{})
		if persisted.GenesisHash != expectedGenesisHash {
			return nil, fmt.Errorf("genesis hash mismatch: disk=%s config=%s", persisted.GenesisHash, expectedGenesisHash)
		}
		bc.restoreFromPersisted(persisted)
		bc.logger.Log(
			"msg", "restored blockchain from disk",
			"height", bc.Height(),
			"blocks", len(bc.blocks),
			"txs", len(bc.txStore),
		)
		return bc, nil
	}

	// Initialize genesis account balances only when creating a fresh chain.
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

func (bc *BlockChain) restoreFromPersisted(p *PersistedChainData) {
	bc.AccountState.Restore(p.Accounts)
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
	bc.txReceipts = p.Receipts
	if bc.txReceipts == nil {
		bc.txReceipts = make(map[types.Hash]*TxReceipt)
	}

	for _, b := range p.Blocks {
		bc.headers = append(bc.headers, b.Header)
		bc.blocks = append(bc.blocks, b)
		bc.blockStore[b.HashBlock(BlockHasher{})] = b
		for _, tx := range b.Transactions {
			bc.txStore[tx.Hash(TxHasher{})] = tx
		}
	}
}

func (bc *BlockChain) Close() error {
	if bc.store != nil {
		return bc.store.Close()
	}
	return nil
}

func (bc *BlockChain) SetValidator(v Validator) {
	bc.validator = v
}

// ExpectedValidator returns the PoA validator key responsible for the given block height.
func (bc *BlockChain) ExpectedValidator(height uint32) (crypto.PublicKey, bool) {
	if len(bc.validators) == 0 {
		return nil, false
	}
	return bc.validators[int(height)%len(bc.validators)], true
}

func (bc *BlockChain) Validators() []crypto.PublicKey {
	return bc.validators
}

// 添加一个区块
func (bc *BlockChain) AddBlock(b *Block) error {
	if err := bc.validator.ValidateBlock(b); err != nil {
		return err
	}
	return bc.addBlockWithoutValidation(b)
}

func (bc *BlockChain) GetBlockByHash(hash types.Hash) (*Block, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	block, ok := bc.blockStore[hash]
	if !ok {
		return nil, fmt.Errorf("block with hash (%s) not found", hash)
	}
	return block, nil
}

func (bc *BlockChain) GetTxByHash(hash types.Hash) (*Transaction, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	tx, ok := bc.txStore[hash]
	if !ok {
		return nil, fmt.Errorf("transaction with hash (%s) not found", hash)
	}
	return tx, nil
}

func (bc *BlockChain) GetTxReceipt(hash types.Hash) (*TxReceipt, bool) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	r, ok := bc.txReceipts[hash]
	if !ok {
		return nil, false
	}
	copied := *r
	return &copied, true
}

func (bc *BlockChain) GetCollection(hash types.Hash) (*StoredCollection, bool) {
	bc.stateLock.RLock()
	defer bc.stateLock.RUnlock()
	col, ok := bc.collectionState[hash]
	return col, ok
}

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

// 获取指定区块高度的 block 返回
func (bc *BlockChain) GetBlock(height uint32) (*Block, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	if len(bc.blocks) == 0 || height > uint32(len(bc.blocks)-1) {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	return bc.blocks[height], nil
}

// 获取指定区块高度的 Header 返回
func (bc *BlockChain) GetHeader(height uint32) (*Header, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	if len(bc.headers) == 0 || height > uint32(len(bc.headers)-1) {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	return bc.headers[height], nil
}

// 检验是否有区块，查看当前  参数区块 小于  区块高度
func (bc *BlockChain) HasBlock(height uint32) bool {
	return height <= bc.Height()
}

func (bc *BlockChain) Height() uint32 {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	if len(bc.headers) == 0 {
		return 0
	}
	return uint32(len(bc.headers) - 1)
}

func (bc *BlockChain) ValidateTxForPool(tx *Transaction) error {
	if err := tx.Verify(); err != nil {
		return err
	}
	if tx.Nonce < 0 {
		return fmt.Errorf("negative transaction nonce %d", tx.Nonce)
	}
	expected := bc.AccountState.GetNonce(tx.Form.Address())
	if uint64(tx.Nonce) < expected {
		return fmt.Errorf("stale transaction nonce %d < account nonce %d", tx.Nonce, expected)
	}
	return nil
}

// FilterExecutableTxs dry-runs candidate transactions against a state snapshot
// and returns executable transactions along with permanently invalid tx hashes to drop.
func (bc *BlockChain) FilterExecutableTxs(candidates []*Transaction) (executable []*Transaction, drop []types.Hash) {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	fullSnap := bc.snapshotWorldState()
	defer bc.restoreWorldState(fullSnap)

	executable = make([]*Transaction, 0, len(candidates))
	for _, tx := range candidates {
		txHash := tx.Hash(TxHasher{})
		if tx.Nonce < 0 {
			drop = append(drop, txHash)
			continue
		}
		expectedNonce := bc.AccountState.GetNonce(tx.Form.Address())
		if uint64(tx.Nonce) > expectedNonce {
			// Future nonce: keep in mempool until preceding nonces arrive.
			continue
		}
		if uint64(tx.Nonce) < expectedNonce {
			drop = append(drop, txHash)
			continue
		}

		txSnap := bc.snapshotWorldState()
		if err := bc.executeTransaction(tx); err != nil {
			bc.restoreWorldState(txSnap)
			drop = append(drop, txHash)
			bc.logger.Log("msg", "dropping invalid/failed tx during block assembly", "hash", txHash, "err", err)
			continue
		}
		executable = append(executable, tx)
	}
	return executable, drop
}

type worldStateSnapshot struct {
	accounts    map[types.Address]Account
	collections map[types.Hash]*StoredCollection
	mints       map[types.Hash]*MintTx
	mintedNFTs  map[types.Hash]*MintTx
	contractKV  map[string][]byte
}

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
		collections: cols,
		mints:       mints,
		mintedNFTs:  nfts,
		contractKV:  bc.contractState.Snapshot(),
	}
}

func (bc *BlockChain) restoreWorldState(s worldStateSnapshot) {
	bc.AccountState.Restore(s.accounts)
	bc.collectionState = s.collections
	bc.mintState = s.mints
	bc.mintedNFTs = s.mintedNFTs
	bc.contractState.Restore(s.contractKV)
}

// 对事务当中的其中一个功能处理，NFT  action
func (bc *BlockChain) handleNativeNFT(tx *Transaction) error {
	hash := tx.Hash(TxHasher{})

	switch t := tx.TxInner.(type) {
	case CollectionTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative collection fee %d", t.Fee)
		}
		if _, exists := bc.collectionState[hash]; exists {
			return fmt.Errorf("collection (%s) already exists", hash)
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(tx.Form.Address(), uint64(t.Fee)); err != nil {
				return err
			}
		}
		bc.collectionState[hash] = &StoredCollection{
			Tx:    t,
			Owner: tx.Form,
		}
		bc.logger.Log("msg", "created new NFT collection", "hash", hash, "owner", tx.Form.Address())
	case MintTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative mint fee %d", t.Fee)
		}
		col, ok := bc.collectionState[t.Collection]
		if !ok {
			return fmt.Errorf("collection (%s) does not exist on the blockchain", t.Collection)
		}
		if !bytes.Equal(col.Owner, tx.Form) {
			return fmt.Errorf("sender (%s) is not owner (%s) of collection (%s)",
				tx.Form.Address(), col.Owner.Address(), t.Collection)
		}
		if _, exists := bc.mintedNFTs[t.NFT]; exists {
			return fmt.Errorf("NFT (%s) already minted", t.NFT)
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(tx.Form.Address(), uint64(t.Fee)); err != nil {
				return err
			}
		}
		copied := t
		bc.mintState[hash] = &copied
		bc.mintedNFTs[t.NFT] = &copied

		bc.logger.Log("msg", "created new NFT mint", "NFT", t.NFT, "collection", t.Collection)
	default:
		return fmt.Errorf("unsupported tx type %v", t)
	}

	return nil
}

// 处理链上账户直接 转账逻辑  transfer
func (bc *BlockChain) handleNativeTransfer(tx *Transaction) error {
	fromAddr := tx.Form.Address()
	toAddr := tx.To.Address()

	fromAcc, fromErr := bc.AccountState.GetAccount(fromAddr)
	if fromErr != nil {
		return fromErr
	}
	toAcc, toErr := bc.AccountState.GetAccount(toAddr)
	if toErr != nil {
		return toErr
	}

	beforeFrom := fromAcc.Balance
	beforeTo := toAcc.Balance

	result := bc.AccountState.Transfer(fromAddr, toAddr, tx.Value)
	if result != nil {
		bc.logger.Log("msg", "on-chain transfer failed", "from", fromAddr, "to", toAddr, "err", result)
		return result
	}

	bc.logger.Log("msg", "on-chain transfer executed",
		"from", fromAddr,
		"from-balance", fmt.Sprintf("%d->%d", beforeFrom, fromAcc.Balance),
		"to", toAddr,
		"to-balance", fmt.Sprintf("%d->%d", beforeTo, toAcc.Balance),
		"value", tx.Value,
	)

	return nil
}

// executeTransaction checks sequential nonce, executes VM/NFT/transfer logic, and advances nonce.
func (bc *BlockChain) executeTransaction(tx *Transaction) error {
	if tx.Nonce < 0 {
		return fmt.Errorf("negative nonce %d", tx.Nonce)
	}
	expectedNonce := bc.AccountState.GetNonce(tx.Form.Address())
	if uint64(tx.Nonce) != expectedNonce {
		return fmt.Errorf("invalid nonce for %s: got %d, want %d", tx.Form.Address(), tx.Nonce, expectedNonce)
	}

	if err := bc.handleTransaction(tx); err != nil {
		return err
	}

	bc.AccountState.IncrementNonce(tx.Form.Address())
	return nil
}

// 对每个区块里的事务集合，进行处理，这里是单个事务
func (bc *BlockChain) handleTransaction(tx *Transaction) error {
	// If we have data inside execute that data on the VM.
	if len(tx.Data) > 0 {
		bc.logger.Log("msg", "executing code", "len", len(tx.Data), "hash", tx.Hash(&TxHasher{}))
		vm := NewVm(tx.Data, bc.contractState)
		if err := vm.Run(); err != nil {
			return err
		}
	}

	// If the txInner of the transaction is not nil we need to handle
	// the native NFT implementation.
	if tx.TxInner != nil {
		if err := bc.handleNativeNFT(tx); err != nil {
			return err
		}
	}

	// Handle the native transaction here
	if tx.Value > 0 {
		if err := bc.handleNativeTransfer(tx); err != nil {
			return err
		}
	}
	return nil
}

func (bc *BlockChain) addBlockWithoutValidation(b *Block) error {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	blockSnap := bc.snapshotWorldState()
	blockHash := b.HashBlock(BlockHasher{})
	receipts := make([]TxReceipt, 0, len(b.Transactions))

	for i := 0; i < len(b.Transactions); i++ {
		tx := b.Transactions[i]
		txHash := tx.Hash(TxHasher{})
		txSnap := bc.snapshotWorldState()

		if err := bc.executeTransaction(tx); err != nil {
			bc.restoreWorldState(txSnap)
			bc.logger.Log("msg", "transaction execution failed and rolled back", "tx", txHash, "err", err.Error())
			receipts = append(receipts, TxReceipt{
				TxHash:      txHash,
				BlockHeight: b.Height,
				BlockHash:   blockHash,
				Success:     false,
				Error:       err.Error(),
			})
			continue
		}

		receipts = append(receipts, TxReceipt{
			TxHash:      txHash,
			BlockHeight: b.Height,
			BlockHash:   blockHash,
			Success:     true,
		})
	}

	// Persist block, tx index, and updated world state to disk atomically before updating in-memory chain indices.
	persistedSnap := bc.snapshotWorldState()
	if err := bc.store.CommitBlock(
		b,
		receipts,
		persistedSnap.accounts,
		persistedSnap.collections,
		persistedSnap.mints,
		persistedSnap.contractKV,
	); err != nil {
		bc.restoreWorldState(blockSnap)
		return fmt.Errorf("commit block %d to storage: %w", b.Height, err)
	}

	bc.lock.Lock()
	bc.headers = append(bc.headers, b.Header)
	bc.blocks = append(bc.blocks, b)
	bc.blockStore[blockHash] = b

	for i, tx := range b.Transactions {
		txHash := tx.Hash(TxHasher{})
		bc.txStore[txHash] = tx
		r := receipts[i]
		bc.txReceipts[txHash] = &r
	}
	bc.lock.Unlock()

	bc.logger.Log(
		"msg", "new block committed",
		"height", b.Height,
		"hash", blockHash,
		"validator", b.Validator.Address(),
		"txs", len(b.Transactions),
	)

	return nil
}
