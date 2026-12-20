package core

import (
	"errors"
	"fmt"
	"math/big"
	"sync"

	"github.com/yinfengjiujian/blockChain/types"
)

var (
	// ErrAccountNotFound 表示查询的账户地址尚未在状态树中存在。
	ErrAccountNotFound = errors.New("account not found")
	// ErrInsufficientBalance 表示账户可用原生代币余额不足以支付扣款或转账。
	ErrInsufficientBalance = errors.New("insufficient account balance")
)

// Account 表示链上单个账户的状态，记录原生代币余额与防重放交易序号。
type Account struct {
	Address types.Address // 20 字节账户地址
	Balance *big.Int      // 原生代币余额（单位 Wei）
	Nonce   uint64        // 已确认交易序号（每次成功执行一笔由该账户发起的交易递增 1）
}

// BalanceBig 安全返回账户余额 *big.Int，若 Balance 为 nil 则返回 0。
func (a *Account) BalanceBig() *big.Int {
	if a.Balance == nil {
		return big.NewInt(0)
	}
	return a.Balance
}

// cloneAccount 返回 Account 的深拷贝副本，避免共享 Balance 的 *big.Int 指针引发竞态或意外篡改。
func cloneAccount(a Account) Account {
	bal := big.NewInt(0)
	if a.Balance != nil {
		bal = new(big.Int).Set(a.Balance)
	}
	return Account{
		Address: a.Address,
		Balance: bal,
		Nonce:   a.Nonce,
	}
}

// AccountState 管理全网所有外部账户的余额与 Nonce 状态，支持并发读写以及快照/回滚。
type AccountState struct {
	mu       sync.RWMutex               // 读写锁，保护 accounts 映射
	accounts map[types.Address]*Account // 地址到账户状态的映射表
}

// NewAccountState 创建并返回一个空的 AccountState 实例。
func NewAccountState() *AccountState {
	return &AccountState{
		accounts: make(map[types.Address]*Account),
	}
}

// CreateAccount 在状态中创建指定地址的零余额账户；若账户已存在则直接返回现有对象。
func (s *AccountState) CreateAccount(address types.Address) *Account {
	s.mu.Lock()
	defer s.mu.Unlock()

	if acc, ok := s.accounts[address]; ok {
		return acc
	}
	acc := &Account{Address: address, Balance: big.NewInt(0), Nonce: 0}
	s.accounts[address] = acc
	return acc
}

// GetAccount 获取指定地址的账户对象指针；若尚未存在则自动初始化为零余额账户。
func (s *AccountState) GetAccount(address types.Address) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.getAccountWithoutLock(address)
}

// GetAccountReadOnly 以只读方式获取账户状态的值拷贝副本及存在标志，不会在状态中隐式创建新账户。
func (s *AccountState) GetAccountReadOnly(address types.Address) (Account, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	acc, ok := s.accounts[address]
	if !ok {
		return Account{Address: address, Balance: big.NewInt(0)}, false
	}
	return cloneAccount(*acc), true
}

// getAccountWithoutLock 在调用方已持有写锁的前提下获取或懒加载创建账户对象。
func (s *AccountState) getAccountWithoutLock(address types.Address) (*Account, error) {
	account, ok := s.accounts[address]
	if !ok {
		acc := &Account{Address: address, Balance: big.NewInt(0), Nonce: 0}
		s.accounts[address] = acc
		return acc, nil
	}
	if account.Balance == nil {
		account.Balance = big.NewInt(0)
	}
	return account, nil
}

// GetBalance 查询指定地址的原生代币余额副本（单位 Wei）；账户不存在时返回 0 和 ErrAccountNotFound。
func (s *AccountState) GetBalance(address types.Address) (*big.Int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	account, ok := s.accounts[address]
	if !ok {
		return big.NewInt(0), ErrAccountNotFound
	}
	return new(big.Int).Set(account.BalanceBig()), nil
}

// GetNonce 查询指定地址当前的 Nonce 值（账户不存在时返回 0）。
func (s *AccountState) GetNonce(address types.Address) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	account, ok := s.accounts[address]
	if !ok {
		return 0
	}
	return account.Nonce
}

// IncrementNonce 将指定地址的 Nonce 值加 1（若账户不存在则会先初始化）。
func (s *AccountState) IncrementNonce(address types.Address) {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	acc.Nonce++
}

// Debit 从指定地址扣减 amount Wei 余额（通常用于扣缴 Gas 费或手续费）；余额不足时返回 ErrInsufficientBalance。
func (s *AccountState) Debit(address types.Address, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	if acc.Balance.Cmp(amount) < 0 {
		return ErrInsufficientBalance
	}
	acc.Balance = new(big.Int).Sub(acc.Balance, amount)
	return nil
}

// Credit 向指定地址增加 amount Wei 余额（通常用于出块奖励/手续费结算或水龙头增发）。
func (s *AccountState) Credit(address types.Address, amount *big.Int) {
	if amount == nil || amount.Sign() <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	acc.Balance = new(big.Int).Add(acc.Balance, amount)
}

// SetBalance 直接覆写指定地址的原生代币余额（常用于创世状态初始化）。
func (s *AccountState) SetBalance(address types.Address, amount *big.Int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	if amount == nil {
		acc.Balance = big.NewInt(0)
	} else {
		acc.Balance = new(big.Int).Set(amount)
	}
}

// Transfer 原子地将 amount Wei 从 from 地址转移至 to 地址；余额不足或金额为负时返回错误。
func (s *AccountState) Transfer(from, to types.Address, amount *big.Int) error {
	if amount == nil || amount.Sign() < 0 {
		return errors.New("negative transfer amount")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fromAccount, err := s.getAccountWithoutLock(from)
	if err != nil {
		return err
	}

	if fromAccount.Balance.Cmp(amount) < 0 {
		return ErrInsufficientBalance
	}

	fromAccount.Balance = new(big.Int).Sub(fromAccount.Balance, amount)
	toAccount, _ := s.getAccountWithoutLock(to)
	toAccount.Balance = new(big.Int).Add(toAccount.Balance, amount)

	return nil
}

// Snapshot 生成所有账户状态的深拷贝快照，用于区块事务执行失败时的原子回滚或持久化。
func (s *AccountState) Snapshot() map[types.Address]Account {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := make(map[types.Address]Account, len(s.accounts))
	for addr, acc := range s.accounts {
		snap[addr] = cloneAccount(*acc)
	}
	return snap
}

// Restore 使用先前生成的快照完整替换当前内存中的账户映射表。
func (s *AccountState) Restore(snap map[types.Address]Account) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.accounts = make(map[types.Address]*Account, len(snap))
	for addr, acc := range snap {
		copied := cloneAccount(acc)
		s.accounts[addr] = &copied
	}
}

// WithReadLock 在持有只读锁期间将底层账户映射传递给回调 fn（用于零拷贝状态根计算，回调内严禁修改映射）。
func (s *AccountState) WithReadLock(fn func(accounts map[types.Address]*Account)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.accounts)
}

// String 返回账户余额的十进制字符串表示（实现 fmt.Stringer 接口）。
func (a *Account) String() string {
	return fmt.Sprintf("%s", a.BalanceBig().String())
}
