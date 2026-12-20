package core

import (
	"bytes"
	"encoding/binary"
	"hash"
	"math/big"
	"sort"

	"github.com/yinfengjiujian/blockChain/types"
	"golang.org/x/crypto/sha3"
)

// hashWriteU32 向流式哈希器写入 4 字节大端序 uint32。
func hashWriteU32(h hash.Hash, v uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	_, _ = h.Write(b[:])
}

// hashWriteU64 向流式哈希器写入 8 字节大端序 uint64。
func hashWriteU64(h hash.Hash, v uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	_, _ = h.Write(b[:])
}

// hashWriteLenBytes 向流式哈希器写入 4 字节长度前缀与原始字节切片（零中间 buffer 分配）。
func hashWriteLenBytes(h hash.Hash, b []byte) {
	hashWriteU32(h, uint32(len(b)))
	if len(b) > 0 {
		_, _ = h.Write(b)
	}
}

// ComputeStateRoot 计算完整世界状态的确定性 Keccak-256 根哈希（兼容直接传入快照映射的调用方）。
// 注：与 ComputeStateRootZeroCopy 输出 100% 字节级一致；若未来升级至百万级账户规模，可在 Header.Version == 3 切换为增量 MPT。
func ComputeStateRoot(
	accounts map[types.Address]Account,
	tokens map[types.Address]*TokenInfo,
	tokenBalances map[TokenBalanceKey]*big.Int,
	allowances map[TokenAllowanceKey]*big.Int,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) types.Hash {
	accPtrs := make(map[types.Address]*Account, len(accounts))
	for addr, acc := range accounts {
		a := acc
		accPtrs[addr] = &a
	}
	return computeStateRootHashed(accPtrs, tokens, tokenBalances, allowances, collections, mints, contractKV)
}

// ComputeStateRootZeroCopy 直接在各状态容器的只读锁内流式计算世界状态根，
// 避免 Snapshot()/ExportState() 带来的全量 map 与 *big.Int 深拷贝分配。
func ComputeStateRootZeroCopy(
	accountState *AccountState,
	tokenState *TokenState,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractState *State,
) types.Hash {
	var out types.Hash
	accountState.WithReadLock(func(accounts map[types.Address]*Account) {
		tokenState.WithReadLock(func(tokens map[types.Address]*TokenInfo, balances map[TokenBalanceKey]*big.Int, allowances map[TokenAllowanceKey]*big.Int) {
			contractState.WithReadLock(func(kv map[string][]byte) {
				out = computeStateRootHashed(accounts, tokens, balances, allowances, collections, mints, kv)
			})
		})
	})
	return out
}

