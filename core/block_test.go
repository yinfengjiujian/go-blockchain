package core

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func TestBlockHash(t *testing.T) {
	b := randomBlock(t, 0, types.Hash{})
	fmt.Println(b.HashBlock(BlockHasher{}))
}

func TestBlockSign(t *testing.T) {
	privaKey := crypto.GeneratePrivateKey()
	b := randomBlock(t, 0, types.Hash{})

	assert.Nil(t, b.Sign(privaKey))
	assert.NotNil(t, b.Signature)
}

func TestBlockVerify(t *testing.T) {
	privaKey := crypto.GeneratePrivateKey()
	b := randomBlock(t, 0, types.Hash{})

	assert.Nil(t, b.Sign(privaKey))
	assert.Nil(t, b.Verify())

	otherPrivaKey := crypto.GeneratePrivateKey()
	b.Validator = otherPrivaKey.PublicKey()

	assert.NotNil(t, b.Verify())

}

func randomBlock(t *testing.T, height uint32, prevBlockHash types.Hash) *Block {
	privaKey := crypto.GeneratePrivateKey()
	tx := randomTxWithSignature(t)
	h := &Header{
		Version:       1,
		PrevBlockHash: prevBlockHash,
		Height:        height,
		Timestamp:     time.Now().UnixNano(),
	}
	b, err := NewBlock(h, []*Transaction{tx})
	assert.Nil(t, err)
	dataHash, err := CalculateDataHash(b.Transactions)
	assert.Nil(t, err)
	b.Header.DataHash = dataHash
	assert.Nil(t, b.Sign(privaKey))
	return b
}
