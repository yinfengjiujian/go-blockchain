package core

import (
	"bytes"
	"errors"
	"fmt"
	"time"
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

// ValidateBlock checks block continuity, signatures, and PoA turn / timeout-skip rules.
func (bv *BlockValidator) ValidateBlock(b *Block) error {
	if bv.bc.HasBlock(b.Height) {
		return ErrBlockKnown
	}

	if b.Height != bv.bc.Height()+1 {
		return fmt.Errorf("block (%s) with height (%d) is too high => current height (%d)", b.HashBlock(BlockHasher{}),
			b.Height, bv.bc.Height())
	}

	prevHeader, err := bv.bc.GetHeader(b.Height - 1)
	if err != nil {
		return err
	}
	hash := BlockHasher{}.Hash(prevHeader)
	if hash != b.PrevBlockHash {
		return fmt.Errorf("the hash of the previous block (%s) is invalid", b.PrevBlockHash)
	}

	if err := b.Verify(); err != nil {
		return err
	}

	validators := bv.bc.Validators()
	if len(validators) > 0 {
		primaryIdx := int(b.Height) % len(validators)
		foundOffset := -1
		for offset := 0; offset < len(validators); offset++ {
			cand := validators[(primaryIdx+offset)%len(validators)]
			if bytes.Equal(b.Validator, cand) {
				foundOffset = offset
				break
			}
		}
		if foundOffset < 0 {
			return fmt.Errorf("validator (%s) is not in PoA validator set", b.Validator.Address().Hex())
		}

		if foundOffset > 0 {
			// Backup validators may step in only after primary slot timeout has elapsed.
			blockInterval := bv.bc.BlockInterval()
			if blockInterval <= 0 {
				blockInterval = 2 * time.Second
			}
			requiredDelay := time.Duration(foundOffset+1) * blockInterval
			elapsed := time.Duration(b.Timestamp - prevHeader.Timestamp)
			if elapsed < requiredDelay {
				return fmt.Errorf("out-of-turn validator (%s) at offset %d too early: elapsed=%s < required=%s",
					b.Validator.Address().Hex(), foundOffset, elapsed, requiredDelay)
			}
		}
	}

	return nil
}
