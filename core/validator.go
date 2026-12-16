package core

import (
	"bytes"
	"errors"
	"fmt"
)

var ErrBlockKnown = errors.New("block already known")

type Validator interface {
	ValidateBlock(b *Block) error
}

type BlockValidator struct {
	bc *BlockChain
}

func NewBlockValidator(bc *BlockChain) *BlockValidator {
	return &BlockValidator{
		bc: bc,
	}
}

// 区块加入前的 验证逻辑
func (bv *BlockValidator) ValidateBlock(b *Block) error {
	// 不能加入高度比当前区块低  的 区块
	if bv.bc.HasBlock(b.Height) {
		// return fmt.Errorf("chain already contains block (%d) with hash (%s)", b.Height, b.HashBlock(BlockHasher{}))
		return ErrBlockKnown
	}

	// 加入的区块必须是当前区块的高度 + 1 的 块，否则不行
	if b.Height != bv.bc.Height()+1 {
		return fmt.Errorf("block (%s) with height (%d) is too high => current height (%d)", b.HashBlock(BlockHasher{}),
			b.Height, bv.bc.Height())
	}

	// 获取当前加入区块的Header
	prevHeader, err := bv.bc.GetHeader(b.Height - 1)
	if err != nil {
		return err
	}
	// 对Header进行Hash  并且比较hash
	hash := BlockHasher{}.Hash(prevHeader)
	if hash != b.PrevBlockHash {
		return fmt.Errorf("the hash of the previous block (%s) is invalid", b.PrevBlockHash)
	}

	// 如果区块验证不通过，那么不能加入
	if err := b.Verify(); err != nil {
		return err
	}

	// PoA round-robin validator check when a validator set is configured.
	if expected, ok := bv.bc.ExpectedValidator(b.Height); ok {
		if !bytes.Equal(b.Validator, expected) {
			return fmt.Errorf("unexpected validator (%s) for height %d, expected (%s)",
				b.Validator.Address(), b.Height, expected.Address())
		}
	}

	return nil
}
