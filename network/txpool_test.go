package network

import (
	"math/rand"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/core"
)

func TestTxPool(t *testing.T) {
	txp := NewTxPool()
	assert.Equal(t, txp.Len(), 0)
}

func TestTxPoolAddTx(t *testing.T) {
	txp := NewTxPool()
	tx := core.NewTransaction([]byte("hello tx"))
	assert.Nil(t, txp.Add(tx))

	assert.Equal(t, txp.Len(), 1)
}

func TestSortTransactions(t *testing.T) {
	p := NewTxPool()

	txLens := 1000

	for i := 0; i < txLens; i++ {
		tx := core.NewTransaction([]byte(strconv.FormatInt(int64(i), 10)))
		tx.SetFirstSeen(int64(i * rand.Intn(1000000)))
		assert.Nil(t, p.Add(tx))
	}

	assert.Equal(t, p.Len(), txLens)

	trs := p.Transactions()

	for i := 0; i < len(trs)-1; i++ {
		assert.True(t, trs[i].FirstSeen() < trs[i+1].FirstSeen())
	}

}
