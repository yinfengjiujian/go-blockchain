package crypto

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGenerateAddress(t *testing.T) {
	privateKey := GeneratePrivateKey()
	publicKey := privateKey.PublicKey()
	address := publicKey.Address()

	fmt.Println(address)
}

func TestPrivateKeySignData(t *testing.T) {
	privateKey := GeneratePrivateKey()
	msg := []byte("Hello duanml, this is ETH")

	sign, err := privateKey.Sign(msg)
	assert.Nil(t, err)

	fmt.Println(sign)
}

func TestSignDataVerifySuccess(t *testing.T) {
	privateKey := GeneratePrivateKey()
	publicKey := privateKey.PublicKey()

	msg := []byte("Hello duanml, this is ETH")

	sign, err := privateKey.Sign(msg)
	assert.Nil(t, err)

	assert.True(t, sign.Verify(publicKey, msg))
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
