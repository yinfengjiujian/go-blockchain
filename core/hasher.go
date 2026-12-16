package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"

	"github.com/yinfengjiujian/blockChain/types"
)

type Hasher[T any] interface {
	Hash(T) types.Hash
}

type BlockHasher struct {
}

func (blockHasher BlockHasher) Hash(b *Header) types.Hash {
	h := sha256.Sum256(b.Bytes())
	return types.Hash(h)
}

type TxHasher struct{}

func (TxHasher) Hash(tx *Transaction) types.Hash {
	buf := &bytes.Buffer{}
	buf.WriteByte(byte(tx.Type))
	_ = binary.Write(buf, binary.BigEndian, tx.Value)
	_ = binary.Write(buf, binary.BigEndian, uint64(tx.Nonce))
	writeLenBytes(buf, tx.Form)
	writeLenBytes(buf, tx.To)
	writeLenBytes(buf, tx.Data)

	switch inner := tx.TxInner.(type) {
	case nil:
		buf.WriteByte(0x00)
	case CollectionTx:
		buf.WriteByte(0x01)
		_ = binary.Write(buf, binary.BigEndian, uint64(inner.Fee))
		writeLenBytes(buf, inner.MetaData)
	case *CollectionTx:
		if inner == nil {
			buf.WriteByte(0x00)
		} else {
			buf.WriteByte(0x01)
			_ = binary.Write(buf, binary.BigEndian, uint64(inner.Fee))
			writeLenBytes(buf, inner.MetaData)
		}
	case MintTx:
		buf.WriteByte(0x02)
		_ = binary.Write(buf, binary.BigEndian, uint64(inner.Fee))
		buf.Write(inner.NFT[:])
		buf.Write(inner.Collection[:])
		writeLenBytes(buf, inner.MetaData)
		writeLenBytes(buf, inner.CollectionOwner)
	case *MintTx:
		if inner == nil {
			buf.WriteByte(0x00)
		} else {
			buf.WriteByte(0x02)
			_ = binary.Write(buf, binary.BigEndian, uint64(inner.Fee))
			buf.Write(inner.NFT[:])
			buf.Write(inner.Collection[:])
			writeLenBytes(buf, inner.MetaData)
			writeLenBytes(buf, inner.CollectionOwner)
		}
	default:
		buf.WriteByte(0xff)
	}

	return types.Hash(sha256.Sum256(buf.Bytes()))
}

func writeLenBytes(buf *bytes.Buffer, b []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(b)))
	if len(b) > 0 {
		buf.Write(b)
	}
}
