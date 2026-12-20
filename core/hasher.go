package core

import (
	"bytes"
	"encoding/binary"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// Hasher 定义通用哈希计算接口，为指定类型的对象生成 32 字节 Hash。
type Hasher[T any] interface {
	Hash(T) types.Hash
}

// BlockHasher 实现区块头（*Header）的 Keccak-256 哈希计算器。
type BlockHasher struct {
}

// Hash 对区块头序列化的二进制字节计算 Keccak-256 哈希作为区块哈希。
func (blockHasher BlockHasher) Hash(b *Header) types.Hash {
	return crypto.Keccak256(b.Bytes())
}

// TxHasher 实现交易（*Transaction）的 Keccak-256 哈希计算器。
type TxHasher struct{}

// Hash 计算交易的唯一 Keccak-256 哈希：
// - 若交易携带标准以太坊 RawBytes，则直接对 RawBytes 做 Keccak-256（与以太坊交易哈希完全一致）；
// - 否则按确定性二进制格式依次编码交易核心字段及内部 NFT 负载后计算 Keccak-256。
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

// writeLenBytes 将 4 字节大端序长度前缀与原始字节切片依次写入缓冲区，避免变长字段拼接产生歧义。
func writeLenBytes(buf *bytes.Buffer, b []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(b)))
	if len(b) > 0 {
		buf.Write(b)
	}
}
