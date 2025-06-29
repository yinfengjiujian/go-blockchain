package core

import (
	"bytes"
	"encoding/gob"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func TestNFTTransaction(t *testing.T) {
	collectionTx := CollectionTx{
		Fee:      200,
		MetaData: []byte("the beginning of a new collection"),
	}
	privateKey := crypto.GeneratePrivateKey()
	tr := &Transaction{
		Type:    TxTypeCollection,
		TxInner: collectionTx,
	}
	tr.Sign(privateKey)
	tr.hash = types.Hash{}

	buf := new(bytes.Buffer)
	assert.Nil(t, gob.NewEncoder(buf).Encode(tr))

	txDecoded := &Transaction{}
	assert.Nil(t, gob.NewDecoder(buf).Decode(txDecoded))

	assert.Equal(t, tr, txDecoded)
}

func TestNativeTransferTransaction(t *testing.T) {
	fromPrivKey := crypto.GeneratePrivateKey()
	toPrivKey := crypto.GeneratePrivateKey()
	tx := &Transaction{
		To:    toPrivKey.PublicKey(),
		Value: 666,
	}

	assert.Nil(t, tx.Sign(fromPrivKey))
}

func TestSignTransaction(t *testing.T) {
	privateKey := crypto.GeneratePrivateKey()
	tr := &Transaction{
		Data: []byte("duanml is ETH Go"),
	}

	assert.Nil(t, tr.Sign(privateKey))
	assert.Nil(t, tr.Verify())

	// 修改事务的公钥
	otherPriKey := crypto.GeneratePrivateKey()
	tr.Form = otherPriKey.PublicKey()

	// 验证应是错误的，不是nil
	assert.NotNil(t, tr.Verify())

}

func TestTxEncodeDecode(t *testing.T) {
	tx := randomTxWithSignature(t)
	buf := &bytes.Buffer{}
	// 给事务编码
	assert.Nil(t, tx.Encode(NewGobTxEncoder(buf)))
	tx.hash = types.Hash{}

	// 给事务解码
	txDecode := new(Transaction)
	assert.Nil(t, txDecode.Decode(NewGobTxDecoder(buf)))

	assert.Equal(t, tx, txDecode)

}

func randomTxWithSignature(t *testing.T) *Transaction {
	privateKey := crypto.GeneratePrivateKey()
	tx := Transaction{
		Data: []byte("Hello duanml"),
	}
	assert.Nil(t, tx.Sign(privateKey))
	return &tx
}
