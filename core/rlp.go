package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

// RLPItem 表示解码后的以太坊 RLP（Recursive Length Prefix）节点：
// 要么是一个字节字符串（IsList=false），要么是嵌套的 RLPItem 列表（IsList=true）。
type RLPItem struct {
	IsList bool      // 标识当前节点是否为列表类型
	Bytes  []byte    // 当 IsList=false 时存放原始字节数据
	List   []RLPItem // 当 IsList=true 时存放子项列表
}

// RLPBytes 构造一个字节串类型的 RLPItem 节点。
func RLPBytes(b []byte) RLPItem {
	return RLPItem{IsList: false, Bytes: b}
}

// RLPList 构造一个列表类型的 RLPItem 节点。
func RLPList(items ...RLPItem) RLPItem {
	return RLPItem{IsList: true, List: items}
}

// RLPUint64 将无符号 64 位整数编码为去掉前导零的大端序 RLP 字节节点（0 编码为空字节切片）。
func RLPUint64(v uint64) RLPItem {
	if v == 0 {
		return RLPBytes(nil)
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	i := 0
	for i < 8 && buf[i] == 0 {
		i++
	}
	return RLPBytes(buf[i:])
}

// RLPBigInt 将大整数编码为大端序 RLP 字节节点（nil 或 0 编码为空字节切片）。
func RLPBigInt(v *big.Int) RLPItem {
	if v == nil || v.Sign() == 0 {
		return RLPBytes(nil)
	}
	return RLPBytes(v.Bytes())
}

// Encode 将当前 RLPItem 递归序列化为符合以太坊规范的标准 RLP 字节数组。
func (item RLPItem) Encode() []byte {
	if !item.IsList {
		return encodeRLPString(item.Bytes)
	}
	var payload []byte
	for _, child := range item.List {
		payload = append(payload, child.Encode()...)
	}
	return append(encodeRLPLength(len(payload), 0xc0), payload...)
}

// encodeRLPString 按 RLP 规则编码字节切片：单字节且小于 0x80 时直接输出其本身，否则附加长度前缀。
func encodeRLPString(b []byte) []byte {
	if len(b) == 1 && b[0] < 0x80 {
		return []byte{b[0]}
	}
	return append(encodeRLPLength(len(b), 0x80), b...)
}

// encodeRLPLength 根据负载长度及基准偏移（字节串 0x80、列表 0xc0）生成短/长 RLP 长度前缀。
func encodeRLPLength(length int, offset byte) []byte {
	if length < 56 {
		return []byte{offset + byte(length)}
	}
	lenBytes := uint64ToMinBytes(uint64(length))
	out := make([]byte, 1+len(lenBytes))
	out[0] = offset + 55 + byte(len(lenBytes))
	copy(out[1:], lenBytes)
	return out
}

// uint64ToMinBytes 将正整数转换为无前导零的最短大端序字节序列。
func uint64ToMinBytes(v uint64) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	i := 0
	for i < 8 && buf[i] == 0 {
		i++
	}
	return buf[i:]
}

// DecodeRLP 从完整输入字节中解码单个规范 RLP 节点；若存在尾部冗余字节或非规范编码则返回错误。
func DecodeRLP(input []byte) (RLPItem, error) {
	if len(input) == 0 {
		return RLPItem{}, errors.New("empty rlp input")
	}
	item, consumed, err := decodeRLPAt(input, 0)
	if err != nil {
		return RLPItem{}, err
	}
	if consumed != len(input) {
		return RLPItem{}, fmt.Errorf("trailing bytes after rlp item: consumed %d of %d", consumed, len(input))
	}
	return item, nil
}

