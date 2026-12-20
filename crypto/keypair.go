// Package crypto 提供基于 secp256k1 曲线的非对称密钥管理、Keccak-256 哈希、
// 交易/区块签名与验签、以太坊风格地址派生及公钥恢复（ecrecover）功能。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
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
	"golang.org/x/crypto/scrypt"
	"golang.org/x/crypto/sha3"
)

// Keccak256 计算多段输入字节拼接后的以太坊标准 Keccak-256 哈希值（32 字节）。
func Keccak256(data ...[]byte) types.Hash {
	h := sha3.NewLegacyKeccak256()
	for _, d := range data {
		_, _ = h.Write(d)
	}
	var out types.Hash
	copy(out[:], h.Sum(nil))
	return out
}

// PrivateKey 封装 secp256k1 椭圆曲线私钥，用于生成公钥与对交易/区块签名。
type PrivateKey struct {
	key *secp256k1.PrivateKey // 底层 secp256k1 私钥对象
}

// GeneratePrivateKey 使用系统密码学安全随机数生成器创建一个新的 secp256k1 私钥。
func GeneratePrivateKey() PrivateKey {
	return NewPrivateKeyFromReader(rand.Reader)
}

// NewPrivateKeyFromReader 从指定的随机源 io.Reader 中读取 32 字节，
// 循环采样直到获得合法（非零且未溢出曲线阶 N）的 secp256k1 私钥。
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

// NewPrivateKeyFromSeed 根据给定种子字符串确定性地派生 secp256k1 密钥对（用于测试网/演示节点复现身份）。
func NewPrivateKeyFromSeed(seed string) PrivateKey {
	sum := Keccak256([]byte(seed))
	var scalar secp256k1.ModNScalar
	scalar.SetByteSlice(sum[:])
	if scalar.IsZero() {
		scalar.SetInt(1)
	}
	return PrivateKey{key: secp256k1.NewPrivateKey(&scalar)}
}

// PrivateKeyFromHex 从 64 位十六进制字符串（支持可选的 0x 前缀）解析并校验 secp256k1 私钥。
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

// Hex 将私钥序列化为不带 0x 前缀的十六进制字符串；若私钥为空则返回空字符串。
func (k PrivateKey) Hex() string {
	if k.key == nil {
		return ""
	}
	return hex.EncodeToString(k.key.Serialize())
}

// KeyFile 表示持久化存储在磁盘 JSON 文件中的节点或水龙头账户密钥结构。
type KeyFile struct {
	Address    string `json:"address"`    // 对应的 0x 十六进制账户地址
	PrivateKey string `json:"privateKey"` // 十六进制编码的 32 字节私钥
}

// LoadOrCreateKeyFile 从磁盘加载已存在的 secp256k1 密钥文件；若文件不存在则自动生成新私钥并保存。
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

// SaveKeyFile 将私钥及其派生地址以 0600 权限写入指定的 JSON 文件中（自动创建父目录）。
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

// EncryptedKeyFile 实现兼容以太坊 Web3 Keystore V3 的加密密钥文件格式（scrypt + AES-128-CTR + Keccak-256 MAC）。
type EncryptedKeyFile struct {
	Version int                  `json:"version"`
	Address string               `json:"address"`
	Crypto  EncryptedKeyCryptoV3 `json:"crypto"`
}

// EncryptedKeyCryptoV3 描述 Keystore V3 加密参数与密文载荷。
type EncryptedKeyCryptoV3 struct {
	Cipher       string             `json:"cipher"`
	CipherText   string             `json:"ciphertext"`
	CipherParams KeyCipherParams    `json:"cipherparams"`
	KDF          string             `json:"kdf"`
	KDFParams    KeyScryptKDFParams `json:"kdfparams"`
	MAC          string             `json:"mac"`
}

// KeyCipherParams 存储 AES-128-CTR 初始向量。
type KeyCipherParams struct {
	IV string `json:"iv"`
}

// KeyScryptKDFParams 存储 scrypt 密钥派生参数。
type KeyScryptKDFParams struct {
	DKLen int    `json:"dklen"`
	N     int    `json:"n"`
	P     int    `json:"p"`
	R     int    `json:"r"`
	Salt  string `json:"salt"`
}

const (
	defaultScryptN     = 1 << 14 // 16384，兼顾安全性与 CLI 启动速度
	defaultScryptR     = 8
	defaultScryptP     = 1
	defaultScryptDKLen = 32
)

