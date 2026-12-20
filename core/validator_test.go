package core

import (
	"math/big"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func TestBlockValidatorTimestampBoundaries(t *testing.T) {
	val0 := crypto.GeneratePrivateKey()
	val1 := crypto.GeneratePrivateKey()
	now := time.Now().UnixNano()
	blockTime := 2 * time.Second

	dataHash, err := CalculateDataHash(nil)
	require.NoError(t, err)
	genesis, err := NewBlock(&Header{
		Version:   1,
		DataHash:  dataHash,
		Height:    0,
		Timestamp: now - int64(10*time.Second),
	}, nil)
	require.NoError(t, err)

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:        log.NewNopLogger(),
		Genesis:       genesis,
		Store:         NewMemoryStore(),
		Validators:    []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()},
		ChainID:       big.NewInt(13370),
		BlockInterval: blockTime,
	})
	require.NoError(t, err)

	build := func(ts int64, signer crypto.PrivateKey) *Block {
		b, err := NewBlock(&Header{
			Version:       1,
			DataHash:      dataHash,
			PrevBlockHash: BlockHasher{}.Hash(genesis.Header),
			Height:        1,
			Timestamp:     ts,
		}, nil)
		require.NoError(t, err)
		require.NoError(t, b.Sign(signer))
		return b
	}

	// Primary validator for height 1 is val1 (1 % 2 == 1).
	// 1. Timestamp earlier than parent must be rejected.
	err = bc.validator.ValidateBlock(build(genesis.Timestamp-int64(time.Second), val1))
	require.ErrorIs(t, err, ErrBlockTimestampInPast)

	// 2. Timestamp far in the future must be rejected for primary validator.
	err = bc.validator.ValidateBlock(build(time.Now().Add(MaxFutureBlockDrift+10*time.Second).UnixNano(), val1))
	require.ErrorIs(t, err, ErrBlockTimestampInFuture)

	// 3. Out-of-turn validator spoofing a far-future timestamp to bypass timeout-skip delay must be rejected.
	err = bc.validator.ValidateBlock(build(time.Now().Add(MaxFutureBlockDrift+10*time.Second).UnixNano(), val0))
	require.ErrorIs(t, err, ErrBlockTimestampInFuture)

	// 4. Out-of-turn validator within allowed time but before required delay must be rejected.
	err = bc.validator.ValidateBlock(build(genesis.Timestamp+int64(time.Second), val0))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too early")

	// 5. Out-of-turn validator after required delay (offset=1 -> 2 * blockTime = 4s) and within future drift is accepted.
	err = bc.validator.ValidateBlock(build(genesis.Timestamp+int64(2*blockTime+time.Second), val0))
	require.NoError(t, err)

	// 6. Valid primary validator block at current time is accepted and commits cleanly.
	b1 := build(time.Now().UnixNano(), val1)
	require.NoError(t, bc.AddBlock(b1))
	assert.Equal(t, uint32(1), bc.Height())

	// Also verify NewBlockFromPrevHeader and deprecated alias return matching headers.
	fromPrev, err := NewBlockFromPrevHeader(b1.Header, nil)
	require.NoError(t, err)
	assert.Equal(t, uint32(2), fromPrev.Height)
	assert.Equal(t, uint32(1), fromPrev.Version)
	assert.Equal(t, BlockHasher{}.Hash(b1.Header), fromPrev.PrevBlockHash)
	_ = types.Hash{}
}
