package core

import (
	"bytes"
	"encoding/binary"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type Hasher[T any] interface {
	Hash(T) types.Hash
}

type BlockHasher struct {
}

func (blockHasher BlockHasher) Hash(b *Header) types.Hash {
	return crypto.Keccak256(b.Bytes())
}

type TxHasher struct{}

func (TxHasher) Hash(tx *Transaction) types.Hash {
	if len(tx.RawBytes) > 0 {
		return crypto.Keccak256(tx.RawBytes)
	}

	buf := &bytes.Buffer{}
	buf.WriteByte(byte(tx.Type))
	writeLenBytes(buf, tx.ValueBig().Bytes())
	_ = binary.Write(buf, binary.BigEndian, tx.Nonce)
	if tx.GasPrice != nil {
		writeLenBytes(buf, tx.GasPrice.Bytes())
	} else {
		writeLenBytes(buf, nil)
	}
	_ = binary.Write(buf, binary.BigEndian, tx.GasLimit)
	writeLenBytes(buf, tx.Form)
	if tx.To != nil {
		writeLenBytes(buf, tx.To.ToSlice())
	} else {
		writeLenBytes(buf, nil)
	}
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

	return crypto.Keccak256(buf.Bytes())
}

func writeLenBytes(buf *bytes.Buffer, b []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(b)))
	if len(b) > 0 {
		buf.Write(b)
	}
}
