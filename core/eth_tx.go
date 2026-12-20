package core

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

const (
	// EthTxTypeLegacy 表示传统以太坊 RLP 交易（无类型前缀字节）。
	EthTxTypeLegacy byte = 0x00
	// EthTxTypeEIP2930 表示支持访问列表的 EIP-2930 类型交易（前缀 0x01）。
	EthTxTypeEIP2930 byte = 0x01
	// EthTxTypeEIP1559 表示支持动态费用模型的 EIP-1559 类型交易（前缀 0x02）。
	EthTxTypeEIP1559 byte = 0x02
)

// AccessTuple 表示 EIP-2930 / EIP-1559 交易访问列表中的单条记录（目标地址及其预热的存储槽键集合）。
type AccessTuple struct {
	Address     types.Address // 被访问的合约地址
	StorageKeys []types.Hash  // 预访问的 32 字节存储槽键列表
}

// DecodeRawEthTransaction 解码以太坊标准 Legacy、EIP-2930 (0x01) 或 EIP-1559 (0x02) 原始 RLP 交易字节，
// 通过 ecrecover 验证发送方签名与地址，并填充返回完整的 *Transaction 对象。
func DecodeRawEthTransaction(raw []byte) (*Transaction, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty raw transaction")
	}

	var (
		tx  *Transaction
		err error
	)

	switch raw[0] {
	case EthTxTypeEIP2930:
		tx, err = decodeEIP2930Tx(raw[1:])
	case EthTxTypeEIP1559:
		tx, err = decodeEIP1559Tx(raw[1:])
	default:
		if raw[0] < 0xc0 {
			return nil, fmt.Errorf("unsupported typed transaction prefix 0x%02x", raw[0])
		}
		tx, err = decodeLegacyTx(raw)
	}
	if err != nil {
		return nil, err
	}

	rawCopy := make([]byte, len(raw))
	copy(rawCopy, raw)
	tx.RawBytes = rawCopy
	tx.hash = crypto.Keccak256(rawCopy)

	if err := tx.VerifyEthSignature(); err != nil {
		return nil, err
	}
	return tx, nil
}

// decodeLegacyTx 解码 9 元组 RLP 格式的以太坊传统（Legacy / EIP-155）交易。
func decodeLegacyTx(raw []byte) (*Transaction, error) {
	item, err := DecodeRLP(raw)
	if err != nil {
		return nil, fmt.Errorf("decode legacy rlp: %w", err)
	}
	if !item.IsList || len(item.List) != 9 {
		return nil, fmt.Errorf("legacy tx expects 9 RLP items, got %d", len(item.List))
	}

	nonce, err := item.List[0].AsUint64()
	if err != nil {
		return nil, err
	}
	gasPrice, err := item.List[1].AsBigInt()
	if err != nil {
		return nil, err
	}
	gasLimit, err := item.List[2].AsUint64()
	if err != nil {
		return nil, err
	}
	toRaw, err := item.List[3].AsAddressPtr()
	if err != nil {
		return nil, err
	}
	value, err := item.List[4].AsBigInt()
	if err != nil {
		return nil, err
	}
	if item.List[5].IsList {
		return nil, errors.New("tx data cannot be RLP list")
	}
	v, err := item.List[6].AsBigInt()
	if err != nil {
		return nil, err
	}
	r, err := item.List[7].AsBigInt()
	if err != nil {
		return nil, err
	}
	s, err := item.List[8].AsBigInt()
	if err != nil {
		return nil, err
	}

	var toPtr *types.Address
	if toRaw != nil {
		addr := types.Address(*toRaw)
		toPtr = &addr
	}

	var chainID *big.Int
	vVal := v.Uint64()
	if vVal >= 35 {
		cid := (vVal - 35) / 2
		chainID = new(big.Int).SetUint64(cid)
	}

	return &Transaction{
		ChainID:    chainID,
		TxTypeByte: EthTxTypeLegacy,
		Nonce:      nonce,
		GasPrice:   gasPrice,
		GasTipCap:  new(big.Int).Set(gasPrice),
		GasLimit:   gasLimit,
		To:         toPtr,
		Value:      value,
		Data:       append([]byte(nil), item.List[5].Bytes...),
		V:          v,
		R:          r,
		S:          s,
	}, nil
}

