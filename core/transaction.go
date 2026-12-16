package core

import (
	"encoding/gob"
	"fmt"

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
		Nonce: 0,
	}
}

func (tr *Transaction) Hash(hasher Hasher[*Transaction]) types.Hash {
	if tr.hash.IsZero() {
		tr.hash = hasher.Hash(tr)
	}
	return tr.hash
}

func (tr *Transaction) Sign(privateKey crypto.PrivateKey) error {
	tr.Form = privateKey.PublicKey()
	tr.hash = types.Hash{}
	hash := tr.Hash(TxHasher{})
	sig, err := privateKey.Sign(hash.ToSlice())
	if err != nil {
		return err
	}

	tr.Signature = sig

	return nil
}

func (tr *Transaction) Verify() error {
	if tr.Signature == nil {
		return fmt.Errorf("transaction has not signature")
	}
	if len(tr.Form) == 0 {
		return fmt.Errorf("transaction has no sender public key")
	}

	// Recompute hash directly so any post-sign mutation invalidates verification.
	hash := TxHasher{}.Hash(tr)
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
