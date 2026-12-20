// Package core 实现区块链核心数据结构与共识执行引擎，包括区块、交易、RLP 编解码、
// 状态机（原生账户余额、ERC-20/721 代币与自定义 VM）、PoA 验证器以及 bbolt 持久化存储。
package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// Header 表示区块头，包含区块的元数据与密码学承诺。
// Version == 1 时序列化为 80 字节（兼容历史创世与旧区块）；
// Version >= 2 时追加 StateRoot（32 字节）与 ReceiptsRoot（32 字节）共 144 字节。
type Header struct {
	Version       uint32     // 协议版本号（1=历史无状态根版本，2=包含 StateRoot 与 ReceiptsRoot 的升级版本）
	DataHash      types.Hash // 区块内所有交易集合的 SHA-256 摘要（用于校验交易列表未被篡改）
	PrevBlockHash types.Hash // 父区块头的 Keccak-256 哈希，用于将区块串联成链
	Timestamp     int64      // 出块时间戳（纳秒级 Unix 时间戳）
	Height        uint32     // 区块高度（创世区块高度为 0，每递增一块加 1）
	StateRoot     types.Hash // 执行本区块全部交易后的世界状态根哈希（Version >= 2 生效）
	ReceiptsRoot  types.Hash // 本区块交易执行回执与日志集合根哈希（Version >= 2 生效）
}

// Block 表示完整的区块结构，包含区块头、交易列表以及 PoA 验证者的签名证明。
type Block struct {
	*Header                         // 内嵌区块头指针
	Transactions []*Transaction     // 该区块打包的交易列表
	Validator    crypto.PublicKey   // 出块验证者的压缩公钥（PoA 模式下标识出块节点）
	Signature    *crypto.Signature  // 出块验证者对区块头 Bytes() 的 ECDSA 签名
	Hash         types.Hash         // 缓存的当前区块头哈希，避免重复计算
}

// Bytes 将区块头按固定大端序二进制格式序列化为字节切片，供哈希计算与签名使用。
// Version == 1 时保持 80 字节历史格式不变；Version >= 2 时在末尾追加 StateRoot 与 ReceiptsRoot。
func (h *Header) Bytes() []byte {
	capLen := 4 + 32 + 32 + 8 + 4
	if h.Version >= 2 {
		capLen += 64
	}
	buf := make([]byte, 0, capLen)
	var u32 [4]byte
	var u64 [8]byte

	binary.BigEndian.PutUint32(u32[:], h.Version)
	buf = append(buf, u32[:]...)
	buf = append(buf, h.DataHash[:]...)
	buf = append(buf, h.PrevBlockHash[:]...)
	binary.BigEndian.PutUint64(u64[:], uint64(h.Timestamp))
	buf = append(buf, u64[:]...)
	binary.BigEndian.PutUint32(u32[:], h.Height)
	buf = append(buf, u32[:]...)
	if h.Version >= 2 {
		buf = append(buf, h.StateRoot[:]...)
		buf = append(buf, h.ReceiptsRoot[:]...)
	}
	return buf
}

// NewBlockFromPrevHeader 根据上一区块的区块头与待打包交易列表构造一个新区块（未签名状态）。
// 会自动递增高度、计算交易数据哈希 DataHash 并链接父区块哈希。
// 注：生成 Version=1 区块头以兼容历史测试；正式出块请使用 BlockChain.BuildNextBlock（Version=2，含 StateRoot 与 ReceiptsRoot）。
func NewBlockFromPrevHeader(prevHeader *Header, trs []*Transaction) (*Block, error) {
	dataHash, err := CalculateDataHash(trs)
	if err != nil {
		return nil, err
	}
	header := &Header{
		Version:       1,
		Height:        prevHeader.Height + 1,
		DataHash:      dataHash,
		PrevBlockHash: BlockHasher{}.Hash(prevHeader),
		Timestamp:     time.Now().UnixNano(),
	}
	return NewBlock(header, trs)
}

// NewBlockFormPreHeader 保留历史函数名拼写以兼容现有调用方，内部直接委托给 NewBlockFromPrevHeader。
//
// Deprecated: 请改用拼写正确的 NewBlockFromPrevHeader。
func NewBlockFormPreHeader(prevHeader *Header, trs []*Transaction) (*Block, error) {
	return NewBlockFromPrevHeader(prevHeader, trs)
}

// AddTransaction 向区块的交易列表中追加一笔交易。
func (b *Block) AddTransaction(tx *Transaction) {
	b.Transactions = append(b.Transactions, tx)
}

// Sign 使用验证者私钥对区块头序列化字节进行签名，并把对应公钥写入 Block.Validator。
func (b *Block) Sign(privateKey crypto.PrivateKey) error {
	sig, err := privateKey.Sign(b.Header.Bytes())
	if err != nil {
		return err
	}
	b.Validator = privateKey.PublicKey()
	b.Signature = sig
	return nil
}

// Verify 校验区块自身完整性：
// 1. 检查区块是否存在签名以及验证者签名是否匹配区块头；
// 2. 逐笔验证区块内所有交易的签名有效性；
// 3. 重新计算交易列表摘要并与区块头的 DataHash 比对。
func (b *Block) Verify() error {
	if b.Signature == nil {
		return fmt.Errorf("block has no signature")
	}
	if !b.Signature.Verify(b.Validator, b.Header.Bytes()) {
		return fmt.Errorf("block has invalid signature")
	}

	// 验证所有的事务
	for _, tr := range b.Transactions {
		if err := tr.Verify(); err != nil {
			return err
		}
	}

	dataHash, err := CalculateDataHash(b.Transactions)
	if err != nil {
		return err
	}
	if dataHash != b.DataHash {
		return fmt.Errorf("block (%s) has an invalid data hash", b.HashBlock(BlockHasher{}))
	}

	return nil
}

// NewBlock 根据给定的区块头和交易切片实例化一个 Block 对象。
func NewBlock(h *Header, trs []*Transaction) (*Block, error) {
	return &Block{
		Header:       h,
		Transactions: trs,
	}, nil
}

// HashBlock 使用指定的区块头哈希器计算（并缓存）当前区块的哈希值。
func (b *Block) HashBlock(hasher Hasher[*Header]) types.Hash {
	if b.Hash.IsZero() {
		b.Hash = hasher.Hash(b.Header)
	}
	return b.Hash
}

// Decode 通过传入的 Decoder 解码器将字节流反序列化到当前区块结构体中。
func (b *Block) Decode(dec Decoder[*Block]) error {
	return dec.Decode(b)
}

// Encode 通过传入的 Encoder 编码器将当前区块序列化输出。
func (b *Block) Encode(enc Encoder[*Block]) error {
	return enc.Encode(b)
}

// CalculateDataHash 遍历交易列表，将每笔交易的哈希及签名 (R, S) 拼接后做 SHA-256 摘要，
// 作为区块头中的 DataHash，防止交易内容或签名被事后替换。
func CalculateDataHash(trs []*Transaction) (types.Hash, error) {
	buf := &bytes.Buffer{}
	for _, tr := range trs {
		h := TxHasher{}.Hash(tr)
		buf.Write(h[:])
		if tr.Signature != nil {
			if tr.Signature.R != nil {
				writeLenBytes(buf, tr.Signature.R.Bytes())
			}
			if tr.Signature.S != nil {
				writeLenBytes(buf, tr.Signature.S.Bytes())
			}
		}
	}
	hash := sha256.Sum256(buf.Bytes())
	return hash, nil
}
