package network

import (
	"sort"
	"sync"

	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

type TxPool struct {
	mu        sync.Mutex
	all       *TxSortedMap
	pending   *TxSortedMap
	maxLength int
}

func NewTxPool(maxLength int) *TxPool {
	return &TxPool{
		all:       NewTxSortedMap(),
		pending:   NewTxSortedMap(),
		maxLength: maxLength,
	}
}

func (p *TxPool) Add(tx *core.Transaction) {
	p.mu.Lock()
	defer p.mu.Unlock()

	hash := tx.Hash(core.TxHasher{})
	if p.all.Contains(hash) {
		return
	}

	// Cap pending transactions per sender and reject duplicate (sender, nonce) spam.
	sender := tx.From()
	if !sender.IsZero() {
		senderCount := 0
		for _, existing := range p.pending.Copy() {
			if existing.From() == sender {
				if existing.Nonce == tx.Nonce {
					return
				}
				senderCount++
			}
		}
		if senderCount >= 20 {
			return
		}
	}

	// Prune the oldest transaction from both all and pending when full.
	if p.all.Count() >= p.maxLength {
		if oldest := p.all.First(); oldest != nil {
			oldestHash := oldest.Hash(core.TxHasher{})
			p.all.Remove(oldestHash)
			p.pending.Remove(oldestHash)
		}
	}

	p.all.Add(tx)
	p.pending.Add(tx)
}

func (p *TxPool) Contains(hash types.Hash) bool {
	return p.all.Contains(hash)
}

// Pending returns a thread-safe snapshot of pending transactions ordered by Nonce ascending.
func (p *TxPool) Pending() []*core.Transaction {
	txs := p.pending.Copy()
	sort.SliceStable(txs, func(i, j int) bool {
		if txs[i].Nonce != txs[j].Nonce {
			return txs[i].Nonce < txs[j].Nonce
		}
		return txs[i].FirstSeen() < txs[j].FirstSeen()
	})
	return txs
}

func (p *TxPool) ClearPending() {
	p.pending.Clear()
}

func (p *TxPool) RemovePending(hashes ...types.Hash) {
	for _, h := range hashes {
		p.pending.Remove(h)
	}
}

func (p *TxPool) PendingCount() int {
	return p.pending.Count()
}

type TxSortedMap struct {
	lock   sync.RWMutex
	lookup map[types.Hash]*core.Transaction
	txx    *types.List[*core.Transaction]
}

func NewTxSortedMap() *TxSortedMap {
	return &TxSortedMap{
		lookup: make(map[types.Hash]*core.Transaction),
		txx:    types.NewList[*core.Transaction](),
	}
}

func (t *TxSortedMap) First() *core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	if t.txx.Len() == 0 {
		return nil
	}
	first := t.txx.Get(0)
	return t.lookup[first.Hash(core.TxHasher{})]
}

func (t *TxSortedMap) Get(h types.Hash) *core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	return t.lookup[h]
}

func (t *TxSortedMap) Add(tx *core.Transaction) {
	hash := tx.Hash(core.TxHasher{})

	t.lock.Lock()
	defer t.lock.Unlock()

	if _, ok := t.lookup[hash]; !ok {
		t.lookup[hash] = tx
		t.txx.Insert(tx)
	}
}

func (t *TxSortedMap) Remove(h types.Hash) {
	t.lock.Lock()
	defer t.lock.Unlock()

	if tx, ok := t.lookup[h]; ok {
		t.txx.Remove(tx)
		delete(t.lookup, h)
	}
}

func (t *TxSortedMap) Copy() []*core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	out := make([]*core.Transaction, len(t.txx.Data))
	copy(out, t.txx.Data)
	return out
}

func (t *TxSortedMap) Count() int {
	t.lock.RLock()
	defer t.lock.RUnlock()

	return len(t.lookup)
}

func (t *TxSortedMap) Contains(h types.Hash) bool {
	t.lock.RLock()
	defer t.lock.RUnlock()

	_, ok := t.lookup[h]
	return ok
}

func (t *TxSortedMap) Clear() {
	t.lock.Lock()
	defer t.lock.Unlock()

	t.lookup = make(map[types.Hash]*core.Transaction)
	t.txx.Clear()
}
