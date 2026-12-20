package types

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// Hash 表示 32 字节（256 位）定长哈希值，用于区块哈希、交易哈希及状态摘要。
type Hash [32]uint8

// IsZero 判断该哈希是否全为 0（通常用于检查哈希是否尚未计算或为空）。
func (h Hash) IsZero() bool {
	for i := 0; i < 32; i++ {
		if h[i] != 0 {
			return false
		}
	}
	return true
}

// ToSlice 将 32 字节定长哈希拷贝并转换为字节切片返回。
func (h Hash) ToSlice() []byte {
	b := make([]byte, 32)
	copy(b, h[:])
	return b
}

// String 返回不带 "0x" 前缀的 64 位小写十六进制哈希字符串（实现 fmt.Stringer 接口）。
func (h Hash) String() string {
	return hex.EncodeToString(h[:])
}

// Hex 返回带 "0x" 前缀的十六进制哈希字符串，常用于 JSON-RPC 和前端展示。
func (h Hash) Hex() string {
	return "0x" + hex.EncodeToString(h[:])
}

// ParseHash 解析十六进制哈希字符串（支持可选的 "0x"/"0X" 前缀），
// 要求解码前恰好为 64 个十六进制字符（32 字节），否则返回错误。
func ParseHash(s string) (Hash, error) {
	cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "0x"), "0X")
	if len(cleaned) != 64 {
		return Hash{}, fmt.Errorf("invalid hash length %d, expected 64 hex chars", len(cleaned))
	}
	b, err := hex.DecodeString(cleaned)
	if err != nil {
		return Hash{}, fmt.Errorf("invalid hex hash: %w", err)
	}
	return HashFromBytes(b)
}

// HashFromBytes 安全地将 32 字节切片转换为 Hash，若长度不为 32 则返回错误而不会 panic。
func HashFromBytes(b []byte) (Hash, error) {
	if len(b) != 32 {
		return Hash{}, fmt.Errorf("given bytes with length %d should be 32", len(b))
	}

	var value [32]uint8
	copy(value[:], b)
	return Hash(value), nil
}

// HashFormBytes 将 32 字节切片转换为 Hash；若长度不是 32 字节则直接触发 panic。
// 注：保留原有命名拼写（Form）以兼容现有调用方。
func HashFormBytes(b []byte) Hash {
	h, err := HashFromBytes(b)
	if err != nil {
		panic(err.Error())
	}
	return h
}

// RandomBytes 生成指定长度的密码学安全随机字节切片。
func RandomBytes(size int) []byte {
	token := make([]byte, size)
	rand.Read(token)
	return token
}

// RandomHash 生成一个随机的 32 字节 Hash。
func RandomHash() Hash {
	return HashFormBytes(RandomBytes(32))
}