// decodeEIP2930Tx 解码 11 元组 RLP 格式的 EIP-2930 类型交易（不含 0x01 前缀字节）。
func decodeEIP2930Tx(payload []byte) (*Transaction, error) {
	item, err := DecodeRLP(payload)
	if err != nil {
		return nil, fmt.Errorf("decode eip2930 rlp: %w", err)
	}
	if !item.IsList || len(item.List) != 11 {
		return nil, fmt.Errorf("eip2930 tx expects 11 RLP items, got %d", len(item.List))
	}

	chainID, err := item.List[0].AsBigInt()
	if err != nil {
		return nil, err
	}
	nonce, err := item.List[1].AsUint64()
	if err != nil {
		return nil, err
	}
	gasPrice, err := item.List[2].AsBigInt()
	if err != nil {
		return nil, err
	}
	gasLimit, err := item.List[3].AsUint64()
	if err != nil {
		return nil, err
	}
	toRaw, err := item.List[4].AsAddressPtr()
	if err != nil {
		return nil, err
	}
	value, err := item.List[5].AsBigInt()
	if err != nil {
		return nil, err
	}
	if item.List[6].IsList {
		return nil, errors.New("tx data cannot be RLP list")
	}
	accessList, err := decodeAccessList(item.List[7])
	if err != nil {
		return nil, err
	}
	v, err := item.List[8].AsBigInt()
	if err != nil {
		return nil, err
	}
	r, err := item.List[9].AsBigInt()
	if err != nil {
		return nil, err
	}
	s, err := item.List[10].AsBigInt()
	if err != nil {
		return nil, err
	}

	var toPtr *types.Address
	if toRaw != nil {
		addr := types.Address(*toRaw)
		toPtr = &addr
	}

	return &Transaction{
		ChainID:    chainID,
		TxTypeByte: EthTxTypeEIP2930,
		Nonce:      nonce,
		GasPrice:   gasPrice,
		GasTipCap:  new(big.Int).Set(gasPrice),
		GasLimit:   gasLimit,
		To:         toPtr,
		Value:      value,
		Data:       append([]byte(nil), item.List[6].Bytes...),
		AccessList: accessList,
		V:          v,
		R:          r,
		S:          s,
	}, nil
}

// decodeEIP1559Tx 解码 12 元组 RLP 格式的 EIP-1559 类型交易（不含 0x02 前缀字节）。
func decodeEIP1559Tx(payload []byte) (*Transaction, error) {
	item, err := DecodeRLP(payload)
	if err != nil {
		return nil, fmt.Errorf("decode eip1559 rlp: %w", err)
	}
	if !item.IsList || len(item.List) != 12 {
		return nil, fmt.Errorf("eip1559 tx expects 12 RLP items, got %d", len(item.List))
	}

	chainID, err := item.List[0].AsBigInt()
	if err != nil {
		return nil, err
	}
	nonce, err := item.List[1].AsUint64()
	if err != nil {
		return nil, err
	}
	maxPriorityFee, err := item.List[2].AsBigInt()
	if err != nil {
		return nil, err
	}
	maxFee, err := item.List[3].AsBigInt()
	if err != nil {
		return nil, err
	}
	gasLimit, err := item.List[4].AsUint64()
	if err != nil {
		return nil, err
	}
	toRaw, err := item.List[5].AsAddressPtr()
	if err != nil {
		return nil, err
	}
	value, err := item.List[6].AsBigInt()
	if err != nil {
		return nil, err
	}
	if item.List[7].IsList {
		return nil, errors.New("tx data cannot be RLP list")
	}
	accessList, err := decodeAccessList(item.List[8])
	if err != nil {
		return nil, err
	}
	v, err := item.List[9].AsBigInt()
	if err != nil {
		return nil, err
	}
	r, err := item.List[10].AsBigInt()
	if err != nil {
		return nil, err
	}
	s, err := item.List[11].AsBigInt()
	if err != nil {
		return nil, err
	}

	var toPtr *types.Address
	if toRaw != nil {
		addr := types.Address(*toRaw)
		toPtr = &addr
	}

	return &Transaction{
		ChainID:    chainID,
		TxTypeByte: EthTxTypeEIP1559,
		Nonce:      nonce,
		GasPrice:   maxFee,
		GasTipCap:  maxPriorityFee,
		GasLimit:   gasLimit,
		To:         toPtr,
		Value:      value,
		Data:       append([]byte(nil), item.List[7].Bytes...),
		AccessList: accessList,
		V:          v,
		R:          r,
		S:          s,
	}, nil
}

