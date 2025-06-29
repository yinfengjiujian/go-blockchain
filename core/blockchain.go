package core

import (
	"fmt"
	"sync"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type BlockChain struct {
	logger          log.Logger
	headers         []*Header
	blocks          []*Block
	store           Storage
	validator       Validator
	blockStore      map[types.Hash]*Block
	txStore         map[types.Hash]*Transaction
	AccountState    *AccountState
	collectionState map[types.Hash]*CollectionTx
	mintState       map[types.Hash]*MintTx
	lock            sync.RWMutex
	stateLock       sync.RWMutex
	contractState   *State // TODO make this an interface
}

func NewBlockChain(logger log.Logger, genesis *Block) (*BlockChain, error) {

	// TODO: read this from disk later on
	accountState := NewAccountState()
	coinbase := crypto.PublicKey{}
	logger.Log("createBlockChain", "->>>>>>>>>"+coinbase.Address().String())
	accountState.CreateAccount(coinbase.Address())

	bc := &BlockChain{
		headers:         []*Header{},
		store:           NewMemoryStore(),
		logger:          logger,
		contractState:   NewState(),
		blockStore:      make(map[types.Hash]*Block),
		txStore:         make(map[types.Hash]*Transaction),
		AccountState:    accountState,
		collectionState: make(map[types.Hash]*CollectionTx),
		mintState:       make(map[types.Hash]*MintTx),
	}
	bc.validator = NewBlockValidator(bc)

	err := bc.addBlockWithoutValidation(genesis)

	return bc, err
}

func (bc *BlockChain) SetValidator(v Validator) {
	bc.validator = v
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

// 获取指定区块高度的 block 返回
func (bc *BlockChain) GetBlock(height uint32) (*Block, error) {
	if height > bc.Height() {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	bc.lock.RLock()
	defer bc.lock.RUnlock()

	return bc.blocks[height], nil
}

// 获取指定区块高度的 Header 返回
func (bc *BlockChain) GetHeader(height uint32) (*Header, error) {
	if height > bc.Height() {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	bc.lock.RLock()
	defer bc.lock.RUnlock()

	return bc.headers[height], nil
}

// 检验是否有区块，查看当前  参数区块 小于  区块高度
func (bc *BlockChain) HasBlock(height uint32) bool {
	return height <= bc.Height()
}

func (bc *BlockChain) Height() uint32 {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	return uint32(len(bc.headers) - 1)
}

// 对事务当中的其中一个功能处理，NFT  action
func (bc *BlockChain) handleNativeNFT(tx *Transaction) error {
	hash := tx.Hash(TxHasher{})

	switch t := tx.TxInner.(type) {
	case CollectionTx:
		bc.collectionState[hash] = &t
		bc.logger.Log("msg", "created new NFT collection", "hash", hash)
	case MintTx:
		_, ok := bc.collectionState[t.Collection]
		if !ok {
			return fmt.Errorf("collection (%s) does not exist on the blockchain", t.Collection)
		}
		bc.mintState[hash] = &t

		bc.logger.Log("msg", "created new NFT mint", "NFT", t.NFT, "collection", t.Collection)
	default:
		return fmt.Errorf("unsupported tx type %v", t)
	}

	return nil
}

// 处理链上账户直接 转账逻辑  transfer
func (bc *BlockChain) handleNativeTransfer(tx *Transaction) error {
	fromAcc, fromErr := bc.AccountState.GetAccount(tx.Form.Address())
	if fromErr != nil {
		bc.logger.Log("err", fromErr)
		return fromErr
	}
	toAcc, toErr := bc.AccountState.GetAccount(tx.To.Address())
	if toErr != nil {
		bc.logger.Log("err", toErr)
		return toErr
	}

	bc.logger.Log("msg", "before transfe successful =>>>>>>>>",
		"from", tx.Form.Address(),
		"from-balance", fromAcc.Balance,
		"to", tx.To.Address(),
		"to-balance", toAcc.Balance,
		"value", tx.Value)

	result := bc.AccountState.Transfer(tx.Form.Address(), tx.To.Address(), tx.Value)

	if result != nil {
		bc.logger.Log("msg", "On-chain transfer failed=>>>>>>>>>>>>>", "from", tx.Form.Address(), "to", tx.To.Address())
	} else {
		bc.logger.Log("msg", "after transfe successful =>>>>>>>>",
			"from", tx.Form.Address(),
			"from-balance", fromAcc.Balance,
			"to", tx.To.Address(),
			"to-balance", toAcc.Balance,
			"value", tx.Value)
	}

	return result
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
	// the native NFT implemtation.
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

	for i := 0; i < len(b.Transactions); i++ {
		if err := bc.handleTransaction(b.Transactions[i]); err != nil {
			bc.logger.Log("error", err.Error())

			// b.Transactions[i] = b.Transactions[len(b.Transactions)-1]
			// b.Transactions = b.Transactions[:len(b.Transactions)-1]
			continue
		}
	}

	bc.lock.Lock()
	defer bc.lock.Unlock()
	bc.headers = append(bc.headers, b.Header)
	bc.blocks = append(bc.blocks, b)

	bc.blockStore[b.HashBlock(BlockHasher{})] = b

	for _, tx := range b.Transactions {
		bc.txStore[tx.Hash(TxHasher{})] = tx
	}

	bc.logger.Log(
		"msg", "new block",
		"hash", b.HashBlock(BlockHasher{}),
		"time", b.Timestamp,
		"height", b.Height,
		"Transactions", len(b.Transactions),
	)

	return bc.store.Put(b)
}
