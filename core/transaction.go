package core

import (
	"encoding/gob"
	"fmt"
	"math/rand"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type TxType byte

const (
	TxTypeCollection TxType = iota
	TxTypeMint
)

type CollectionTx struct {
	Fee      int64
	MetaData []byte
}

type MintTx struct {
	Fee             int64
	NFT             types.Hash
	Collection      types.Hash
	MetaData        []byte
	CollectionOwner crypto.PublicKey
	Signature       crypto.Signature
}

type Transaction struct {
	Type      TxType
	TxInner   any    // only used for native NFT logic
	Data      []byte // any arbitrary data for the VM
	To        crypto.PublicKey
	Value     uint64
	Nonce     int64
	Form      crypto.PublicKey
	Signature *crypto.Signature
	hash      types.Hash
	firstSeen int64
}

func NewTransaction(data []byte) *Transaction {
	return &Transaction{
		Data:  data,
		Nonce: rand.Int63n(100000000000000),
	}
}

func (tr *Transaction) Hash(hasher Hasher[*Transaction]) types.Hash {
	if tr.hash.IsZero() {
		tr.hash = hasher.Hash(tr)
	}
	return tr.hash
}

func (tr *Transaction) Sign(privateKey crypto.PrivateKey) error {
	hash := tr.Hash(TxHasher{})
	sig, err := privateKey.Sign(hash.ToSlice())
	if err != nil {
		return err
	}

	tr.Form = privateKey.PublicKey()
	tr.Signature = sig

	return nil
}

func (tr *Transaction) Verify() error {
	if tr.Signature == nil {
		return fmt.Errorf("transaction has not signature")
	}

	hash := tr.Hash(TxHasher{})
	if !tr.Signature.Verify(tr.Form, hash.ToSlice()) {
		return fmt.Errorf("invalid transaction signature")
	}

	return nil
}

func (tr *Transaction) SetFirstSeen(t int64) {
	tr.firstSeen = t
}

func (tr *Transaction) FirstSeen() int64 {
	return tr.firstSeen
}

func (tr *Transaction) Encode(enc Encoder[*Transaction]) error {
	return enc.Encode(tr)
}

func (tr *Transaction) Decode(dec Decoder[*Transaction]) error {
	return dec.Decode(tr)
}

func init() {
	gob.Register(CollectionTx{})
	gob.Register(MintTx{})
}
