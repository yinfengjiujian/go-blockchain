package core

import (
	"fmt"
	"sync"

	"github.com/go-kit/log"
)

type BlockChain struct {
	logger        log.Logger
	headers       []*Header
	blocks        []*Block
	store         Storage
	validator     Validator
	lock          sync.RWMutex
	contractState *State // TODO make this an interface
}

func NewBlockChain(logger log.Logger, genesis *Block) (*BlockChain, error) {
	bc := &BlockChain{
		headers:       []*Header{},
		store:         NewMemoryStore(),
		logger:        logger,
		contractState: NewState(),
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

	// run vm code
	for _, tr := range b.Transactions {
		bc.logger.Log(
			"msg", "executing code",
			"len", len(tr.Data),
			"hash", tr.Hash(&TxHasher{}),
		)
		vm := NewVm(tr.Data, bc.contractState)
		if err := vm.Run(); err != nil {
			return err
		}

		// fmt.Printf("state => : %+v\n", vm.contractState.data)

		// result := vm.stack.Pop()
		// fmt.Printf("vm result => : %+v\n", result)

	}

	return bc.addBlockWithoutValidation(b)
}

// 获取指定区块高度的 block 返回
func (bc *BlockChain) GetBlock(height uint32) (*Block, error) {
	if height > bc.Height() {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	bc.lock.Lock()
	defer bc.lock.Unlock()

	return bc.blocks[height], nil
}

// 获取指定区块高度的 Header 返回
func (bc *BlockChain) GetHeader(height uint32) (*Header, error) {
	if height > bc.Height() {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	bc.lock.Lock()
	defer bc.lock.Unlock()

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

func (bc *BlockChain) addBlockWithoutValidation(b *Block) error {
	bc.lock.Lock()
	defer bc.lock.Unlock()
	bc.headers = append(bc.headers, b.Header)
	bc.blocks = append(bc.blocks, b)

	bc.logger.Log(
		"msg", "new block",
		"hash", b.HashBlock(BlockHasher{}),
		"height", b.Height,
		"Transactions", len(b.Transactions),
	)

	return bc.store.Put(b)
}
