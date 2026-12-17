package core

import (
	"bytes"
	"encoding/gob"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, tr.Sign(privateKey))
	require.NoError(t, tr.Verify())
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
	toAddr := toPrivKey.PublicKey().Address()
	tx := &Transaction{
		To:       &toAddr,
		Value:    big.NewInt(666),
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21000,
	}

	assert.Nil(t, tx.Sign(fromPrivKey))
	assert.Nil(t, tx.Verify())
	assert.Equal(t, fromPrivKey.PublicKey().Address(), tx.From())

	// Decode back from Ethereum RawBytes and verify ecrecover matches sender
	decoded, err := DecodeRawEthTransaction(tx.RawBytes)
	require.NoError(t, err)
	assert.Equal(t, fromPrivKey.PublicKey().Address(), decoded.From())
	assert.Equal(t, toAddr, *decoded.To)
	assert.Equal(t, big.NewInt(666), decoded.Value)
}

func TestSignTransaction(t *testing.T) {
	privateKey := crypto.GeneratePrivateKey()
	tr := &Transaction{
		Data: []byte("duanml is ETH Go"),
	}

	assert.Nil(t, tr.Sign(privateKey))
	assert.Nil(t, tr.Verify())

	// Tampering FromAddr must fail signature verification
	otherPriKey := crypto.GeneratePrivateKey()
	tr.FromAddr = otherPriKey.PublicKey().Address()
	assert.NotNil(t, tr.Verify())
}

func TestTxEncodeDecode(t *testing.T) {
	tx := randomTxWithSignature(t)
	buf := &bytes.Buffer{}
	assert.Nil(t, tx.Encode(NewGobTxEncoder(buf)))
	tx.hash = types.Hash{}

	txDecode := new(Transaction)
	assert.Nil(t, txDecode.Decode(NewGobTxDecoder(buf)))

	assert.Equal(t, tx, txDecode)
}

func randomTxWithSignature(t *testing.T) *Transaction {
	privateKey := crypto.GeneratePrivateKey()
	tx := Transaction{
		Data:     []byte("Hello duanml"),
		GasPrice: big.NewInt(0),
		GasLimit: 50000,
	}
	assert.Nil(t, tx.Sign(privateKey))
	return &tx
}
