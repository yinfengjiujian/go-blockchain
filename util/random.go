// Package util 提供用于测试和模拟数据的随机区块、随机交易及随机字节生成工具函数。
package util

import (
	"crypto/rand"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// RandomBytes 生成指定长度的随机字节切片。
func RandomBytes(size int) []byte {
	token := make([]byte, size)
	rand.Read(token)
	return token
}

// RandomHash 生成一个随机的 32 字节 Hash。
func RandomHash() types.Hash {
	return types.HashFormBytes(RandomBytes(32))
}

// NewRandomTransaction 创建一笔带有指定字节长度随机负载的未签名交易。
func NewRandomTransaction(size int) *core.Transaction {
	return core.NewTransaction(RandomBytes(size))
}

// NewRandomTransactionWithSignature 创建一笔随机交易并使用给定私钥完成签名（GasPrice 设为 0），供单元测试使用。
func NewRandomTransactionWithSignature(t *testing.T, privKey crypto.PrivateKey, size int) *core.Transaction {
	tx := NewRandomTransaction(size)
	tx.GasPrice = big.NewInt(0)
	assert.Nil(t, tx.Sign(privKey))
	return tx
}

// NewRandomBlock 生成一个包含一笔随机已签名交易的未签名区块（高度、父哈希与 DataHash 均已填充），供单元测试使用。
func NewRandomBlock(t *testing.T, height uint32, prevBlockHash types.Hash) *core.Block {
	txSigner := crypto.GeneratePrivateKey()
	tx := NewRandomTransactionWithSignature(t, txSigner, 100)
	header := &core.Header{
		Version:       1,
		PrevBlockHash: prevBlockHash,
		Height:        height,
		Timestamp:     time.Now().UnixNano(),
	}
	b, err := core.NewBlock(header, []*core.Transaction{tx})
	assert.Nil(t, err)
	dataHash, err := core.CalculateDataHash(b.Transactions)
	assert.Nil(t, err)
	b.Header.DataHash = dataHash

	return b
}

// NewRandomBlockWithSignature 生成一个随机区块，并使用验证者私钥 pk 对其区块头进行签名。
func NewRandomBlockWithSignature(t *testing.T, pk crypto.PrivateKey, height uint32, prevHash types.Hash) *core.Block {
	b := NewRandomBlock(t, height, prevHash)
	assert.Nil(t, b.Sign(pk))

	return b
}
