package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"github.com/yinfengjiujian/blockChain/types"
	"golang.org/x/crypto/sha3"
)

// Keccak256 computes the Ethereum-standard Keccak-256 hash of the concatenated inputs.
func Keccak256(data ...[]byte) types.Hash {
	h := sha3.NewLegacyKeccak256()
	for _, d := range data {
		_, _ = h.Write(d)
	}
	var out types.Hash
	copy(out[:], h.Sum(nil))
	return out
}

type PrivateKey struct {
	key *secp256k1.PrivateKey
}

func GeneratePrivateKey() PrivateKey {
	return NewPrivateKeyFromReader(rand.Reader)
}

func NewPrivateKeyFromReader(r io.Reader) PrivateKey {
	buf := make([]byte, 32)
	for {
		if _, err := io.ReadFull(r, buf); err != nil {
			panic(err)
		}
		var scalar secp256k1.ModNScalar
		if overflow := scalar.SetByteSlice(buf); !overflow && !scalar.IsZero() {
			return PrivateKey{key: secp256k1.NewPrivateKey(&scalar)}
		}
	}
}

// NewPrivateKeyFromSeed deterministically derives a secp256k1 keypair from a seed string.
func NewPrivateKeyFromSeed(seed string) PrivateKey {
	sum := Keccak256([]byte(seed))
	var scalar secp256k1.ModNScalar
	scalar.SetByteSlice(sum[:])
	if scalar.IsZero() {
		scalar.SetInt(1)
	}
	return PrivateKey{key: secp256k1.NewPrivateKey(&scalar)}
}

func PrivateKeyFromHex(hexStr string) (PrivateKey, error) {
	cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(hexStr), "0x"), "0X")
	b, err := hex.DecodeString(cleaned)
	if err != nil {
		return PrivateKey{}, err
	}
	if len(b) != 32 {
		return PrivateKey{}, fmt.Errorf("private key must be 32 bytes, got %d", len(b))
	}
	var scalar secp256k1.ModNScalar
	if overflow := scalar.SetByteSlice(b); overflow || scalar.IsZero() {
		return PrivateKey{}, errors.New("invalid secp256k1 scalar")
	}
	return PrivateKey{key: secp256k1.NewPrivateKey(&scalar)}, nil
}

func (k PrivateKey) Hex() string {
	if k.key == nil {
		return ""
	}
	return hex.EncodeToString(k.key.Serialize())
}

// KeyFile represents a persistent node key stored on disk.
type KeyFile struct {
	Address    string `json:"address"`
	PrivateKey string `json:"privateKey"`
}

// LoadOrCreateKeyFile loads an existing secp256k1 keyfile or generates and saves a new one.
func LoadOrCreateKeyFile(path string) (PrivateKey, error) {
	if data, err := os.ReadFile(path); err == nil {
		var kf KeyFile
		if err := json.Unmarshal(data, &kf); err != nil {
			return PrivateKey{}, fmt.Errorf("parse keyfile %s: %w", path, err)
		}
		return PrivateKeyFromHex(kf.PrivateKey)
	} else if !os.IsNotExist(err) {
		return PrivateKey{}, err
	}

	pk := GeneratePrivateKey()
	if err := SaveKeyFile(path, pk); err != nil {
		return PrivateKey{}, err
	}
	return pk, nil
}

