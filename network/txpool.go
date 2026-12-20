package network

import (
	"bytes"
	"math/big"
	"sort"
	"sync"

	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

// TxPool 管理节点接收到的待打包交易内存池（Mempool），负责去重、单地址 O(1) 限流索引、容量淘汰及按 Nonce 排序。
type TxPool struct {
	mu        sync.Mutex                               // 互斥锁，串行化 Add/Requeue/Remove 时的多表一致性更新
	all       *TxSortedMap                             // 已见过的全部交易缓存（用于网络广播去重与容量上限控制）
	pending   *TxSortedMap                             // 当前待出块打包的交易集合
	bySender  map[types.Address]map[uint64]types.Hash  // pending 中发送方地址 -> Nonce -> 交易哈希的 O(1) 索引
	maxLength int                                      // 交易池允许缓存的最大交易数量上限
}

// NewTxPool 创建并返回一个指定最大容量上限 maxLength 的 TxPool 实例。
func NewTxPool(maxLength int) *TxPool {
	return &TxPool{
		all:       NewTxSortedMap(),
		pending:   NewTxSortedMap(),
		bySender:  make(map[types.Address]map[uint64]types.Hash),
		maxLength: maxLength,
	}
}

// trackPendingLocked 在已持有 p.mu 的前提下将交易登记到 bySender 索引。
func (p *TxPool) trackPendingLocked(tx *core.Transaction, hash types.Hash) {
	sender := tx.From()
	if sender.IsZero() {
		return
	}
	nonces := p.bySender[sender]
	if nonces == nil {
		nonces = make(map[uint64]types.Hash)
		p.bySender[sender] = nonces
	}
	nonces[tx.Nonce] = hash
}

// untrackPendingLocked 在已持有 p.mu 的前提下从 bySender 索引移除交易。
func (p *TxPool) untrackPendingLocked(tx *core.Transaction, hash types.Hash) {
	if tx == nil {
		return
	}
	sender := tx.From()
	if sender.IsZero() {
		return
	}
	if nonces, ok := p.bySender[sender]; ok {
		if existingHash, exists := nonces[tx.Nonce]; exists && existingHash == hash {
			delete(nonces, tx.Nonce)
		}
		if len(nonces) == 0 {
			delete(p.bySender, sender)
		}
	}
}

// addLocked 在已持有 p.mu 的前提下执行限流检查、容量淘汰并写入 all 与 pending。
func (p *TxPool) addLocked(tx *core.Transaction, skipAllCheck bool) {
	hash := tx.Hash(core.TxHasher{})
	if skipAllCheck {
		if p.pending.Contains(hash) {
			return
		}
	} else if p.all.Contains(hash) {
		return
	}

	// O(1) 限制单个发送方在 pending 中的排队数量并拦截同 (sender, nonce) 重复交易
	sender := tx.From()
	if !sender.IsZero() {
		if nonces := p.bySender[sender]; nonces != nil {
			if _, dup := nonces[tx.Nonce]; dup {
				return
			}
			if len(nonces) >= 20 {
				return
			}
		}
	}

	// 池满时从 all 与 pending 中同时淘汰最早加入的交易
	if p.all.Count() >= p.maxLength && !p.all.Contains(hash) {
		if oldest := p.all.First(); oldest != nil {
			oldestHash := oldest.Hash(core.TxHasher{})
			p.all.Remove(oldestHash)
			if removed := p.pending.Get(oldestHash); removed != nil {
				p.pending.Remove(oldestHash)
				p.untrackPendingLocked(removed, oldestHash)
			}
		}
	}

	p.all.Add(tx)
	p.pending.Add(tx)
	p.trackPendingLocked(tx, hash)
}

// Add 将一笔已验签交易加入交易池（经 all 去重、O(1) 单地址限流及容量淘汰）。
func (p *TxPool) Add(tx *core.Transaction) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addLocked(tx, false)
}

// Requeue 将分叉重组中被孤立的有效交易重新放回待打包队列 pending，
// 绕过 all 历史去重检查以免刚刚从本地池打包出去的交易在回滚后丢失。
func (p *TxPool) Requeue(tx *core.Transaction) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addLocked(tx, true)
}

// Contains 判断指定哈希的交易是否已存在于交易池历史记录 all 中。
func (p *TxPool) Contains(hash types.Hash) bool {
	return p.all.Contains(hash)
}

// Pending 返回当前所有待打包交易的线程安全快照切片。
// 排序规则：同一发送方内部严格按 Nonce 升序排列（保证连续不跳号）；
// 不同发送方之间优先挑选队头 GasPrice 更高的交易（相同 GasPrice 按首次接收时间升序）。
func (p *TxPool) Pending() []*core.Transaction {
	txs := p.pending.Copy()
	if len(txs) <= 1 {
		return txs
	}

	bySender := make(map[types.Address][]*core.Transaction)
	for _, tx := range txs {
		sender := tx.From()
		bySender[sender] = append(bySender[sender], tx)
	}

	senders := make([]types.Address, 0, len(bySender))
	for sender, list := range bySender {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Nonce != list[j].Nonce {
				return list[i].Nonce < list[j].Nonce
			}
			return list[i].FirstSeen() < list[j].FirstSeen()
		})
		senders = append(senders, sender)
	}
	// 先按地址排序以保证完全等价时的结果确定性
	sort.Slice(senders, func(i, j int) bool {
		return bytes.Compare(senders[i][:], senders[j][:]) < 0
	})

	heads := make([]int, len(senders))
	out := make([]*core.Transaction, 0, len(txs))
	for len(out) < len(txs) {
		bestIdx := -1
		var bestTx *core.Transaction
		for i, sender := range senders {
			h := heads[i]
			list := bySender[sender]
			if h >= len(list) {
				continue
			}
			cand := list[h]
			if bestIdx < 0 || txBeats(cand, bestTx) {
				bestIdx = i
				bestTx = cand
			}
		}
		if bestIdx < 0 {
			break
		}
		out = append(out, bestTx)
		heads[bestIdx]++
	}
	return out
}