// decodeAccessList 将 RLP 列表节点解码为 AccessTuple 访问列表切片。
func decodeAccessList(item RLPItem) ([]AccessTuple, error) {
	if !item.IsList {
		return nil, errors.New("access list must be an RLP list")
	}
	out := make([]AccessTuple, 0, len(item.List))
	for _, entry := range item.List {
		if !entry.IsList || len(entry.List) != 2 {
			return nil, errors.New("invalid access list tuple")
		}
		addrBytes, err := entry.List[0].AsAddressPtr()
		if err != nil || addrBytes == nil {
			return nil, errors.New("invalid access list address")
		}
		if !entry.List[1].IsList {
			return nil, errors.New("access list storage keys must be a list")
		}
		keys := make([]types.Hash, 0, len(entry.List[1].List))
		for _, kItem := range entry.List[1].List {
			h, err := types.HashFromBytes(kItem.Bytes)
			if err != nil {
				return nil, fmt.Errorf("invalid access list storage key: %w", err)
			}
			keys = append(keys, h)
		}
		out = append(out, AccessTuple{
			Address:     types.Address(*addrBytes),
			StorageKeys: keys,
		})
	}
	return out, nil
}

// encodeAccessList 将 AccessTuple 切片编码为符合 RLP 规范的嵌套 RLPList。
func encodeAccessList(list []AccessTuple) RLPItem {
	items := make([]RLPItem, 0, len(list))
	for _, tuple := range list {
		keys := make([]RLPItem, 0, len(tuple.StorageKeys))
		for _, k := range tuple.StorageKeys {
			keys = append(keys, RLPBytes(k.ToSlice()))
		}
		items = append(items, RLPList(
			RLPBytes(tuple.Address.ToSlice()),
			RLPList(keys...),
		))
	}
	return RLPList(items...)
}

// encodeAddressPtr 将可选地址指针编码为 RLPBytes（nil 编码为空字节串，表示部署合约）。
func encodeAddressPtr(addr *types.Address) RLPItem {
	if addr == nil {
		return RLPBytes(nil)
	}
	return RLPBytes(addr.ToSlice())
}

// EthSigningHashAndRecID 根据交易类型（Legacy/EIP-155/EIP-2930/EIP-1559）重新构造待签名原像的 Keccak-256 摘要，
// 并从 V 分量中提取对应的恢复 ID（recID，0 或 1），用于后续公钥恢复验签。
func (tr *Transaction) EthSigningHashAndRecID() (types.Hash, byte, error) {
	if tr.V == nil || tr.R == nil || tr.S == nil {
		return types.Hash{}, 0, errors.New("missing V/R/S signature")
	}

	switch tr.TxTypeByte {
	case EthTxTypeLegacy:
		vVal := tr.V.Uint64()
		if vVal == 27 || vVal == 28 {
			recID := byte(vVal - 27)
			payload := RLPList(
				RLPUint64(tr.Nonce),
				RLPBigInt(tr.GasPrice),
				RLPUint64(tr.GasLimit),
				encodeAddressPtr(tr.To),
				RLPBigInt(tr.Value),
				RLPBytes(tr.Data),
			).Encode()
			return crypto.Keccak256(payload), recID, nil
		}
		if vVal < 35 {
			return types.Hash{}, 0, fmt.Errorf("invalid legacy signature V=%d", vVal)
		}
		chainID := new(big.Int).SetUint64((vVal - 35) / 2)
		recID := byte((vVal - 35) % 2)
		payload := RLPList(
			RLPUint64(tr.Nonce),
			RLPBigInt(tr.GasPrice),
			RLPUint64(tr.GasLimit),
			encodeAddressPtr(tr.To),
			RLPBigInt(tr.Value),
			RLPBytes(tr.Data),
			RLPBigInt(chainID),
			RLPUint64(0),
			RLPUint64(0),
		).Encode()
		return crypto.Keccak256(payload), recID, nil

	case EthTxTypeEIP2930:
		yParity := tr.V.Uint64()
		if yParity > 1 {
			return types.Hash{}, 0, fmt.Errorf("invalid eip2930 yParity=%d", yParity)
		}
		payload := RLPList(
			RLPBigInt(tr.ChainID),
			RLPUint64(tr.Nonce),
			RLPBigInt(tr.GasPrice),
			RLPUint64(tr.GasLimit),
			encodeAddressPtr(tr.To),
			RLPBigInt(tr.Value),
			RLPBytes(tr.Data),
			encodeAccessList(tr.AccessList),
		).Encode()
		return crypto.Keccak256([]byte{EthTxTypeEIP2930}, payload), byte(yParity), nil

	case EthTxTypeEIP1559:
		yParity := tr.V.Uint64()
		if yParity > 1 {
			return types.Hash{}, 0, fmt.Errorf("invalid eip1559 yParity=%d", yParity)
		}
		payload := RLPList(
			RLPBigInt(tr.ChainID),
			RLPUint64(tr.Nonce),
			RLPBigInt(tr.GasTipCap),
			RLPBigInt(tr.GasPrice),
			RLPUint64(tr.GasLimit),
			encodeAddressPtr(tr.To),
			RLPBigInt(tr.Value),
			RLPBytes(tr.Data),
			encodeAccessList(tr.AccessList),
		).Encode()
		return crypto.Keccak256([]byte{EthTxTypeEIP1559}, payload), byte(yParity), nil

	default:
		return types.Hash{}, 0, fmt.Errorf("unknown eth tx type %d", tr.TxTypeByte)
	}
}

