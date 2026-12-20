package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

// 系统预置合约地址定义
var (
	// TokenFactoryAddress 是用于链上创建新 ERC-20 代币的确定性系统工厂合约地址（0x...1000）。
	TokenFactoryAddress = mustParseAddr("0x0000000000000000000000000000000000001000")
)

// mustParseAddr 解析编译期常量地址字符串，格式无效时直接 panic。
func mustParseAddr(s string) types.Address {
	a, err := types.ParseAddress(s)
	if err != nil {
		panic(err)
	}
	return a
}

// 标准 4 字节以太坊 ABI 函数选择器（Function Selector）与 32 字节事件 Topic0 签名哈希。
var (
	SelName         = selector4("name()")                                         // 查询代币名称
	SelSymbol       = selector4("symbol()")                                       // 查询代币符号
	SelDecimals     = selector4("decimals()")                                     // 查询代币小数位数
	SelTotalSupply  = selector4("totalSupply()")                                  // 查询代币总发行量
	SelBalanceOf    = selector4("balanceOf(address)")                             // 查询指定地址代币余额
	SelAllowance    = selector4("allowance(address,address)")                     // 查询授权额度
	SelTransfer     = selector4("transfer(address,uint256)")                      // ERC-20 转账
	SelApprove      = selector4("approve(address,uint256)")                       // ERC-20 授权额度
	SelTransferFrom = selector4("transferFrom(address,address,uint256)")          // ERC-20 代理转账

	SelCreateToken = selector4("createToken(string,string,uint8,uint256)")        // 系统代币工厂创建代币接口

	TopicTransfer     = crypto.Keccak256([]byte("Transfer(address,address,uint256)"))                    // ERC-20 Transfer 事件 Topic0
	TopicApproval     = crypto.Keccak256([]byte("Approval(address,address,uint256)"))                    // ERC-20 Approval 事件 Topic0
	TopicTokenCreated = crypto.Keccak256([]byte("TokenCreated(address,address,string,string,uint8,uint256)")) // 代币创建事件 Topic0
)

// selector4 根据 Solidity 函数签名字符串计算 Keccak-256 哈希的前 4 个字节作为函数选择器。
func selector4(sig string) [4]byte {
	h := crypto.Keccak256([]byte(sig))
	var s [4]byte
	copy(s[:], h[:4])
	return s
}

// ABIEncodeUint256 将无符号大整数按以太坊 ABI 规范编码为 32 字节左补零（大端序）字节数组。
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

// ABIEncodeBool 将布尔值编码为 32 字节 ABI 字（true 时末字节为 1，false 全 0）。
func ABIEncodeBool(v bool) []byte {
	out := make([]byte, 32)
	if v {
		out[31] = 1
	}
	return out
}

// ABIEncodeAddress 将 20 字节地址编码为 32 字节左补 12 字节零的 ABI 字。
func ABIEncodeAddress(a types.Address) []byte {
	out := make([]byte, 32)
	copy(out[12:], a[:])
	return out
}

// ABIEncodeString 将单返回值字符串按以太坊动态 ABI 规范编码（32 字节偏移量=32 + 32 字节长度 + 32 字节对齐的 UTF-8 内容）。
func ABIEncodeString(s string) []byte {
	b := []byte(s)
	paddedLen := ((len(b) + 31) / 32) * 32
	out := make([]byte, 64+paddedLen)
	// 字符串载荷起始偏移量为 32 字节
	out[31] = 32
	// 第 1 个槽位存放字节长度
	binary.BigEndian.PutUint64(out[56:64], uint64(len(b)))
	copy(out[64:], b)
	return out
}

// ABIDecodeAddress 从 32 字节 ABI 字的末 20 字节中解析出账户地址。
func ABIDecodeAddress(word []byte) (types.Address, error) {
	if len(word) < 32 {
		return types.Address{}, errors.New("abi word shorter than 32 bytes")
	}
	return types.AddressFromBytes(word[12:32]), nil
}

// ABIDecodeUint256 将 32 字节大端序 ABI 字解码为 *big.Int。
func ABIDecodeUint256(word []byte) (*big.Int, error) {
	if len(word) < 32 {
		return nil, errors.New("abi word shorter than 32 bytes")
	}
	return new(big.Int).SetBytes(word[:32]), nil
}

// ABIDecodeStringAt 从 ABI 参数区 args 的指定字节偏移 offsetBytes 处读取动态字符串（限制最大长度 1024 字节）。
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

// EncodeCreateTokenCalldata 将 createToken(string name, string symbol, uint8 decimals, uint256 totalSupply)
// 调用打包为带 4 字节函数选择器的完整 ABI Calldata。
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

// DecodeCreateTokenCalldata 解析 createToken(string name, string symbol, uint8 decimals, uint256 totalSupply)
// 的参数载荷（不含前 4 字节函数选择器）。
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

// EncodeERC20TransferCalldata 将 ERC-20 transfer(address to, uint256 amount) 调用编码为 ABI Calldata。
func EncodeERC20TransferCalldata(to types.Address, amount *big.Int) []byte {
	out := make([]byte, 4+64)
	copy(out[:4], SelTransfer[:])
	copy(out[4:36], ABIEncodeAddress(to))
	copy(out[36:68], ABIEncodeUint256(amount))
	return out
}

// EncodeTokenCreatedLogData 编码 TokenCreated(address indexed token, address indexed creator, string name, string symbol, uint8 decimals, uint256 totalSupply)
// 事件日志中的非索引（non-indexed）Data 字段字节。
func EncodeTokenCreatedLogData(name, symbol string, decimals uint8, totalSupply *big.Int) []byte {
	return EncodeCreateTokenCalldata(name, symbol, decimals, totalSupply)[4:]
}