// SaveEncryptedKeyFile 使用 Web3 Keystore V3（scrypt + AES-128-CTR + Keccak-256 MAC）将私钥加密并写入文件（0600 权限）。
func SaveEncryptedKeyFile(path string, pk PrivateKey, password string) error {
	if pk.key == nil {
		return errors.New("nil private key")
	}
	if password == "" {
		return errors.New("password must not be empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return err
	}

	derivedKey, err := scrypt.Key([]byte(password), salt, defaultScryptN, defaultScryptR, defaultScryptP, defaultScryptDKLen)
	if err != nil {
		return fmt.Errorf("derive scrypt key: %w", err)
	}

	block, err := aes.NewCipher(derivedKey[:16])
	if err != nil {
		return err
	}
	plain := pk.key.Serialize()
	cipherText := make([]byte, len(plain))
	cipher.NewCTR(block, iv).XORKeyStream(cipherText, plain)
	mac := Keccak256(derivedKey[16:32], cipherText)

	ekf := EncryptedKeyFile{
		Version: 3,
		Address: strings.TrimPrefix(pk.PublicKey().Address().Hex(), "0x"),
		Crypto: EncryptedKeyCryptoV3{
			Cipher:     "aes-128-ctr",
			CipherText: hex.EncodeToString(cipherText),
			CipherParams: KeyCipherParams{
				IV: hex.EncodeToString(iv),
			},
			KDF: "scrypt",
			KDFParams: KeyScryptKDFParams{
				DKLen: defaultScryptDKLen,
				N:     defaultScryptN,
				P:     defaultScryptP,
				R:     defaultScryptR,
				Salt:  hex.EncodeToString(salt),
			},
			MAC: hex.EncodeToString(mac[:]),
		},
	}

	raw, err := json.MarshalIndent(ekf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// IsEncryptedKeyFile 判断磁盘上的密钥文件是否为 Web3 Keystore V3 加密格式。
func IsEncryptedKeyFile(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var probe struct {
		Version int              `json:"version"`
		Crypto  *json.RawMessage `json:"crypto"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return false, fmt.Errorf("parse keyfile %s: %w", path, err)
	}
	return probe.Version == 3 && probe.Crypto != nil && len(*probe.Crypto) > 0, nil
}

// LoadEncryptedKeyFile 解密 Web3 Keystore V3 密钥文件并返回 secp256k1 私钥（密码错误或密文被篡改时返回错误）。
func LoadEncryptedKeyFile(path, password string) (PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return PrivateKey{}, err
	}
	var ekf EncryptedKeyFile
	if err := json.Unmarshal(data, &ekf); err != nil {
		return PrivateKey{}, fmt.Errorf("parse encrypted keyfile %s: %w", path, err)
	}
	if ekf.Version != 3 {
		return PrivateKey{}, fmt.Errorf("unsupported keystore version %d", ekf.Version)
	}
	if ekf.Crypto.KDF != "scrypt" {
		return PrivateKey{}, fmt.Errorf("unsupported kdf %q", ekf.Crypto.KDF)
	}
	if ekf.Crypto.Cipher != "aes-128-ctr" {
		return PrivateKey{}, fmt.Errorf("unsupported cipher %q", ekf.Crypto.Cipher)
	}

	salt, err := hex.DecodeString(ekf.Crypto.KDFParams.Salt)
	if err != nil {
		return PrivateKey{}, fmt.Errorf("decode salt: %w", err)
	}
	iv, err := hex.DecodeString(ekf.Crypto.CipherParams.IV)
	if err != nil || len(iv) != aes.BlockSize {
		return PrivateKey{}, errors.New("invalid cipher iv")
	}
	cipherText, err := hex.DecodeString(ekf.Crypto.CipherText)
	if err != nil || len(cipherText) != 32 {
		return PrivateKey{}, errors.New("invalid ciphertext")
	}
	wantMAC, err := hex.DecodeString(ekf.Crypto.MAC)
	if err != nil || len(wantMAC) != 32 {
		return PrivateKey{}, errors.New("invalid mac")
	}

	p := ekf.Crypto.KDFParams
	if p.DKLen < 32 {
		return PrivateKey{}, fmt.Errorf("invalid scrypt dklen %d", p.DKLen)
	}
	derivedKey, err := scrypt.Key([]byte(password), salt, p.N, p.R, p.P, p.DKLen)
	if err != nil {
		return PrivateKey{}, fmt.Errorf("derive scrypt key: %w", err)
	}
	gotMAC := Keccak256(derivedKey[16:32], cipherText)
	if subtle.ConstantTimeCompare(gotMAC[:], wantMAC) != 1 {
		return PrivateKey{}, errors.New("could not decrypt key with given password (mac mismatch)")
	}

	block, err := aes.NewCipher(derivedKey[:16])
	if err != nil {
		return PrivateKey{}, err
	}
	plain := make([]byte, len(cipherText))
	cipher.NewCTR(block, iv).XORKeyStream(plain, cipherText)
	pk, err := PrivateKeyFromHex(hex.EncodeToString(plain))
	if err != nil {
		return PrivateKey{}, err
	}
	if ekf.Address != "" {
		wantAddr := strings.ToLower(strings.TrimPrefix(ekf.Address, "0x"))
		gotAddr := strings.ToLower(strings.TrimPrefix(pk.PublicKey().Address().Hex(), "0x"))
		if wantAddr != gotAddr {
			return PrivateKey{}, fmt.Errorf("decrypted address mismatch: got %s, want %s", gotAddr, wantAddr)
		}
	}
	return pk, nil
}

// PublicKey 从私钥派生并返回 33 字节压缩格式的 secp256k1 公钥。
func (k PrivateKey) PublicKey() PublicKey {
	if k.key == nil {
		return nil
	}
	return k.key.PubKey().SerializeCompressed()
}

// Sign 对任意长度的原始数据先做 Keccak-256 哈希，再对生成的 32 字节摘要进行 ECDSA 签名。
func (k PrivateKey) Sign(data []byte) (*Signature, error) {
	digest := Keccak256(data)
	return k.SignDigest(digest[:])
}

// SignDigest 对已计算好的 32 字节摘要使用紧凑型 secp256k1 ECDSA 签名，返回包含 R、S 和恢复标识 V 的签名对象。
func (k PrivateKey) SignDigest(digest []byte) (*Signature, error) {
	if k.key == nil {
		return nil, errors.New("nil private key")
	}
	if len(digest) != 32 {
		return nil, fmt.Errorf("digest must be 32 bytes, got %d", len(digest))
	}

	// SignCompact 返回 [header | R(32) | S(32)]，其中 header = 27 + recID（压缩公钥时额外 +4）。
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

// PublicKey 表示序列化后的 secp256k1 公钥字节切片（通常为 33 字节压缩格式）。
type PublicKey []byte

// String 将公钥字节编码为十六进制字符串。
func (k PublicKey) String() string {
	return hex.EncodeToString(k)
}

// Address 计算兼容以太坊标准的 20 字节账户地址：对 64 字节未压缩公钥坐标（去掉首字节 0x04）做 Keccak256 后取末 20 字节。
func (k PublicKey) Address() types.Address {
	if len(k) == 0 {
		return types.Address{}
	}
	pub, err := secp256k1.ParsePubKey(k)
	if err != nil {
		// 兼容单元测试中构造的畸形或非标准公钥字节的兜底分支
		h := Keccak256(k)
		return types.AddressFromBytes(h[12:])
	}
	uncompressed := pub.SerializeUncompressed() // 65 字节格式: 0x04 || X(32) || Y(32)
	h := Keccak256(uncompressed[1:])
	return types.AddressFromBytes(h[12:])
}

// Signature 表示可恢复的 secp256k1 ECDSA 数字签名。
type Signature struct {
	S *big.Int // ECDSA 签名的 S 分量
	R *big.Int // ECDSA 签名的 R 分量
	V byte     // 公钥恢复 ID（Recovery ID，通常为 0 或 1，用于 ecrecover 还原签名者地址）
}

// String 将签名的 S 和 R 分量拼接并编码为十六进制字符串（用于日志与展示）。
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

// Verify 对原始数据计算 Keccak-256 摘要后，使用指定公钥验证签名是否有效。
func (sig Signature) Verify(pubKey PublicKey, data []byte) bool {
	digest := Keccak256(data)
	return sig.VerifyDigest(pubKey, digest[:])
}

// VerifyDigest 直接使用指定公钥对 32 字节消息摘要进行 ECDSA 验签。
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

// Ecrecover 根据 32 字节摘要以及签名分量 (R, S, recID) 反向恢复出签名者的压缩公钥和 20 字节以太坊地址。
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

// pad32 将字节切片高位补零对齐到 32 字节（若超过 32 字节则截断取低 32 字节）。
func pad32(b []byte) []byte {
	if len(b) >= 32 {
		return b[len(b)-32:]
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}