// decodeRLPAt 从 input 的 pos 偏移处解析单个 RLP 节点，返回节点、消耗后的下一个索引及可能的错误。
func decodeRLPAt(input []byte, pos int) (RLPItem, int, error) {
	if pos >= len(input) {
		return RLPItem{}, 0, errors.New("unexpected end of rlp input")
	}
	prefix := input[pos]

	switch {
	case prefix < 0x80:
		// 单字节值 [0x00, 0x7f]：自身即载荷
		return RLPItem{IsList: false, Bytes: []byte{prefix}}, pos + 1, nil

	case prefix <= 0xb7:
		// 短字符串 [0x80, 0xb7]：长度 0..55
		strLen := int(prefix - 0x80)
		start := pos + 1
		end := start + strLen
		if end > len(input) {
			return RLPItem{}, 0, errors.New("rlp string exceeds input length")
		}
		if strLen == 1 && input[start] < 0x80 {
			return RLPItem{}, 0, errors.New("non-canonical single-byte rlp string")
		}
		out := make([]byte, strLen)
		copy(out, input[start:end])
		return RLPItem{IsList: false, Bytes: out}, end, nil

	case prefix <= 0xbf:
		// 长字符串 [0xb8, 0xbf]：长度字节数 1..8，负载长度 >= 56
		lenOfLen := int(prefix - 0xb7)
		if pos+1+lenOfLen > len(input) {
			return RLPItem{}, 0, errors.New("rlp long string length exceeds input")
		}
		strLen, err := readCanonicalLength(input[pos+1 : pos+1+lenOfLen])
		if err != nil {
			return RLPItem{}, 0, err
		}
		if strLen < 56 {
			return RLPItem{}, 0, errors.New("non-canonical rlp long string")
		}
		start := pos + 1 + lenOfLen
		end := start + strLen
		if end > len(input) || end < start {
			return RLPItem{}, 0, errors.New("rlp long string payload exceeds input")
		}
		out := make([]byte, strLen)
		copy(out, input[start:end])
		return RLPItem{IsList: false, Bytes: out}, end, nil

	case prefix <= 0xf7:
		// 短列表 [0xc0, 0xf7]：载荷总长度 0..55
		listLen := int(prefix - 0xc0)
		start := pos + 1
		end := start + listLen
		if end > len(input) {
			return RLPItem{}, 0, errors.New("rlp short list exceeds input length")
		}
		items, err := decodeRLPListItems(input[start:end])
		if err != nil {
			return RLPItem{}, 0, err
		}
		return RLPItem{IsList: true, List: items}, end, nil

	default:
		// 长列表 [0xf8, 0xff]：长度字节数 1..8，载荷总长度 >= 56
		lenOfLen := int(prefix - 0xf7)
		if pos+1+lenOfLen > len(input) {
			return RLPItem{}, 0, errors.New("rlp long list length exceeds input")
		}
		listLen, err := readCanonicalLength(input[pos+1 : pos+1+lenOfLen])
		if err != nil {
			return RLPItem{}, 0, err
		}
		if listLen < 56 {
			return RLPItem{}, 0, errors.New("non-canonical rlp long list")
		}
		start := pos + 1 + lenOfLen
		end := start + listLen
		if end > len(input) || end < start {
			return RLPItem{}, 0, errors.New("rlp long list payload exceeds input")
		}
		items, err := decodeRLPListItems(input[start:end])
		if err != nil {
			return RLPItem{}, 0, err
		}
		return RLPItem{IsList: true, List: items}, end, nil
	}
}

// decodeRLPListItems 顺序解码 RLP 列表载荷字节块中的所有子 RLPItem。
func decodeRLPListItems(payload []byte) ([]RLPItem, error) {
	items := make([]RLPItem, 0)
	pos := 0
	for pos < len(payload) {
		item, nextPos, err := decodeRLPAt(payload, pos)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		pos = nextPos
	}
	return items, nil
}

// readCanonicalLength 读取变长长度字段并校验其无前导零且不超过 4 字节。
func readCanonicalLength(b []byte) (int, error) {
	if len(b) == 0 || b[0] == 0 {
		return 0, errors.New("non-canonical rlp length with leading zero")
	}
	if len(b) > 4 {
		return 0, errors.New("rlp length too large")
	}
	var n uint64
	for _, bt := range b {
		n = (n << 8) | uint64(bt)
	}
	return int(n), nil
}

// AsUint64 将当前字节类型 RLPItem 解码为 uint64（校验非列表、不超过 8 字节且无前导零）。
func (item RLPItem) AsUint64() (uint64, error) {
	if item.IsList {
		return 0, errors.New("expected rlp bytes for uint64, got list")
	}
	if len(item.Bytes) > 8 {
		return 0, fmt.Errorf("uint64 overflow: %d bytes", len(item.Bytes))
	}
	if len(item.Bytes) > 0 && item.Bytes[0] == 0 {
		return 0, errors.New("non-canonical integer encoding")
	}
	var v uint64
	for _, b := range item.Bytes {
		v = (v << 8) | uint64(b)
	}
	return v, nil
}

// AsBigInt 将当前字节类型 RLPItem 解码为无符号 *big.Int（空字节串解码为 0，不允许前导零）。
func (item RLPItem) AsBigInt() (*big.Int, error) {
	if item.IsList {
		return nil, errors.New("expected rlp bytes for big.Int, got list")
	}
	if len(item.Bytes) > 0 && item.Bytes[0] == 0 {
		return nil, errors.New("non-canonical big.Int encoding")
	}
	if len(item.Bytes) == 0 {
		return big.NewInt(0), nil
	}
	return new(big.Int).SetBytes(item.Bytes), nil
}

// AsAddressPtr 将当前字节类型 RLPItem 解码为可选的 20 字节地址指针（空字节串表示合约创建交易，返回 nil）。
func (item RLPItem) AsAddressPtr() (*[20]byte, error) {
	if item.IsList {
		return nil, errors.New("expected rlp bytes for address, got list")
	}
	if len(item.Bytes) == 0 {
		return nil, nil
	}
	if len(item.Bytes) != 20 {
		return nil, fmt.Errorf("invalid address length %d", len(item.Bytes))
	}
	var addr [20]byte
	copy(addr[:], item.Bytes)
	return &addr, nil
}