// VerifyEthSignature 通过 ecrecover 还原以太坊交易签名者的公钥和地址，校验签名有效性及发送方匹配情况，
// 并在成功后回填 Form、FromAddr 与 Signature 字段。
func (tr *Transaction) VerifyEthSignature() error {
	digest, recID, err := tr.EthSigningHashAndRecID()
	if err != nil {
		return err
	}
	pub, addr, err := crypto.Ecrecover(digest[:], tr.R, tr.S, recID)
	if err != nil {
		return fmt.Errorf("invalid transaction signature: %w", err)
	}
	if !tr.FromAddr.IsZero() && tr.FromAddr != addr {
		return fmt.Errorf("sender mismatch: expected %s, recovered %s", tr.FromAddr.Hex(), addr.Hex())
	}
	if len(tr.Form) == 0 {
		tr.Form = pub
	}
	if tr.FromAddr.IsZero() {
		tr.FromAddr = addr
	}
	if tr.Signature == nil {
		tr.Signature = &crypto.Signature{R: tr.R, S: tr.S, V: recID}
	}
	return nil
}

// SignEIP155 使用标准以太坊 EIP-155 RLP 格式对交易进行签名（含 chainID 防重放），
// 并填充 V/R/S、Signature、Form、FromAddr、RawBytes 与交易哈希。
func (tr *Transaction) SignEIP155(chainID *big.Int, privateKey crypto.PrivateKey) error {
	if chainID == nil || chainID.Sign() <= 0 {
		chainID = big.NewInt(1)
	}
	if tr.GasPrice == nil {
		tr.GasPrice = big.NewInt(1_000_000_000) // 1 Gwei default
	}
	if tr.GasTipCap == nil {
		tr.GasTipCap = new(big.Int).Set(tr.GasPrice)
	}
	if tr.GasLimit == 0 {
		tr.GasLimit = 100_000
	}
	if tr.Value == nil {
		tr.Value = big.NewInt(0)
	}

	tr.ChainID = new(big.Int).Set(chainID)
	tr.TxTypeByte = EthTxTypeLegacy

	signingBytes := RLPList(
		RLPUint64(tr.Nonce),
		RLPBigInt(tr.GasPrice),
		RLPUint64(tr.GasLimit),
		encodeAddressPtr(tr.To),
		RLPBigInt(tr.Value),
		RLPBytes(tr.Data),
		RLPBigInt(chainID),
		RLPUint64(0),
		RLPUint64(0),
	).Encode()

	digest := crypto.Keccak256(signingBytes)
	sig, err := privateKey.SignDigest(digest[:])
	if err != nil {
		return err
	}

	v := new(big.Int).Mul(chainID, big.NewInt(2))
	v.Add(v, big.NewInt(35+int64(sig.V)))

	tr.V = v
	tr.R = sig.R
	tr.S = sig.S
	tr.Signature = sig
	tr.Form = privateKey.PublicKey()
	tr.FromAddr = tr.Form.Address()

	tr.RawBytes = RLPList(
		RLPUint64(tr.Nonce),
		RLPBigInt(tr.GasPrice),
		RLPUint64(tr.GasLimit),
		encodeAddressPtr(tr.To),
		RLPBigInt(tr.Value),
		RLPBytes(tr.Data),
		RLPBigInt(tr.V),
		RLPBigInt(tr.R),
		RLPBigInt(tr.S),
	).Encode()
	tr.hash = crypto.Keccak256(tr.RawBytes)
	return nil
}

// ComputeContractAddress 按以太坊 CREATE 规则确定性计算新部署合约的地址：
// Keccak256(RLP([sender, nonce]))[12:]。
func ComputeContractAddress(sender types.Address, nonce uint64) types.Address {
	rlpBytes := RLPList(
		RLPBytes(sender.ToSlice()),
		RLPUint64(nonce),
	).Encode()
	h := crypto.Keccak256(rlpBytes)
	return types.AddressFromBytes(h[12:])
}