func SaveKeyFile(path string, pk PrivateKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	kf := KeyFile{
		Address:    pk.PublicKey().Address().Hex(),
		PrivateKey: pk.Hex(),
	}
	raw, err := json.MarshalIndent(kf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func (k PrivateKey) PublicKey() PublicKey {
	if k.key == nil {
		return nil
	}
	return k.key.PubKey().SerializeCompressed()
}

// Sign hashes arbitrary data with Keccak-256 and signs the 32-byte digest.
func (k PrivateKey) Sign(data []byte) (*Signature, error) {
	digest := Keccak256(data)
	return k.SignDigest(digest[:])
}

// SignDigest signs a pre-computed 32-byte hash digest using compact secp256k1 ECDSA.
func (k PrivateKey) SignDigest(digest []byte) (*Signature, error) {
	if k.key == nil {
		return nil, errors.New("nil private key")
	}
	if len(digest) != 32 {
		return nil, fmt.Errorf("digest must be 32 bytes, got %d", len(digest))
	}

	// SignCompact returns [header | R(32) | S(32)], where header = 27 + recID (+ 4 if compressed).
	compact := ecdsa.SignCompact(k.key, digest, false)
	recID := compact[0] - 27
	r := new(big.Int).SetBytes(compact[1:33])
	s := new(big.Int).SetBytes(compact[33:65])
	return &Signature{
		R: r,
		S: s,
		V: recID,
	}, nil
}

type PublicKey []byte

func (k PublicKey) String() string {
	return hex.EncodeToString(k)
}

// Address computes the Ethereum-compatible 20-byte address: Keccak256(uncompressed[1:])[12:].
func (k PublicKey) Address() types.Address {
	if len(k) == 0 {
		return types.Address{}
	}
	pub, err := secp256k1.ParsePubKey(k)
	if err != nil {
		// Fallback for malformed/empty keys in unit tests
		h := Keccak256(k)
		return types.AddressFromBytes(h[12:])
	}
	uncompressed := pub.SerializeUncompressed() // 65 bytes: 0x04 || X(32) || Y(32)
	h := Keccak256(uncompressed[1:])
	return types.AddressFromBytes(h[12:])
}

type Signature struct {
	S *big.Int
	R *big.Int
	V byte // Recovery ID (0 or 1)
}

func (sig Signature) String() string {
	var rBytes, sBytes []byte
	if sig.R != nil {
		rBytes = sig.R.Bytes()
	}
	if sig.S != nil {
		sBytes = sig.S.Bytes()
	}
	b := append(sBytes, rBytes...)
	return hex.EncodeToString(b)
}

func (sig Signature) Verify(pubKey PublicKey, data []byte) bool {
	digest := Keccak256(data)
	return sig.VerifyDigest(pubKey, digest[:])
}

func (sig Signature) VerifyDigest(pubKey PublicKey, digest []byte) bool {
	if sig.R == nil || sig.S == nil || len(pubKey) == 0 || len(digest) != 32 {
		return false
	}
	pub, err := secp256k1.ParsePubKey(pubKey)
	if err != nil {
		return false
	}
	var rScalar, sScalar secp256k1.ModNScalar
	if rScalar.SetByteSlice(pad32(sig.R.Bytes())) {
		return false
	}
	if sScalar.SetByteSlice(pad32(sig.S.Bytes())) {
		return false
	}
	parsedSig := ecdsa.NewSignature(&rScalar, &sScalar)
	return parsedSig.Verify(digest, pub)
}

// Ecrecover recovers the compressed secp256k1 public key and Ethereum address from a 32-byte digest and (R, S, recID).
func Ecrecover(digest []byte, r, s *big.Int, recID byte) (PublicKey, types.Address, error) {
	if len(digest) != 32 {
		return nil, types.Address{}, fmt.Errorf("digest must be 32 bytes, got %d", len(digest))
	}
	if r == nil || s == nil || r.Sign() <= 0 || s.Sign() <= 0 {
		return nil, types.Address{}, errors.New("invalid signature R/S")
	}
	if recID > 3 {
		return nil, types.Address{}, fmt.Errorf("invalid recovery id %d", recID)
	}

	var sig65 [65]byte
	sig65[0] = 27 + recID
	rBytes := r.Bytes()
	sBytes := s.Bytes()
	if len(rBytes) > 32 || len(sBytes) > 32 {
		return nil, types.Address{}, errors.New("signature R/S exceeds 32 bytes")
	}
	copy(sig65[1+32-len(rBytes):33], rBytes)
	copy(sig65[33+32-len(sBytes):65], sBytes)

	pub, _, err := ecdsa.RecoverCompact(sig65[:], digest)
	if err != nil {
		return nil, types.Address{}, fmt.Errorf("ecrecover failed: %w", err)
	}
	comp := pub.SerializeCompressed()
	return comp, PublicKey(comp).Address(), nil
}

func pad32(b []byte) []byte {
	if len(b) >= 32 {
		return b[len(b)-32:]
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}
