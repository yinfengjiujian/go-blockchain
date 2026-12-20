package core

import (
	"encoding/gob"
	"io"
)

// 当前阶段使用 Go 标准库 gob 进行快速编解码，后续可扩展替换为 Protobuf 等跨语言序列化协议。

// Encoder 定义通用对象编码器接口，将类型为 T 的对象序列化输出。
type Encoder[T any] interface {
	Encode(T) error
}

// Decoder 定义通用对象解码器接口，将序列化数据反序列化到类型为 T 的目标对象中。
type Decoder[T any] interface {
	Decode(T) error
}

// GobTxEncoder 基于 encoding/gob 实现交易（*Transaction）的编码器。
type GobTxEncoder struct {
	w io.Writer // 目标输出流
}

// NewGobTxEncoder 创建一个向指定 io.Writer 写入数据的 Gob 交易编码器。
func NewGobTxEncoder(w io.Writer) *GobTxEncoder {
	return &GobTxEncoder{
		w: w,
	}
}

// Encode 将交易对象通过 gob 编码写入底层 io.Writer。
func (e *GobTxEncoder) Encode(tx *Transaction) error {
	return gob.NewEncoder(e.w).Encode(tx)
}

// GobTxDecoder 基于 encoding/gob 实现交易（*Transaction）的解码器。
type GobTxDecoder struct {
	r io.Reader // 输入字节流
}

// NewGobTxDecoder 创建一个从指定 io.Reader 读取数据的 Gob 交易解码器。
func NewGobTxDecoder(r io.Reader) *GobTxDecoder {
	return &GobTxDecoder{
		r: r,
	}
}

// Decode 从底层 io.Reader 读取 gob 数据并反序列化到 tx 对象中。
func (e *GobTxDecoder) Decode(tx *Transaction) error {
	return gob.NewDecoder(e.r).Decode(tx)
}

// GobBlockEncoder 基于 encoding/gob 实现区块（*Block）的编码器。
type GobBlockEncoder struct {
	w io.Writer // 目标输出流
}

// NewGobBlockEncoder 创建一个向指定 io.Writer 写入数据的 Gob 区块编码器。
func NewGobBlockEncoder(w io.Writer) *GobBlockEncoder {
	return &GobBlockEncoder{
		w: w,
	}
}

// Encode 将区块对象通过 gob 编码写入底层 io.Writer。
func (enc *GobBlockEncoder) Encode(b *Block) error {
	return gob.NewEncoder(enc.w).Encode(b)
}

// GobBlockDecoder 基于 encoding/gob 实现区块（*Block）的解码器。
type GobBlockDecoder struct {
	r io.Reader // 输入字节流
}

// NewGobBlockDecoder 创建一个从指定 io.Reader 读取数据的 Gob 区块解码器。
func NewGobBlockDecoder(r io.Reader) *GobBlockDecoder {
	return &GobBlockDecoder{
		r: r,
	}
}

// Decode 从底层 io.Reader 读取 gob 数据并反序列化到区块 b 中。
func (dec *GobBlockDecoder) Decode(b *Block) error {
	return gob.NewDecoder(dec.r).Decode(b)
}
