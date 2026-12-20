package network

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
	"github.com/yinfengjiujian/blockChain/util"
)

func TestTxMaxLength(t *testing.T) {
	p := NewTxPool(1)
	p.Add(util.NewRandomTransaction(10))
	assert.Equal(t, 1, p.all.Count())

	p.Add(util.NewRandomTransaction(10))
	p.Add(util.NewRandomTransaction(10))
	p.Add(util.NewRandomTransaction(10))
	tx := util.NewRandomTransaction(100)
	p.Add(tx)
	assert.Equal(t, 1, p.all.Count())
	assert.True(t, p.Contains(tx.Hash(core.TxHasher{})))
}

func TestTxPoolAdd(t *testing.T) {
	p := NewTxPool(11)
	n := 10

	for i := 1; i <= n; i++ {
		tx := util.NewRandomTransaction(100)
		p.Add(tx)
		// cannot add twice
		p.Add(tx)

		assert.Equal(t, i, p.PendingCount())
		assert.Equal(t, i, p.pending.Count())
		assert.Equal(t, i, p.all.Count())
	}
}

func TestTxPoolMaxLength(t *testing.T) {
	maxLen := 10
	p := NewTxPool(maxLen)
	n := 100
	txx := []*core.Transaction{}

	for i := 0; i < n; i++ {
		tx := util.NewRandomTransaction(100)
		p.Add(tx)

		if i > n-(maxLen+1) {
			txx = append(txx, tx)
		}
	}

	assert.Equal(t, p.all.Count(), maxLen)
	assert.Equal(t, len(txx), maxLen)

	for _, tx := range txx {
		assert.True(t, p.Contains(tx.Hash(core.TxHasher{})))
	}
}

func TestTxSortedMapFirst(t *testing.T) {
	m := NewTxSortedMap()
	first := util.NewRandomTransaction(100)
	m.Add(first)
	m.Add(util.NewRandomTransaction(10))
	m.Add(util.NewRandomTransaction(10))
	m.Add(util.NewRandomTransaction(10))
	m.Add(util.NewRandomTransaction(10))
	assert.Equal(t, first, m.First())
}

func TestTxSortedMapAdd(t *testing.T) {
	m := NewTxSortedMap()
	n := 100

	for i := 0; i < n; i++ {
		tx := util.NewRandomTransaction(100)
		m.Add(tx)
		// cannot add the same twice
		m.Add(tx)

		assert.Equal(t, m.Count(), i+1)
		assert.True(t, m.Contains(tx.Hash(core.TxHasher{})))
		assert.Equal(t, len(m.lookup), m.txx.Len())
		assert.Equal(t, m.Get(tx.Hash(core.TxHasher{})), tx)
	}

	m.Clear()
	assert.Equal(t, m.Count(), 0)
	assert.Equal(t, len(m.lookup), 0)
	assert.Equal(t, m.txx.Len(), 0)
}

func TestTxSortedMapRemove(t *testing.T) {
	m := NewTxSortedMap()

	tx := util.NewRandomTransaction(100)
	m.Add(tx)
	assert.Equal(t, m.Count(), 1)

	m.Remove(tx.Hash(core.TxHasher{}))
	assert.Equal(t, m.Count(), 0)
	assert.False(t, m.Contains(tx.Hash(core.TxHasher{})))
}

func makeSignedPoolTx(t *testing.T, key crypto.PrivateKey, nonce uint64, gasPriceGwei int64, firstSeen int64) *core.Transaction {
	t.Helper()
	to := types.Address{0x42}
	chainID := big.NewInt(13370)
	tx := &core.Transaction{
		ChainID:  chainID,
		Nonce:    nonce,
		GasPrice: new(big.Int).Mul(big.NewInt(gasPriceGwei), big.NewInt(1_000_000_000)),
		GasLimit: 21_000,
		To:       &to,
		Value:    big.NewInt(1),
	}
	require.NoError(t, tx.SignEIP155(chainID, key))
	tx.SetFirstSeen(firstSeen)
	return tx
}

func TestTxPoolPendingOrderingGasPriceAndNonce(t *testing.T) {
	p := NewTxPool(100)
	senderA := crypto.GeneratePrivateKey()
	senderB := crypto.GeneratePrivateKey()
	senderC := crypto.GeneratePrivateKey()

	// Sender A: nonce 0 has low gas (2 Gwei), nonce 1 has very high gas (50 Gwei).
	// Nonce 0 MUST still precede nonce 1 for sender A!
	txA0 := makeSignedPoolTx(t, senderA, 0, 2, 10)
	txA1 := makeSignedPoolTx(t, senderA, 1, 50, 11)

	// Sender B: nonce 0 has medium gas (10 Gwei), arrived later than A0.
	txB0 := makeSignedPoolTx(t, senderB, 0, 10, 20)

	// Sender C: nonce 0 ties with B0 (10 Gwei), arrived earlier than B0.
	txC0 := makeSignedPoolTx(t, senderC, 0, 10, 15)

	p.Add(txA0)
	p.Add(txA1)
	p.Add(txB0)
	p.Add(txC0)

	ordered := p.Pending()
	require.Len(t, ordered, 4)

	// Expected order:
	// 1. C0 (10 Gwei, firstSeen=15) beats B0 (10 Gwei, firstSeen=20) and A0 (2 Gwei)
	// 2. B0 (10 Gwei) beats A0 (2 Gwei)
	// 3. A0 (2 Gwei) unlocks A1
	// 4. A1 (50 Gwei) now leads and comes next
	assert.Equal(t, txC0.Hash(core.TxHasher{}), ordered[0].Hash(core.TxHasher{}))
	assert.Equal(t, txB0.Hash(core.TxHasher{}), ordered[1].Hash(core.TxHasher{}))
	assert.Equal(t, txA0.Hash(core.TxHasher{}), ordered[2].Hash(core.TxHasher{}))
	assert.Equal(t, txA1.Hash(core.TxHasher{}), ordered[3].Hash(core.TxHasher{}))
}
