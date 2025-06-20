package core

import (
	"crypto/elliptic"
	"encoding/gob"
	"io"
)

type Encoder[t any] interface {
	Encode(t) error
}

type Decoder[t any] interface {
	Decode(t) error
}

// 事务编码、解码实现
type GobTxEncoder struct {
	w io.Writer
}

func NewGobTxEncoder(w io.Writer) *GobTxEncoder {
	gob.Register(elliptic.P256()) // 注册必须在 main 或测试开始前执行
	return &GobTxEncoder{
		w: w,
	}
}

func (e *GobTxEncoder) Encode(tx *Transaction) error {
	return gob.NewEncoder(e.w).Encode(tx)
}

type GobTxDecoder struct {
	r io.Reader
}

func NewGobTxDecoder(r io.Reader) *GobTxDecoder {
	gob.Register(elliptic.P256()) // 注册必须在 main 或测试开始前执行
	return &GobTxDecoder{
		r: r,
	}
}

func (d *GobTxDecoder) Decode(tx *Transaction) error {
	return gob.NewDecoder(d.r).Decode(tx)
}
