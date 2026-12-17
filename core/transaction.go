package core

import (
	"encoding/gob"
	"fmt"
	"math/big"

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
	ChainID    *big.Int
	TxTypeByte byte
	Nonce      uint64
	GasPrice   *big.Int
	GasTipCap  *big.Int
	GasLimit   uint64
	To         *types.Address
	Value      *big.Int
	Data       []byte
	AccessList []AccessTuple

	// Optional native NFT metadata (for internal NFT transactions)
	Type      TxType
	TxInner   any
	Form      crypto.PublicKey
	Signature *crypto.Signature

	FromAddr types.Address
	V        *big.Int
	R        *big.Int
	S        *big.Int
	RawBytes []byte

	hash      types.Hash
	firstSeen int64
}

func NewTransaction(data []byte) *Transaction {
	return &Transaction{
		Data:     data,
		Value:    big.NewInt(0),
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 100_000,
	}
}

func (tr *Transaction) From() types.Address {
	if !tr.FromAddr.IsZero() {
		return tr.FromAddr
	}
	return tr.Form.Address()
}

func (tr *Transaction) ValueBig() *big.Int {
	if tr.Value == nil {
		return big.NewInt(0)
	}
	return tr.Value
}

func (tr *Transaction) EffectiveGasPrice(baseFee *big.Int) *big.Int {
	if tr.GasPrice == nil {
		return big.NewInt(0)
	}
	if tr.TxTypeByte != EthTxTypeEIP1559 {
		return new(big.Int).Set(tr.GasPrice)
	}
	tip := big.NewInt(0)
	if tr.GasTipCap != nil {
		tip = tr.GasTipCap
	}
	bf := big.NewInt(0)
	if baseFee != nil {
		bf = baseFee
	}
	sum := new(big.Int).Add(bf, tip)
	if sum.Cmp(tr.GasPrice) < 0 {
		return sum
	}
	return new(big.Int).Set(tr.GasPrice)
}

func (tr *Transaction) Hash(hasher Hasher[*Transaction]) types.Hash {
	if tr.hash.IsZero() {
		tr.hash = hasher.Hash(tr)
	}
	return tr.hash
}

func (tr *Transaction) Sign(privateKey crypto.PrivateKey) error {
	if tr.TxInner == nil {
		cid := tr.ChainID
		if cid == nil || cid.Sign() <= 0 {
			cid = big.NewInt(13370)
		}
		return tr.SignEIP155(cid, privateKey)
	}

	tr.Form = privateKey.PublicKey()
	tr.FromAddr = tr.Form.Address()
	tr.hash = types.Hash{}
	hash := tr.Hash(TxHasher{})
	sig, err := privateKey.SignDigest(hash.ToSlice())
	if err != nil {
		return err
	}
	tr.Signature = sig
	return nil
}

func (tr *Transaction) Verify() error {
	if len(tr.RawBytes) > 0 || tr.V != nil {
		return tr.VerifyEthSignature()
	}

	if tr.Signature == nil {
		return fmt.Errorf("transaction has not signature")
	}
	if len(tr.Form) == 0 {
		return fmt.Errorf("transaction has no sender public key")
	}

	hash := TxHasher{}.Hash(tr)
	if !tr.Signature.VerifyDigest(tr.Form, hash.ToSlice()) {
		return fmt.Errorf("invalid transaction signature")
	}
	if !tr.FromAddr.IsZero() && tr.FromAddr != tr.Form.Address() {
		return fmt.Errorf("transaction sender mismatch")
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
