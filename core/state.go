package core

import (
	"fmt"
	"sync"
)

// State 表示线程安全的内存键值状态库，用于存储智能合约 VM 的持久化存储槽数据。
type State struct {
	mu   sync.RWMutex      // 读写锁，保护 data 映射的并发安全访问
	data map[string][]byte // 底层键值对存储映射
}

// NewState 创建并初始化一个空的合约键值状态实例。
func NewState() *State {
	return &State{
		data: make(map[string][]byte),
	}
}

// Put 将键值对写入状态库（对值字节切片做深拷贝以防外部修改影响内部状态）。
func (s *State) Put(k, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	copied := make([]byte, len(v))
	copy(copied, v)
	s.data[string(k)] = copied

	return nil
}

// Delete 从状态库中删除指定键对应的记录。
func (s *State) Delete(k []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.data, string(k))
	return nil
}

// Get 根据键查询对应的值副本；若键不存在则返回错误。
func (s *State) Get(k []byte) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key := string(k)
	value, ok := s.data[key]
	if !ok {
		return nil, fmt.Errorf("given key %s not found", key)
	}
	copied := make([]byte, len(value))
	copy(copied, value)
	return copied, nil
}

// Snapshot 返回所有 KV 条目的深拷贝快照，用于区块执行失败时的原子回滚或磁盘持久化。
func (s *State) Snapshot() map[string][]byte {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := make(map[string][]byte, len(s.data))
	for k, v := range s.data {
		copied := make([]byte, len(v))
		copy(copied, v)
		snap[k] = copied
	}
	return snap
}

// Restore 从先前保存的快照完整恢复 KV 状态映射（深拷贝）。
func (s *State) Restore(snap map[string][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data = make(map[string][]byte, len(snap))
	for k, v := range snap {
		copied := make([]byte, len(v))
		copy(copied, v)
		s.data[k] = copied
	}
}

// WithReadLock 在持有只读锁期间将底层 KV 映射传递给回调 fn（用于零拷贝状态根计算，回调内严禁修改映射）。
func (s *State) WithReadLock(fn func(data map[string][]byte)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.data)
}
