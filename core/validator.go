package core

import (
	"bytes"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrBlockKnown 表示待验证区块的高度已经存在于本地链上，属于已知区块。
	ErrBlockKnown = errors.New("block already known")
	// ErrInvalidPrevHash 表示待验证区块的 PrevBlockHash 与本地父区块哈希不匹配（说明发生了链分叉）。
	ErrInvalidPrevHash = errors.New("invalid previous block hash")
	// ErrBlockTimestampInPast 表示待验证区块的时间戳早于父区块时间戳。
	ErrBlockTimestampInPast = errors.New("block timestamp precedes parent block timestamp")
	// ErrBlockTimestampInFuture 表示待验证区块的时间戳超过本地允许的最大未来时钟偏移。
	ErrBlockTimestampInFuture = errors.New("block timestamp is too far in the future")
)

// MaxFutureBlockDrift 定义 PoA 区块验证时允许的最大未来时钟偏移（防止备选验证者伪造未来时间戳提前抢出块）。
const MaxFutureBlockDrift = 15 * time.Second

// Validator 定义区块共识与合法性验证接口。
type Validator interface {
	ValidateBlock(b *Block) error
}

// BlockValidator 实现基于 PoA（权威证明）轮询与超时补位规则的区块验证器。
type BlockValidator struct {
	bc *BlockChain // 关联的本地区块链实例，用于查询当前链高度、父区块头与验证者列表
}

// NewBlockValidator 创建一个关联指定区块链实例的 BlockValidator。
func NewBlockValidator(bc *BlockChain) *BlockValidator {
	return &BlockValidator{
		bc: bc,
	}
}

// ValidateBlock 对传入区块执行完整校验：
// 1. 重复高度检查（已存在则返回 ErrBlockKnown）；
// 2. 高度连续性检查（必须等于当前链高度 + 1）；
// 3. 父区块哈希链接检查（PrevBlockHash 必须等于父区块头的哈希）；
// 4. 区块密码学验签与内部交易、DataHash 完整性校验（b.Verify()）；
// 5. PoA 共识轮次检查：主出块节点为 validators[height % N]；若非主节点出块，
//    则属于备选验证者超时补位（timeout-skip），必须满足与上一区块的时间间隔 >= (offset+1)*blockInterval。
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
		return fmt.Errorf("%w: %s", ErrInvalidPrevHash, b.PrevBlockHash)
	}

	if b.Timestamp < prevHeader.Timestamp {
		return fmt.Errorf("%w: block=%d parent=%d", ErrBlockTimestampInPast, b.Timestamp, prevHeader.Timestamp)
	}
	maxAllowedTS := time.Now().Add(MaxFutureBlockDrift).UnixNano()
	if b.Timestamp > maxAllowedTS {
		return fmt.Errorf("%w: block=%d maxAllowed=%d drift=%s", ErrBlockTimestampInFuture, b.Timestamp, maxAllowedTS, time.Duration(b.Timestamp-maxAllowedTS))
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
			// 仅当主出块者超时未出块时，顺位备选验证者才允许按偏移量接管出块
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
