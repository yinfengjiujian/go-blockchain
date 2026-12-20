package core

import (
	"encoding/gob"
	"fmt"
	"math/big"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// TxType 表示内部原生 NFT 交易的子类型枚举。
type TxType byte

const (
	// TxTypeCollection 表示创建 NFT 合集的内部交易类型。
	TxTypeCollection TxType = iota
	// TxTypeMint 表示在指定合集下铸造 NFT 的内部交易类型。
	TxTypeMint
)

// CollectionTx 表示创建原生 NFT 合集的交易负载。
type CollectionTx struct {
	Fee      int64  // 创建合集所需支付的手续费
	MetaData []byte // 合集元数据字节（例如 JSON 格式的名称、描述等）
}

// MintTx 表示铸造原生 NFT 资产的交易负载。
type MintTx struct {
	Fee             int64            // 铸造手续费
	NFT             types.Hash       // 待铸造 NFT 的唯一标识哈希
	Collection      types.Hash       // 所属 NFT 合集的哈希
	MetaData        []byte           // 该 NFT 的元数据
	CollectionOwner crypto.PublicKey // 合集创建者公钥（用于校验铸造授权）
	Signature       crypto.Signature // 合集创建者对铸造授权的签名
}

// Transaction 表示链上一笔通用交易，同时兼容以太坊标准交易（Legacy / EIP-2930 / EIP-1559）
// 以及本链自定义的合约字节码、原生 NFT 交易负载。
type Transaction struct {
	ChainID    *big.Int      // 链 ID（用于 EIP-155 防重放保护，默认测试网为 13370）
	TxTypeByte byte          // 以太坊交易类型字节（0x00=Legacy, 0x01=EIP-2930, 0x02=EIP-1559）
	Nonce      uint64        // 发送方账户交易序号，防止重放攻击并保证执行顺序
	GasPrice   *big.Int      // Gas 单价（对于 EIP-1559 交易表示 maxFeePerGas，单位 Wei）
	GasTipCap  *big.Int      // 优先费上限 maxPriorityFeePerGas（EIP-1559 使用，单位 Wei）
	GasLimit   uint64        // 本笔交易允许消耗的最大 Gas 上限
	To         *types.Address // 接收方地址；为 nil 时表示合约创建（CREATE）交易
	Value      *big.Int      // 转账的原生代币金额（单位 Wei，1 DUAN = 10^18 Wei）
	Data       []byte        // 交易附加数据：普通转账备注、ABI 调用数据或合约部署字节码
	AccessList []AccessTuple // EIP-2930 / EIP-1559 的状态访问列表

	// 可选的内部原生 NFT 元数据字段（用于内部 CollectionTx / MintTx 交易）
	Type      TxType            // 原生内部交易类型
	TxInner   any               // 内部具体负载对象（如 CollectionTx 或 MintTx）
	Form      crypto.PublicKey  // 发送方公钥（保留原字段名拼写 Form）
	Signature *crypto.Signature // 发送方签名对象

	FromAddr types.Address // 发送方 20 字节地址（由公钥派生或通过 ecrecover 恢复）
	V        *big.Int      // 以太坊签名 V 值（含链 ID 编码或 yParity）
	R        *big.Int      // 以太坊签名 R 分量
	S        *big.Int      // 以太坊签名 S 分量
	RawBytes []byte        // 标准以太坊 RLP 编码后的原始交易字节

	hash      types.Hash // 缓存的交易哈希
	firstSeen int64      // 节点首次在交易池收到该交易的时间戳（纳秒），用于排队与驱逐策略
}

// NewTransaction 根据负载数据构造一笔默认配置的新交易（默认 GasPrice=1 Gwei, GasLimit=100,000, Value=0）。
func NewTransaction(data []byte) *Transaction {
	return &Transaction{
		Data:     data,
		Value:    big.NewInt(0),
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 100_000,
	}
}

// From 返回交易发送方的 20 字节地址；优先返回已解析的 FromAddr，否则从公钥 Form 派生。
func (tr *Transaction) From() types.Address {
	if !tr.FromAddr.IsZero() {
		return tr.FromAddr
	}
	return tr.Form.Address()
}

// ValueBig 安全地返回转账金额 *big.Int；若 Value 为 nil 则返回 0。
func (tr *Transaction) ValueBig() *big.Int {
	if tr.Value == nil {
		return big.NewInt(0)
	}
	return tr.Value
}

// EffectiveGasPrice 根据当前区块的 baseFee 计算交易实际生效的 Gas 单价：
// 非 EIP-1559 交易直接返回 GasPrice；EIP-1559 交易取 min(baseFee + GasTipCap, GasPrice)。
func (tr *Transaction) EffectiveGasPrice(baseFee *big.Int) *big.Int {
	if tr.GasPrice == nil {
		return big.NewInt(0)
	}
	if tr.TxTypeByte != EthTxTypeEIP1559 {
		return new(big.Int).Set(tr.GasPrice)
	}
	tip := big.NewInt(0)
	if tr.GasTipCap != nil {
		tip = tr.GasTipCap
	}
	bf := big.NewInt(0)
	if baseFee != nil {
		bf = baseFee
	}
	sum := new(big.Int).Add(bf, tip)
	if sum.Cmp(tr.GasPrice) < 0 {
		return sum
	}
	return new(big.Int).Set(tr.GasPrice)
}

// Hash 使用指定的交易哈希器计算并缓存交易哈希。
func (tr *Transaction) Hash(hasher Hasher[*Transaction]) types.Hash {
	if tr.hash.IsZero() {
		tr.hash = hasher.Hash(tr)
	}
	return tr.hash
}

// Sign 使用给定私钥对交易签名：
// 若为普通交易（TxInner == nil），按以太坊 EIP-155 标准格式签名并生成 RawBytes；
// 若包含原生 NFT 内部负载（TxInner != nil），则对 TxHasher 摘要签名并填充 Form 与 Signature。
func (tr *Transaction) Sign(privateKey crypto.PrivateKey) error {
	if tr.TxInner == nil {
		cid := tr.ChainID
		if cid == nil || cid.Sign() <= 0 {
			cid = big.NewInt(13370)
		}
		return tr.SignEIP155(cid, privateKey)
	}

	tr.Form = privateKey.PublicKey()
	tr.FromAddr = tr.Form.Address()
	tr.hash = types.Hash{}
	hash := tr.Hash(TxHasher{})
	sig, err := privateKey.SignDigest(hash.ToSlice())
	if err != nil {
		return err
	}
	tr.Signature = sig
	return nil
}

// Verify 验证交易签名是否合法：
// 若交易包含 RawBytes 或 V 分量，则按以太坊签名规范通过 ecrecover 验签；
// 否则按内部交易格式校验 Signature 与 Form 公钥及地址一致性。
func (tr *Transaction) Verify() error {
	if len(tr.RawBytes) > 0 || tr.V != nil {
		return tr.VerifyEthSignature()
	}

	if tr.Signature == nil {
		return fmt.Errorf("transaction has not signature")
	}
	if len(tr.Form) == 0 {
		return fmt.Errorf("transaction has no sender public key")
	}

	hash := TxHasher{}.Hash(tr)
	if !tr.Signature.VerifyDigest(tr.Form, hash.ToSlice()) {
		return fmt.Errorf("invalid transaction signature")
	}
	if !tr.FromAddr.IsZero() && tr.FromAddr != tr.Form.Address() {
		return fmt.Errorf("transaction sender mismatch")
	}

	return nil
}

// SetFirstSeen 记录交易首次进入节点内存池的时间戳（纳秒）。
func (tr *Transaction) SetFirstSeen(t int64) {
	tr.firstSeen = t
}

// FirstSeen 返回交易首次进入节点内存池的时间戳（纳秒）。
func (tr *Transaction) FirstSeen() int64 {
	return tr.firstSeen
}

// Encode 使用指定的编码器序列化当前交易。
func (tr *Transaction) Encode(enc Encoder[*Transaction]) error {
	return enc.Encode(tr)
}

// Decode 使用指定的解码器反序列化数据到当前交易结构体中。
func (tr *Transaction) Decode(dec Decoder[*Transaction]) error {
	return dec.Decode(tr)
}

// init 向标准库 encoding/gob 注册多态接口字段 TxInner 可能用到的具体结构体类型。
func init() {
	gob.Register(CollectionTx{})
	gob.Register(MintTx{})
}
