package core

import (
	"errors"
	"fmt"
	"sync"

	"github.com/yinfengjiujian/blockChain/types"
)

var (
	ErrAccountNotFound     = errors.New("account not found")
	ErrInsufficientBalance = errors.New("insufficient account balance")
)

type Account struct {
	Address types.Address
	Balance uint64
	Nonce   uint64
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
	acc := &Account{Address: address, Balance: 0, Nonce: 0}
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
		return Account{Address: address}, false
	}
	return *acc, true
}

func (s *AccountState) getAccountWithoutLock(address types.Address) (*Account, error) {
	account, ok := s.accounts[address]
	if !ok {
		acc := &Account{Address: address, Balance: 0, Nonce: 0}
		s.accounts[address] = acc
		return acc, nil
	}

	return account, nil
}

func (s *AccountState) GetBalance(address types.Address) (uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	account, ok := s.accounts[address]
	if !ok {
		return 0, ErrAccountNotFound
	}

	return account.Balance, nil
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

func (s *AccountState) Debit(address types.Address, amount uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	if acc.Balance < amount {
		return ErrInsufficientBalance
	}
	acc.Balance -= amount
	return nil
}

func (s *AccountState) SetBalance(address types.Address, amount uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc, _ := s.getAccountWithoutLock(address)
	acc.Balance = amount
}

func (s *AccountState) Transfer(from, to types.Address, amount uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	fromAccount, err := s.getAccountWithoutLock(from)
	if err != nil {
		return err
	}

	if fromAccount.Balance < amount {
		return ErrInsufficientBalance
	}

	fromAccount.Balance -= amount

	if s.accounts[to] == nil {
		s.accounts[to] = &Account{
			Address: to,
		}
	}

	s.accounts[to].Balance += amount

	return nil
}

// Snapshot returns a deep copy of all accounts for atomic rollback.
func (s *AccountState) Snapshot() map[types.Address]Account {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := make(map[types.Address]Account, len(s.accounts))
	for addr, acc := range s.accounts {
		snap[addr] = *acc
	}
	return snap
}

// Restore replaces the current account map from a snapshot.
func (s *AccountState) Restore(snap map[types.Address]Account) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.accounts = make(map[types.Address]*Account, len(snap))
	for addr, acc := range snap {
		copied := acc
		s.accounts[addr] = &copied
	}
}

func (a *Account) String() string {
	return fmt.Sprintf("%d", a.Balance)
}
