package core

import (
	"errors"
	"fmt"
	"math/big"
	"sync"

	"github.com/yinfengjiujian/blockChain/types"
)

var (
	ErrAccountNotFound     = errors.New("account not found")
	ErrInsufficientBalance = errors.New("insufficient account balance")
)

type Account struct {
	Address types.Address
	Balance *big.Int
	Nonce   uint64
}

func (a *Account) BalanceBig() *big.Int {
	if a.Balance == nil {
		return big.NewInt(0)
	}
	return a.Balance
}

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

type AccountState struct {
	mu       sync.RWMutex
	accounts map[types.Address]*Account
}

func NewAccountState() *AccountState {
	return &AccountState{
		accounts: make(map[types.Address]*Account),
	}
}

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

func (s *AccountState) GetAccount(address types.Address) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.getAccountWithoutLock(address)
}

func (s *AccountState) GetAccountReadOnly(address types.Address) (Account, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	acc, ok := s.accounts[address]
	if !ok {
		return Account{Address: address, Balance: big.NewInt(0)}, false
	}
	return cloneAccount(*acc), true
}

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

func (s *AccountState) GetBalance(address types.Address) (*big.Int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	account, ok := s.accounts[address]
	if !ok {
		return big.NewInt(0), ErrAccountNotFound
	}
	return new(big.Int).Set(account.BalanceBig()), nil
}

func (s *AccountState) GetNonce(address types.Address) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	account, ok := s.accounts[address]
	if !ok {
		return 0
	}
	return account.Nonce
}

func (s *AccountState) IncrementNonce(address types.Address) {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	acc.Nonce++
}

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

func (s *AccountState) Credit(address types.Address, amount *big.Int) {
	if amount == nil || amount.Sign() <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	acc.Balance = new(big.Int).Add(acc.Balance, amount)
}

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

// Snapshot returns a deep copy of all accounts for atomic rollback.
func (s *AccountState) Snapshot() map[types.Address]Account {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := make(map[types.Address]Account, len(s.accounts))
	for addr, acc := range s.accounts {
		snap[addr] = cloneAccount(*acc)
	}
	return snap
}

// Restore replaces the current account map from a snapshot.
func (s *AccountState) Restore(snap map[types.Address]Account) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.accounts = make(map[types.Address]*Account, len(snap))
	for addr, acc := range snap {
		copied := cloneAccount(acc)
		s.accounts[addr] = &copied
	}
}

func (a *Account) String() string {
	return fmt.Sprintf("%s", a.BalanceBig().String())
}
