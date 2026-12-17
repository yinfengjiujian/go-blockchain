package types

import (
	"encoding/hex"
	"fmt"
	"strings"
)

type Address [20]uint8

func (a Address) ToSlice() []byte {
	b := make([]byte, 20)
	copy(b, a[:])
	return b
}

func (a Address) IsZero() bool {
	return a == Address{}
}

func (a Address) String() string {
	return hex.EncodeToString(a[:])
}

func (a Address) Hex() string {
	return "0x" + hex.EncodeToString(a[:])
}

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

func AddressFromBytes(b []byte) Address {
	if len(b) != 20 {
		msg := fmt.Sprintf("given bytes with length %d should be 20", len(b))
		panic(msg)
	}

	var value [20]uint8
	copy(value[:], b)
	return Address(value)
}
