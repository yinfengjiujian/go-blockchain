package types

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

type Hash [32]uint8

func (h Hash) IsZero() bool {
	for i := 0; i < 32; i++ {
		if h[i] != 0 {
			return false
		}
	}
	return true
}

func (h Hash) ToSlice() []byte {
	b := make([]byte, 32)
	for i := 0; i < 32; i++ {
		b[i] = h[i]
	}
	return b
}

func (h Hash) String() string {
	return hex.EncodeToString(h.ToSlice())
}

// HashFromBytes converts a 32-byte slice into a Hash without panicking.
func HashFromBytes(b []byte) (Hash, error) {
	if len(b) != 32 {
		return Hash{}, fmt.Errorf("given bytes with length %d should be 32", len(b))
	}

	var value [32]uint8
	copy(value[:], b)
	return Hash(value), nil
}

func HashFormBytes(b []byte) Hash {
	h, err := HashFromBytes(b)
	if err != nil {
		panic(err.Error())
	}
	return h
}

func RandomBytes(size int) []byte {
	token := make([]byte, size)
	rand.Read(token)
	return token
}

func RandomHash() Hash {
	return HashFormBytes(RandomBytes(32))
}
