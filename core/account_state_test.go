package core

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/crypto"
)

func TestAccounState(t *testing.T) {
	state := NewAccountState()

	address := crypto.GeneratePrivateKey().PublicKey().Address()
	account := state.CreateAccount(address)

	assert.Equal(t, account.Address, address)
	assert.Equal(t, big.NewInt(0), account.BalanceBig())

	fetchedAccount, err := state.GetAccount(address)
	assert.Nil(t, err)
	assert.Equal(t, fetchedAccount, account)
}

func TestTransferFailInsufficientBalance(t *testing.T) {
	state := NewAccountState()

	addressBob := crypto.GeneratePrivateKey().PublicKey().Address()
	addressAlice := crypto.GeneratePrivateKey().PublicKey().Address()

	state.SetBalance(addressBob, big.NewInt(99))
	accountAlice := state.CreateAccount(addressAlice)

	amount := big.NewInt(100)
	assert.NotNil(t, state.Transfer(addressBob, addressAlice, amount))
	assert.Equal(t, big.NewInt(0), accountAlice.BalanceBig())
}

func TestTransferSuccessEmpyToAccount(t *testing.T) {
	state := NewAccountState()

	addressBob := crypto.GeneratePrivateKey().PublicKey().Address()
	addressAlice := crypto.GeneratePrivateKey().PublicKey().Address()

	state.SetBalance(addressBob, big.NewInt(100))
	accountAlice := state.CreateAccount(addressAlice)

	amount := big.NewInt(100)
	assert.Nil(t, state.Transfer(addressBob, addressAlice, amount))
	assert.Equal(t, amount, accountAlice.BalanceBig())

	bobBal, err := state.GetBalance(addressBob)
	assert.Nil(t, err)
	assert.Equal(t, big.NewInt(0), bobBal)
}
