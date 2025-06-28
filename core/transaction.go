package core

import (
	"fmt"
	"math/rand"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type Transaction struct {
	Data      []byte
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
	sig, err := privateKey.Sign(tr.Data)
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

	if !tr.Signature.Verify(tr.Form, tr.Data) {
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
