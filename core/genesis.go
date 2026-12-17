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

// GenesisConfig defines deterministic chain parameters, PoA validators, and initial balances.
type GenesisConfig struct {
	ChainID        uint64            `json:"chainId"`
	ChainName      string            `json:"chainName"`
	NativeSymbol   string            `json:"nativeSymbol"`
	BlockTimeMs    int64             `json:"blockTimeMs"`
	MinGasPriceWei string            `json:"minGasPriceWei,omitempty"`
	TokenCreateFee string            `json:"tokenCreateFeeWei,omitempty"`
	Timestamp      int64             `json:"timestamp"`
	Validators     []string          `json:"validators"` // Compressed secp256k1 public keys (hex)
	Alloc          map[string]string `json:"alloc"`      // 0x-prefixed address -> Wei decimal string
}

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