// txBeats 判断不同发送方的队头候选交易 a 是否应排在 b 之前：
// GasPrice 更高者优先；若相同则首次接收时间更早者优先。
func txBeats(a, b *core.Transaction) bool {
	gpA := a.EffectiveGasPrice(nil)
	gpB := b.EffectiveGasPrice(nil)
	if gpA == nil {
		gpA = big.NewInt(0)
	}
	if gpB == nil {
		gpB = big.NewInt(0)
	}
	if c := gpA.Cmp(gpB); c != 0 {
		return c > 0
	}
	return a.FirstSeen() < b.FirstSeen()
}

// ClearPending 清空所有待打包交易列表与发送方 Nonce 索引（保留 all 去重缓存）。
func (p *TxPool) ClearPending() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending.Clear()
	p.bySender = make(map[types.Address]map[uint64]types.Hash)
}

// RemovePending 从待打包队列及发送方索引中移除指定哈希列表对应的交易（通常在区块打包或同步上链后调用）。
func (p *TxPool) RemovePending(hashes ...types.Hash) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range hashes {
		if tx := p.pending.Get(h); tx != nil {
			p.pending.Remove(h)
			p.untrackPendingLocked(tx, h)
		}
	}
}

// PendingCount 返回当前待打包队列中的交易数量。
func (p *TxPool) PendingCount() int {
	return p.pending.Count()
}

// PendingNonce 基于链上已确认 Nonce 计算指定地址在交易池中的下一个连续可用 Nonce（用于 eth_getTransactionCount("pending") 与水龙头防跳号）。
func (p *TxPool) PendingNonce(addr types.Address, confirmed uint64) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	nonces := p.bySender[addr]
	n := confirmed
	for nonces != nil {
		if _, exists := nonces[n]; !exists {
			break
		}
		n++
	}
	return n
}

// TxSortedMap 是一个维护插入顺序且支持 O(1) 哈希查找的并发安全交易容器。
type TxSortedMap struct {
	lock   sync.RWMutex                        // 读写锁，保护 lookup 与 txx 一致性
	lookup map[types.Hash]*core.Transaction    // 交易哈希 -> 交易对象快速索引
	txx    *types.List[*core.Transaction]      // 按插入顺序存储的交易列表
}

// NewTxSortedMap 创建并初始化一个空的 TxSortedMap。
func NewTxSortedMap() *TxSortedMap {
	return &TxSortedMap{
		lookup: make(map[types.Hash]*core.Transaction),
		txx:    types.NewList[*core.Transaction](),
	}
}

// First 返回最早插入的交易对象；若容器为空则返回 nil。
func (t *TxSortedMap) First() *core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	if t.txx.Len() == 0 {
		return nil
	}
	first := t.txx.Get(0)
	return t.lookup[first.Hash(core.TxHasher{})]
}

// Get 根据交易哈希从容器中查找对应交易；不存在时返回 nil。
func (t *TxSortedMap) Get(h types.Hash) *core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	return t.lookup[h]
}

// Add 向容器添加一笔交易（若哈希已存在则忽略，否则追加至队尾）。
func (t *TxSortedMap) Add(tx *core.Transaction) {
	hash := tx.Hash(core.TxHasher{})

	t.lock.Lock()
	defer t.lock.Unlock()

	if _, ok := t.lookup[hash]; !ok {
		t.lookup[hash] = tx
		t.txx.Insert(tx)
	}
}

// Remove 根据交易哈希从有序列表和索引字典中删除对应交易。
func (t *TxSortedMap) Remove(h types.Hash) {
	t.lock.Lock()
	defer t.lock.Unlock()

	if tx, ok := t.lookup[h]; ok {
		t.txx.Remove(tx)
		delete(t.lookup, h)
	}
}

// Copy 返回当前容器内所有交易指针的切片浅拷贝（按插入顺序）。
func (t *TxSortedMap) Copy() []*core.Transaction {
	t.lock.RLock()
	defer t.lock.RUnlock()

	out := make([]*core.Transaction, len(t.txx.Data))
	copy(out, t.txx.Data)
	return out
}

// Count 返回容器中当前包含的交易总数。
func (t *TxSortedMap) Count() int {
	t.lock.RLock()
	defer t.lock.RUnlock()

	return len(t.lookup)
}

// Contains 检查容器中是否存在指定哈希的交易。
func (t *TxSortedMap) Contains(h types.Hash) bool {
	t.lock.RLock()
	defer t.lock.RUnlock()

	_, ok := t.lookup[h]
	return ok
}

// Clear 清空容器中的所有交易记录。
func (t *TxSortedMap) Clear() {
	t.lock.Lock()
	defer t.lock.Unlock()

	t.lookup = make(map[types.Hash]*core.Transaction)
	t.txx.Clear()
}