// computeStateRootHashed 使用流式 Keccak-256 顺序哈希 7 类规范排序的世界状态条目。
func computeStateRootHashed(
	accounts map[types.Address]*Account,
	tokens map[types.Address]*TokenInfo,
	tokenBalances map[TokenBalanceKey]*big.Int,
	allowances map[TokenAllowanceKey]*big.Int,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) types.Hash {
	h := sha3.NewLegacyKeccak256()

	// 1. 原生账户状态（按地址字典序排列，跳过余额与 Nonce 均为 0 的空账户）
	accAddrs := make([]types.Address, 0, len(accounts))
	for addr, acc := range accounts {
		if acc == nil || (acc.BalanceBig().Sign() == 0 && acc.Nonce == 0) {
			continue
		}
		accAddrs = append(accAddrs, addr)
	}
	sort.Slice(accAddrs, func(i, j int) bool {
		return bytes.Compare(accAddrs[i][:], accAddrs[j][:]) < 0
	})
	hashWriteU32(h, uint32(len(accAddrs)))
	for _, addr := range accAddrs {
		acc := accounts[addr]
		_, _ = h.Write(addr[:])
		hashWriteU64(h, acc.Nonce)
		hashWriteLenBytes(h, acc.BalanceBig().Bytes())
	}

	// 2. 已发行 ERC-20 代币元信息（按合约地址排列）
	tokAddrs := make([]types.Address, 0, len(tokens))
	for addr, tok := range tokens {
		if tok != nil {
			tokAddrs = append(tokAddrs, addr)
		}
	}
	sort.Slice(tokAddrs, func(i, j int) bool {
		return bytes.Compare(tokAddrs[i][:], tokAddrs[j][:]) < 0
	})
	hashWriteU32(h, uint32(len(tokAddrs)))
	for _, addr := range tokAddrs {
		tok := tokens[addr]
		_, _ = h.Write(tok.Address[:])
		_, _ = h.Write(tok.Creator[:])
		_, _ = h.Write([]byte{tok.Decimals})
		hashWriteLenBytes(h, []byte(tok.Name))
		hashWriteLenBytes(h, []byte(tok.Symbol))
		if tok.TotalSupply != nil {
			hashWriteLenBytes(h, tok.TotalSupply.Bytes())
		} else {
			hashWriteLenBytes(h, nil)
		}
		hashWriteU32(h, tok.CreatedAt)
		_, _ = h.Write(tok.TxHash[:])
	}

	// 3. ERC-20 代币余额（跳过零余额条目）
	balKeys := make([]TokenBalanceKey, 0, len(tokenBalances))
	for k, v := range tokenBalances {
		if v != nil && v.Sign() > 0 {
			balKeys = append(balKeys, k)
		}
	}
	sort.Slice(balKeys, func(i, j int) bool {
		if c := bytes.Compare(balKeys[i].Token[:], balKeys[j].Token[:]); c != 0 {
			return c < 0
		}
		return bytes.Compare(balKeys[i].Owner[:], balKeys[j].Owner[:]) < 0
	})
	hashWriteU32(h, uint32(len(balKeys)))
	for _, k := range balKeys {
		_, _ = h.Write(k.Token[:])
		_, _ = h.Write(k.Owner[:])
		hashWriteLenBytes(h, tokenBalances[k].Bytes())
	}

	// 4. ERC-20 代币授权额度（跳过零额度条目）
	allowKeys := make([]TokenAllowanceKey, 0, len(allowances))
	for k, v := range allowances {
		if v != nil && v.Sign() > 0 {
			allowKeys = append(allowKeys, k)
		}
	}
	sort.Slice(allowKeys, func(i, j int) bool {
		if c := bytes.Compare(allowKeys[i].Token[:], allowKeys[j].Token[:]); c != 0 {
			return c < 0
		}
		if c := bytes.Compare(allowKeys[i].Owner[:], allowKeys[j].Owner[:]); c != 0 {
			return c < 0
		}
		return bytes.Compare(allowKeys[i].Spender[:], allowKeys[j].Spender[:]) < 0
	})
	hashWriteU32(h, uint32(len(allowKeys)))
	for _, k := range allowKeys {
		_, _ = h.Write(k.Token[:])
		_, _ = h.Write(k.Owner[:])
		_, _ = h.Write(k.Spender[:])
		hashWriteLenBytes(h, allowances[k].Bytes())
	}

	// 5. 原生 NFT 合集状态
	colHashes := make([]types.Hash, 0, len(collections))
	for ch, col := range collections {
		if col != nil {
			colHashes = append(colHashes, ch)
		}
	}
	sort.Slice(colHashes, func(i, j int) bool {
		return bytes.Compare(colHashes[i][:], colHashes[j][:]) < 0
	})
	hashWriteU32(h, uint32(len(colHashes)))
	for _, ch := range colHashes {
		col := collections[ch]
		_, _ = h.Write(ch[:])
		hashWriteLenBytes(h, col.Owner)
		hashWriteU64(h, uint64(col.Tx.Fee))
		hashWriteLenBytes(h, col.Tx.MetaData)
	}

	// 6. 原生 NFT 铸造记录
	mintHashes := make([]types.Hash, 0, len(mints))
	for mh, m := range mints {
		if m != nil {
			mintHashes = append(mintHashes, mh)
		}
	}
	sort.Slice(mintHashes, func(i, j int) bool {
		return bytes.Compare(mintHashes[i][:], mintHashes[j][:]) < 0
	})
	hashWriteU32(h, uint32(len(mintHashes)))
	for _, mh := range mintHashes {
		m := mints[mh]
		_, _ = h.Write(mh[:])
		_, _ = h.Write(m.NFT[:])
		_, _ = h.Write(m.Collection[:])
		hashWriteU64(h, uint64(m.Fee))
		hashWriteLenBytes(h, m.MetaData)
		hashWriteLenBytes(h, m.CollectionOwner)
	}

	// 7. VM 合约键值存储
	kvKeys := make([]string, 0, len(contractKV))
	for k := range contractKV {
		kvKeys = append(kvKeys, k)
	}
	sort.Strings(kvKeys)
	hashWriteU32(h, uint32(len(kvKeys)))
	for _, k := range kvKeys {
		hashWriteLenBytes(h, []byte(k))
		hashWriteLenBytes(h, contractKV[k])
	}

	var out types.Hash
	copy(out[:], h.Sum(nil))
	return out
}

// ComputeReceiptsRoot 使用流式 Keccak-256 根据区块内有序交易回执及事件日志计算确定性根哈希。
// 不包含 BlockHash 字段，从而支持在签名封装区块头之前预计算 ReceiptsRoot。
func ComputeReceiptsRoot(receipts []TxReceipt) types.Hash {
	h := sha3.NewLegacyKeccak256()
	hashWriteU32(h, uint32(len(receipts)))

	for _, r := range receipts {
		_, _ = h.Write(r.TxHash[:])
		hashWriteU32(h, r.TxIndex)
		hashWriteU32(h, r.BlockHeight)
		_, _ = h.Write(r.From[:])
		if r.To != nil {
			hashWriteLenBytes(h, r.To[:])
		} else {
			hashWriteLenBytes(h, nil)
		}
		if r.ContractAddress != nil {
			hashWriteLenBytes(h, r.ContractAddress[:])
		} else {
			hashWriteLenBytes(h, nil)
		}
		if r.Value != nil {
			hashWriteLenBytes(h, r.Value.Bytes())
		} else {
			hashWriteLenBytes(h, nil)
		}
		hashWriteU64(h, r.GasUsed)
		if r.EffectiveGas != nil {
			hashWriteLenBytes(h, r.EffectiveGas.Bytes())
		} else {
			hashWriteLenBytes(h, nil)
		}
		if r.Success {
			_, _ = h.Write([]byte{1})
		} else {
			_, _ = h.Write([]byte{0})
		}
		hashWriteLenBytes(h, []byte(r.Error))
		hashWriteLenBytes(h, []byte(r.Kind))
		hashWriteLenBytes(h, []byte(r.Summary))

		hashWriteU32(h, uint32(len(r.Logs)))
		for _, lg := range r.Logs {
			_, _ = h.Write(lg.Address[:])
			hashWriteU32(h, uint32(len(lg.Topics)))
			for _, tp := range lg.Topics {
				_, _ = h.Write(tp[:])
			}
			hashWriteLenBytes(h, lg.Data)
			hashWriteU32(h, lg.TxIndex)
			hashWriteU32(h, lg.LogIndex)
		}
	}

	var out types.Hash
	copy(out[:], h.Sum(nil))
	return out
}
