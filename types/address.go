// Package types 定义区块链底层通用的基础数据类型（地址、哈希与泛型列表）。
package types

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// Address 表示兼容以太坊格式的 20 字节账户或合约地址。
type Address [20]uint8

// ToSlice 将 20 字节定长地址拷贝并转换为字节切片返回。
func (a Address) ToSlice() []byte {
	b := make([]byte, 20)
	copy(b, a[:])
	return b
}

// IsZero 判断地址是否为全零地址（即空地址 0x000...000）。
func (a Address) IsZero() bool {
	return a == Address{}
}

// String 返回不带 "0x" 前缀的小写十六进制地址字符串（实现 fmt.Stringer 接口）。
func (a Address) String() string {
	return hex.EncodeToString(a[:])
}

// Hex 返回带 "0x" 前缀的标准以太坊风格十六进制地址字符串。
func (a Address) Hex() string {
	return "0x" + hex.EncodeToString(a[:])
}

// ParseAddress 解析十六进制地址字符串（支持可选的 "0x"/"0X" 前缀及首尾空白），
// 校验长度为 40 个十六进制字符后返回对应的 Address；格式非法时返回错误。
func ParseAddress(s string) (Address, error) {
	cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "0x"), "0X")
	if len(cleaned) != 40 {
		return Address{}, fmt.Errorf("invalid address length %d, expected 40 hex chars", len(cleaned))
	}
	b, err := hex.DecodeString(cleaned)
	if err != nil {
		return Address{}, fmt.Errorf("invalid hex address: %w", err)
	}
	return AddressFromBytes(b), nil
}

// AddressFromBytes 将长度恰好为 20 字节的切片转换为 Address；
// 若切片长度不是 20 字节则会直接触发 panic。
func AddressFromBytes(b []byte) Address {
	if len(b) != 20 {
		msg := fmt.Sprintf("given bytes with length %d should be 20", len(b))
		panic(msg)
	}

	var value [20]uint8
	copy(value[:], b)
	return Address(value)
}
