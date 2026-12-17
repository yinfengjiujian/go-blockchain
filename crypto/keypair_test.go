package crypto

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAddress(t *testing.T) {
	privateKey := GeneratePrivateKey()
	publicKey := privateKey.PublicKey()
	address := publicKey.Address()

	fmt.Println(address.Hex())
	assert.Len(t, address.ToSlice(), 20)
}

func TestKnownEthereumAddressDerivation(t *testing.T) {
	// Standard Ethereum Hardhat/Anvil account #0 private key
	pk, err := PrivateKeyFromHex("ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80")
	require.NoError(t, err)
	assert.Equal(t, "0xf39fd6e51aad88f6f4ce6ab8827279cfffb92266", pk.PublicKey().Address().Hex())
}

func TestPrivateKeySignData(t *testing.T) {
	privateKey := GeneratePrivateKey()
	msg := []byte("Hello duanml, this is ETH")

	sign, err := privateKey.Sign(msg)
	assert.Nil(t, err)
	assert.NotNil(t, sign)
}

func TestSignDataVerifySuccess(t *testing.T) {
	privateKey := GeneratePrivateKey()
	publicKey := privateKey.PublicKey()

	msg := []byte("Hello duanml, this is ETH")

	sign, err := privateKey.Sign(msg)
	assert.Nil(t, err)
	assert.True(t, sign.Verify(publicKey, msg))

	digest := Keccak256(msg)
	recPub, recAddr, err := Ecrecover(digest[:], sign.R, sign.S, sign.V)
	require.NoError(t, err)
	assert.Equal(t, publicKey, recPub)
	assert.Equal(t, publicKey.Address(), recAddr)
}

func TestSignDataVerifyFail(t *testing.T) {
	privateKey := GeneratePrivateKey()
	publicKey := privateKey.PublicKey()

	msg := []byte("Hello duanml, this is ETH")

	sign, err := privateKey.Sign(msg)
	assert.Nil(t, err)

	assert.False(t, sign.Verify(publicKey, []byte("yes this is false")))

	otherPrivaKey := GeneratePrivateKey()
	otherPublicKey := otherPrivaKey.PublicKey()

	assert.False(t, sign.Verify(otherPublicKey, msg))
}
