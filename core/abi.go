package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// System contract addresses
var (
	// TokenFactoryAddress is the deterministic system contract address used to create new ERC-20 tokens.
	TokenFactoryAddress = mustParseAddr("0x0000000000000000000000000000000000001000")
)

func mustParseAddr(s string) types.Address {
	a, err := types.ParseAddress(s)
	if err != nil {
		panic(err)
	}
	return a
}

// Standard 4-byte ABI function selectors and 32-byte event topic0 hashes.
var (
	SelName         = selector4("name()")
	SelSymbol       = selector4("symbol()")
	SelDecimals     = selector4("decimals()")
	SelTotalSupply  = selector4("totalSupply()")
	SelBalanceOf    = selector4("balanceOf(address)")
	SelAllowance    = selector4("allowance(address,address)")
	SelTransfer     = selector4("transfer(address,uint256)")
	SelApprove      = selector4("approve(address,uint256)")
	SelTransferFrom = selector4("transferFrom(address,address,uint256)")

	SelCreateToken = selector4("createToken(string,string,uint8,uint256)")

	TopicTransfer     = crypto.Keccak256([]byte("Transfer(address,address,uint256)"))
	TopicApproval     = crypto.Keccak256([]byte("Approval(address,address,uint256)"))
	TopicTokenCreated = crypto.Keccak256([]byte("TokenCreated(address,address,string,string,uint8,uint256)"))
)

func selector4(sig string) [4]byte {
	h := crypto.Keccak256([]byte(sig))
	var s [4]byte
	copy(s[:], h[:4])
	return s
}

func ABIEncodeUint256(v *big.Int) []byte {
	out := make([]byte, 32)
	if v == nil || v.Sign() == 0 {
		return out
	}
	b := v.Bytes()
	if len(b) > 32 {
		b = b[len(b)-32:]
	}
	copy(out[32-len(b):], b)
	return out
}

func ABIEncodeBool(v bool) []byte {
	out := make([]byte, 32)
	if v {
		out[31] = 1
	}
	return out
}

func ABIEncodeAddress(a types.Address) []byte {
	out := make([]byte, 32)
	copy(out[12:], a[:])
	return out
}

func ABIEncodeString(s string) []byte {
	b := []byte(s)
	paddedLen := ((len(b) + 31) / 32) * 32
	out := make([]byte, 64+paddedLen)
	// Offset to string payload = 32
	out[31] = 32
	// Length at word 1
	binary.BigEndian.PutUint64(out[56:64], uint64(len(b)))
	copy(out[64:], b)
	return out
}

func ABIDecodeAddress(word []byte) (types.Address, error) {
	if len(word) < 32 {
		return types.Address{}, errors.New("abi word shorter than 32 bytes")
	}
	return types.AddressFromBytes(word[12:32]), nil
}

func ABIDecodeUint256(word []byte) (*big.Int, error) {
	if len(word) < 32 {
		return nil, errors.New("abi word shorter than 32 bytes")
	}
	return new(big.Int).SetBytes(word[:32]), nil
}

func ABIDecodeStringAt(args []byte, offsetBytes int) (string, error) {
	if offsetBytes < 0 || offsetBytes+32 > len(args) {
		return "", fmt.Errorf("abi string offset %d out of bounds (len=%d)", offsetBytes, len(args))
	}
	strLenBig := new(big.Int).SetBytes(args[offsetBytes : offsetBytes+32])
	if !strLenBig.IsUint64() || strLenBig.Uint64() > 1024 {
		return "", errors.New("abi string length too large")
	}
	strLen := int(strLenBig.Uint64())
	start := offsetBytes + 32
	if start+strLen > len(args) {
		return "", errors.New("abi string payload truncated")
	}
	return string(args[start : start+strLen]), nil
}

// EncodeCreateTokenCalldata encodes createToken(string name, string symbol, uint8 decimals, uint256 totalSupply).
func EncodeCreateTokenCalldata(name, symbol string, decimals uint8, totalSupply *big.Int) []byte {
	nameBytes := []byte(name)
	symBytes := []byte(symbol)
	namePadded := ((len(nameBytes) + 31) / 32) * 32
	if namePadded == 0 {
		namePadded = 32
	}
	symPadded := ((len(symBytes) + 31) / 32) * 32
	if symPadded == 0 {
		symPadded = 32
	}

	nameOffset := 128
	symOffset := nameOffset + 32 + namePadded

	args := make([]byte, symOffset+32+symPadded)
	binary.BigEndian.PutUint64(args[24:32], uint64(nameOffset))
	binary.BigEndian.PutUint64(args[56:64], uint64(symOffset))
	args[95] = decimals
	copy(args[96:128], ABIEncodeUint256(totalSupply))

	binary.BigEndian.PutUint64(args[nameOffset+24:nameOffset+32], uint64(len(nameBytes)))
	copy(args[nameOffset+32:], nameBytes)

	binary.BigEndian.PutUint64(args[symOffset+24:symOffset+32], uint64(len(symBytes)))
	copy(args[symOffset+32:], symBytes)

	out := make([]byte, 4+len(args))
	copy(out[:4], SelCreateToken[:])
	copy(out[4:], args)
	return out
}

// DecodeCreateTokenCalldata decodes createToken(string name, string symbol, uint8 decimals, uint256 totalSupply) arguments (without 4-byte selector).
func DecodeCreateTokenCalldata(args []byte) (name, symbol string, decimals uint8, totalSupply *big.Int, err error) {
	if len(args) < 128 {
		return "", "", 0, nil, errors.New("createToken calldata too short")
	}
	nameOffBig, _ := ABIDecodeUint256(args[0:32])
	symOffBig, _ := ABIDecodeUint256(args[32:64])
	decBig, _ := ABIDecodeUint256(args[64:96])
	supply, _ := ABIDecodeUint256(args[96:128])

	if !nameOffBig.IsUint64() || !symOffBig.IsUint64() || !decBig.IsUint64() || decBig.Uint64() > 30 {
		return "", "", 0, nil, errors.New("invalid createToken arguments")
	}
	name, err = ABIDecodeStringAt(args, int(nameOffBig.Uint64()))
	if err != nil {
		return "", "", 0, nil, err
	}
	symbol, err = ABIDecodeStringAt(args, int(symOffBig.Uint64()))
	if err != nil {
		return "", "", 0, nil, err
	}
	return name, symbol, uint8(decBig.Uint64()), supply, nil
}

// EncodeERC20TransferCalldata encodes transfer(address to, uint256 amount).
func EncodeERC20TransferCalldata(to types.Address, amount *big.Int) []byte {
	out := make([]byte, 4+64)
	copy(out[:4], SelTransfer[:])
	copy(out[4:36], ABIEncodeAddress(to))
	copy(out[36:68], ABIEncodeUint256(amount))
	return out
}

// EncodeTokenCreatedLogData encodes the non-indexed data of TokenCreated(address indexed token, address indexed creator, string name, string symbol, uint8 decimals, uint256 totalSupply).
func EncodeTokenCreatedLogData(name, symbol string, decimals uint8, totalSupply *big.Int) []byte {
	return EncodeCreateTokenCalldata(name, symbol, decimals, totalSupply)[4:]
}
