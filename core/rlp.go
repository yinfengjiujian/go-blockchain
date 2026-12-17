package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

// RLPItem represents a decoded RLP node: either a byte string or a list of RLPItems.
type RLPItem struct {
	IsList bool
	Bytes  []byte
	List   []RLPItem
}

func RLPBytes(b []byte) RLPItem {
	return RLPItem{IsList: false, Bytes: b}
}

func RLPList(items ...RLPItem) RLPItem {
	return RLPItem{IsList: true, List: items}
}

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

func RLPBigInt(v *big.Int) RLPItem {
	if v == nil || v.Sign() == 0 {
		return RLPBytes(nil)
	}
	return RLPBytes(v.Bytes())
}

// Encode serializes the RLPItem into canonical RLP bytes.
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

func encodeRLPString(b []byte) []byte {
	if len(b) == 1 && b[0] < 0x80 {
		return []byte{b[0]}
	}
	return append(encodeRLPLength(len(b), 0x80), b...)
}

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

func uint64ToMinBytes(v uint64) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	i := 0
	for i < 8 && buf[i] == 0 {
		i++
	}
	return buf[i:]
}

// DecodeRLP decodes a single canonical RLP item consuming all of input.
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

func decodeRLPAt(input []byte, pos int) (RLPItem, int, error) {
	if pos >= len(input) {
		return RLPItem{}, 0, errors.New("unexpected end of rlp input")
	}
	prefix := input[pos]

	switch {
	case prefix < 0x80:
		return RLPItem{IsList: false, Bytes: []byte{prefix}}, pos + 1, nil

	case prefix <= 0xb7:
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
