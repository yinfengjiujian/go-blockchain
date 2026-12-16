package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type Header struct {
	Version       uint32
	DataHash      types.Hash
	PrevBlockHash types.Hash
	Timestamp     int64
	Height        uint32
}

type Block struct {
	*Header
	Transactions []*Transaction
	Validator    crypto.PublicKey
	Signature    *crypto.Signature
	Hash         types.Hash
}

func (h *Header) Bytes() []byte {
	buf := make([]byte, 0, 4+32+32+8+4)
	var u32 [4]byte
	var u64 [8]byte

	binary.BigEndian.PutUint32(u32[:], h.Version)
	buf = append(buf, u32[:]...)
	buf = append(buf, h.DataHash[:]...)
	buf = append(buf, h.PrevBlockHash[:]...)
	binary.BigEndian.PutUint64(u64[:], uint64(h.Timestamp))
	buf = append(buf, u64[:]...)
	binary.BigEndian.PutUint32(u32[:], h.Height)
	buf = append(buf, u32[:]...)
	return buf
}

func NewBlockFormPreHeader(prevHeader *Header, trs []*Transaction) (*Block, error) {
	dataHash, err := CalculateDataHash(trs)
	if err != nil {
		return nil, err
	}
	header := &Header{
		Version:       1,
		Height:        prevHeader.Height + 1,
		DataHash:      dataHash,
		PrevBlockHash: BlockHasher{}.Hash(prevHeader),
		Timestamp:     time.Now().UnixNano(),
	}
	return NewBlock(header, trs)
}

func (b *Block) AddTransaction(tx *Transaction) {
	b.Transactions = append(b.Transactions, tx)
}

func (b *Block) Sign(privateKey crypto.PrivateKey) error {
	sig, err := privateKey.Sign(b.Header.Bytes())
	if err != nil {
		return err
	}
	b.Validator = privateKey.PublicKey()
	b.Signature = sig
	return nil
}

func (b *Block) Verify() error {
	if b.Signature == nil {
		return fmt.Errorf("block has no signature")
	}
	if !b.Signature.Verify(b.Validator, b.Header.Bytes()) {
		return fmt.Errorf("block has invalid signature")
	}

	// 验证所有的事务
	for _, tr := range b.Transactions {
		if err := tr.Verify(); err != nil {
			return err
		}
	}

	dataHash, err := CalculateDataHash(b.Transactions)
	if err != nil {
		return err
	}
	if dataHash != b.DataHash {
		return fmt.Errorf("block (%s) has an invalid data hash", b.HashBlock(BlockHasher{}))
	}

	return nil
}

func NewBlock(h *Header, trs []*Transaction) (*Block, error) {
	return &Block{
		Header:       h,
		Transactions: trs,
	}, nil
}

func (b *Block) HashBlock(hasher Hasher[*Header]) types.Hash {
	if b.Hash.IsZero() {
		b.Hash = hasher.Hash(b.Header)
	}
	return b.Hash
}

func (b *Block) Decode(dec Decoder[*Block]) error {
	return dec.Decode(b)
}

func (b *Block) Encode(enc Encoder[*Block]) error {
	return enc.Encode(b)
}

func CalculateDataHash(trs []*Transaction) (types.Hash, error) {
	buf := &bytes.Buffer{}
	for _, tr := range trs {
		h := TxHasher{}.Hash(tr)
		buf.Write(h[:])
		if tr.Signature != nil {
			if tr.Signature.R != nil {
				writeLenBytes(buf, tr.Signature.R.Bytes())
			}
			if tr.Signature.S != nil {
				writeLenBytes(buf, tr.Signature.S.Bytes())
			}
		}
	}
	hash := sha256.Sum256(buf.Bytes())
	return hash, nil
}
