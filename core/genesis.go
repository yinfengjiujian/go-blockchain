package core

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// GenesisConfig 定义确定性的创世链配置参数、PoA 验证者集合与创世初始账户余额分配。
type GenesisConfig struct {
	ChainID        uint64            `json:"chainId"`                   // 链 ID（例如 13370）
	ChainName      string            `json:"chainName"`                 // 链显示名称（用于 Web UI 与网络元数据）
	NativeSymbol   string            `json:"nativeSymbol"`              // 原生代币符号（例如 DUAN）
	BlockTimeMs    int64             `json:"blockTimeMs"`               // PoA 出块间隔（毫秒）
	MinGasPriceWei string            `json:"minGasPriceWei,omitempty"`  // 最低 Gas 单价（十进制 Wei 字符串）
	TokenCreateFee string            `json:"tokenCreateFeeWei,omitempty"` // 创建链上代币所需收取的手续费（十进制 Wei 字符串）
	Timestamp      int64             `json:"timestamp"`                 // 创世区块固定时间戳（纳秒），保证全网创世哈希一致
	Validators     []string          `json:"validators"`                // 初始 PoA 验证者压缩 secp256k1 公钥列表（十六进制）
	Alloc          map[string]string `json:"alloc"`                     // 初始余额分配表：0x 地址 -> 十进制 Wei 字符串
}

// LoadGenesisConfig 从指定 JSON 文件路径读取并反序列化 GenesisConfig 配置。
func LoadGenesisConfig(path string) (*GenesisConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg GenesisConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse genesis config %s: %w", path, err)
	}
	return &cfg, nil
}

// SaveGenesisConfig 将 GenesisConfig 格式化为 JSON 并保存到指定路径（自动创建父目录）。
func SaveGenesisConfig(path string, cfg *GenesisConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// ParseValidators 将配置中的十六进制验证者公钥字符串解析为 []crypto.PublicKey 切片。
func (cfg *GenesisConfig) ParseValidators() ([]crypto.PublicKey, error) {
	out := make([]crypto.PublicKey, 0, len(cfg.Validators))
	for _, s := range cfg.Validators {
		b, err := hex.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("invalid validator pubkey hex %q: %w", s, err)
		}
		out = append(out, crypto.PublicKey(b))
	}
	return out, nil
}

// ParseAlloc 将配置中的地址与余额映射表解析为 map[types.Address]*big.Int（Wei 单位）。
func (cfg *GenesisConfig) ParseAlloc() (map[types.Address]*big.Int, error) {
	out := make(map[types.Address]*big.Int, len(cfg.Alloc))
	for addrStr, amtStr := range cfg.Alloc {
		addr, err := types.ParseAddress(addrStr)
		if err != nil {
			return nil, fmt.Errorf("invalid alloc address %q: %w", addrStr, err)
		}
		amt, ok := new(big.Int).SetString(amtStr, 10)
		if !ok {
			return nil, fmt.Errorf("invalid alloc amount %q for %s", amtStr, addrStr)
		}
		out[addr] = amt
	}
	return out, nil
}

// BuildGenesisBlock 根据当前配置确定性地构建并签名高度为 0 的创世区块，
// 确保相同配置在任意节点上生成的创世区块哈希完全一致。
func (cfg *GenesisConfig) BuildGenesisBlock() *Block {
	genesisKey := crypto.NewPrivateKeyFromSeed("duanBlock-deterministic-genesis-v2")
	dataHash, _ := CalculateDataHash(nil)
	ts := cfg.Timestamp
	if ts == 0 {
		ts = 1700000000000000000
	}
	header := &Header{
		Version:   1,
		DataHash:  dataHash,
		Height:    0,
		Timestamp: ts,
	}
	b, _ := NewBlock(header, nil)
	if err := b.Sign(genesisKey); err != nil {
		panic(err)
	}
	return b
}
