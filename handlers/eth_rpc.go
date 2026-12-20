package handlers

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

// jsonRPCRequest 表示标准 JSON-RPC 2.0 请求报文结构。
type jsonRPCRequest struct {
	JSONRPC string            `json:"jsonrpc"` // 协议版本（通常为 "2.0"）
	ID      json.RawMessage   `json:"id"`      // 请求关联 ID（原样透传回响应）
	Method  string            `json:"method"`  // 调用的以太坊 RPC 方法名
	Params  []json.RawMessage `json:"params"`  // 原始 JSON 参数数组
}

// jsonRPCError 表示 JSON-RPC 2.0 标准错误对象。
type jsonRPCError struct {
	Code    int    `json:"code"`    // 标准错误码（如 -32700 解析错误、-32601 方法不存在、-32602 参数错误）
	Message string `json:"message"` // 错误描述信息
}

// jsonRPCResponse 表示标准 JSON-RPC 2.0 响应报文结构。
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`          // 协议版本（固定 "2.0"）
	ID      json.RawMessage `json:"id"`               // 对应的请求 ID
	Result  any             `json:"result,omitempty"` // 成功时的返回值
	Error   *jsonRPCError   `json:"error,omitempty"`  // 失败时的错误对象
}

// EthRPCHandler 实现兼容以太坊生态工具（MetaMask、ethers.js、viem）的 JSON-RPC 2.0 服务端处理器。
type EthRPCHandler struct {
	service BlockService // 后端区块链服务接口
}

// NewEthRPCHandler 创建一个关联指定 BlockService 的 EthRPCHandler 实例。
func NewEthRPCHandler(service BlockService) *EthRPCHandler {
	return &EthRPCHandler{service: service}
}

// HandleRPC 处理 POST / 或 POST /rpc 的 JSON-RPC 请求（限制最大请求体 2MB），同时支持单条请求与数组批量请求。
func (h *EthRPCHandler) HandleRPC(c echo.Context) error {
	body, err := io.ReadAll(io.LimitReader(c.Request().Body, 2*1024*1024))
	if err != nil {
		return c.JSON(http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "failed to read request"},
		})
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		var reqs []jsonRPCRequest
		if err := json.Unmarshal(body, &reqs); err != nil {
			return c.JSON(http.StatusBadRequest, jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "invalid batch JSON"},
			})
		}
		resps := make([]jsonRPCResponse, len(reqs))
		for i, req := range reqs {
			resps[i] = h.dispatch(req)
		}
		return c.JSON(http.StatusOK, resps)
	}

	var req jsonRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return c.JSON(http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "invalid JSON"},
		})
	}
	return c.JSON(http.StatusOK, h.dispatch(req))
}

// dispatch 执行单条 jsonRPCRequest 并封装包含原 ID 的 jsonRPCResponse。
func (h *EthRPCHandler) dispatch(req jsonRPCRequest) jsonRPCResponse {
	resp := jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}
	if len(resp.ID) == 0 {
		resp.ID = json.RawMessage("null")
	}

	res, rpcErr := h.execMethod(req.Method, req.Params)
	if rpcErr != nil {
		resp.Error = rpcErr
		return resp
	}
	resp.Result = res
	return resp
}

// execMethod 根据以太坊 JSON-RPC 方法名分发执行具体逻辑，支持链信息、余额/Nonce/代码查询、
// Gas 估算、eth_call 只读模拟、eth_sendRawTransaction 交易广播以及区块/交易/回执/日志查询。
func (h *EthRPCHandler) execMethod(method string, params []json.RawMessage) (any, *jsonRPCError) {
	bc := h.service.Chain()

	switch method {
	case "web3_clientVersion":
		return "duanBlock/v2.0-eth-poa", nil

	case "net_version":
		return bc.ChainID().String(), nil

	case "eth_chainId":
		return toHexBig(bc.ChainID()), nil

	case "eth_syncing":
		return false, nil

	case "eth_blockNumber":
		return fmt.Sprintf("0x%x", bc.Height()), nil

	case "eth_gasPrice", "eth_maxPriorityFeePerGas":
		return "0x3b9aca00", nil // 1 Gwei

	case "eth_feeHistory":
		return map[string]any{
			"oldestBlock":   fmt.Sprintf("0x%x", bc.Height()),
			"baseFeePerGas": []string{"0x3b9aca00", "0x3b9aca00"},
			"gasUsedRatio":  []float64{0.1},
			"reward":        [][]string{{"0x3b9aca00"}},
		}, nil

	case "eth_getBalance":
		if len(params) < 1 {
			return nil, invalidParams("missing address")
		}
		addr, err := parseJSONAddress(params[0])
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		acc, _ := h.service.GetAccount(addr)
		return toHexBig(acc.BalanceBig()), nil

	case "eth_getTransactionCount":
		if len(params) < 1 {
			return nil, invalidParams("missing address")
		}
		addr, err := parseJSONAddress(params[0])
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		tag := "latest"
		if len(params) >= 2 {
			_ = json.Unmarshal(params[1], &tag)
		}
		if tag == "pending" {
			return fmt.Sprintf("0x%x", h.service.PendingNonce(addr)), nil
		}
		acc, _ := h.service.GetAccount(addr)
		return fmt.Sprintf("0x%x", acc.Nonce), nil

	case "eth_getCode":
		if len(params) < 1 {
			return nil, invalidParams("missing address")
		}
		addr, err := parseJSONAddress(params[0])
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		if addr == core.TokenFactoryAddress || bc.TokenState.IsTokenContract(addr) {
			return "0x6080604052", nil
		}
		return "0x", nil

	case "eth_estimateGas":
		if len(params) < 1 {
			return "0x5208", nil
		}
		var callObj struct {
			To   string `json:"to"`
			Data string `json:"data"`
		}
		_ = json.Unmarshal(params[0], &callObj)
		if callObj.To != "" {
			if addr, err := types.ParseAddress(callObj.To); err == nil {
				if addr == core.TokenFactoryAddress {
					return fmt.Sprintf("0x%x", uint64(150_000)), nil
				}
				if bc.TokenState.IsTokenContract(addr) {
					return fmt.Sprintf("0x%x", uint64(90_000)), nil
				}
			}
		}
		if len(callObj.Data) > 2 {
			return fmt.Sprintf("0x%x", uint64(80_000)), nil
		}
		return fmt.Sprintf("0x%x", uint64(21_000)), nil

	case "eth_call":
		if len(params) < 1 {
			return nil, invalidParams("missing call object")
		}
		var callObj struct {
			To    string `json:"to"`
			Data  string `json:"data"`
			Input string `json:"input"`
		}
		if err := json.Unmarshal(params[0], &callObj); err != nil {
			return nil, invalidParams(err.Error())
		}
		toAddr, err := types.ParseAddress(callObj.To)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		dataHex := callObj.Data
		if dataHex == "" {
			dataHex = callObj.Input
		}
		dataBytes, err := decodeHexBytes(dataHex)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		out, err := bc.TokenState.SimulateEthCall(toAddr, dataBytes)
		if err != nil {
			return nil, &jsonRPCError{Code: -32000, Message: err.Error()}
		}
		return "0x" + hex.EncodeToString(out), nil

	case "eth_sendRawTransaction":
		if len(params) < 1 {
			return nil, invalidParams("missing raw transaction hex")
		}
		var rawHex string
		if err := json.Unmarshal(params[0], &rawHex); err != nil {
			return nil, invalidParams(err.Error())
		}
		rawBytes, err := decodeHexBytes(rawHex)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		tx, err := core.DecodeRawEthTransaction(rawBytes)
		if err != nil {
			return nil, &jsonRPCError{Code: -32000, Message: err.Error()}
		}
		if err := bc.ValidateTxForPool(tx); err != nil {
			return nil, &jsonRPCError{Code: -32000, Message: err.Error()}
		}
		h.service.TxChan() <- tx
		return tx.Hash(core.TxHasher{}).Hex(), nil

	case "eth_getBlockByNumber":
		if len(params) < 1 {
			return nil, invalidParams("missing block number")
		}
		var tag string
		if err := json.Unmarshal(params[0], &tag); err != nil {
			return nil, invalidParams(err.Error())
		}
		fullTx := false
		if len(params) >= 2 {
			_ = json.Unmarshal(params[1], &fullTx)
		}
		height, err := parseBlockTag(tag, bc.Height())
		if err != nil {
			return nil, nil
		}
		b, err := bc.GetBlock(height)
		if err != nil {
			return nil, nil
		}
		return formatEthBlock(b, bc, fullTx), nil

	case "eth_getBlockByHash":
		if len(params) < 1 {
			return nil, invalidParams("missing block hash")
		}
		var hashHex string
		if err := json.Unmarshal(params[0], &hashHex); err != nil {
			return nil, invalidParams(err.Error())
		}
		bh, err := types.ParseHash(hashHex)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		fullTx := false
		if len(params) >= 2 {
			_ = json.Unmarshal(params[1], &fullTx)
		}
		b, err := bc.GetBlockByHash(bh)
		if err != nil {
			return nil, nil
		}
		return formatEthBlock(b, bc, fullTx), nil

	case "eth_getTransactionByHash":
		if len(params) < 1 {
			return nil, invalidParams("missing tx hash")
		}
		var hashHex string
		if err := json.Unmarshal(params[0], &hashHex); err != nil {
			return nil, invalidParams(err.Error())
		}
		th, err := types.ParseHash(hashHex)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		tx, err := bc.GetTxByHash(th)
		if err != nil {
			return nil, nil
		}
		rec, ok := bc.GetTxReceipt(th)
		if !ok {
			return formatEthTransaction(tx, types.Hash{}, 0, 0), nil
		}
		return formatEthTransaction(tx, rec.BlockHash, rec.BlockHeight, rec.TxIndex), nil

	case "eth_getTransactionReceipt":
		if len(params) < 1 {
			return nil, invalidParams("missing tx hash")
		}
		var hashHex string
		if err := json.Unmarshal(params[0], &hashHex); err != nil {
			return nil, invalidParams(err.Error())
		}
		th, err := types.ParseHash(hashHex)
		if err != nil {
			return nil, invalidParams(err.Error())
		}
		rec, ok := bc.GetTxReceipt(th)
		if !ok {
			return nil, nil
		}
		tx, _ := bc.GetTxByHash(th)
		txType := byte(0)
		if tx != nil {
			txType = tx.TxTypeByte
		}
		return formatEthReceipt(rec, txType), nil

	case "eth_getLogs":
		var filter struct {
			FromBlock string `json:"fromBlock"`
			ToBlock   string `json:"toBlock"`
			Address   string `json:"address"`
			Topics    []any  `json:"topics"`
		}
		if len(params) >= 1 {
			_ = json.Unmarshal(params[0], &filter)
		}
		height := bc.Height()
		var fromBlock uint32
		if height > 1000 {
			fromBlock = height - 1000
		}
		toBlock := height
		if filter.FromBlock != "" {
			if fb, err := parseBlockTag(filter.FromBlock, height); err == nil {
				fromBlock = fb
			}
		}
		if filter.ToBlock != "" {
			if tb, err := parseBlockTag(filter.ToBlock, height); err == nil {
				toBlock = tb
			}
		}
		if toBlock < fromBlock {
			return nil, invalidParams("toBlock must be >= fromBlock")
		}
		const maxLogQuerySpan uint32 = 2000
		if toBlock-fromBlock > maxLogQuerySpan {
			return nil, &jsonRPCError{
				Code:    -32005,
				Message: fmt.Sprintf("query range too large (%d blocks); maximum is %d", toBlock-fromBlock, maxLogQuerySpan),
			}
		}
		var addrPtr *types.Address
		if filter.Address != "" {
			if a, err := types.ParseAddress(filter.Address); err == nil {
				addrPtr = &a
			}
		}
		var topic0Ptr *types.Hash
		if len(filter.Topics) > 0 {
			if ts, ok := filter.Topics[0].(string); ok && ts != "" {
				if t0, err := types.ParseHash(ts); err == nil {
					topic0Ptr = &t0
				}
			}
		}
		logs := bc.GetLogs(fromBlock, toBlock, addrPtr, topic0Ptr)
		out := make([]map[string]any, 0, len(logs))
		for _, lg := range logs {
			out = append(out, formatEthLog(lg))
		}
		return out, nil

	default:
		return nil, &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method %s not found", method)}
	}
}

// invalidParams 构造错误码为 -32602 的标准 JSON-RPC 参数无效错误对象。
func invalidParams(msg string) *jsonRPCError {
	return &jsonRPCError{Code: -32602, Message: msg}
}

// toHexBig 将 *big.Int 格式化为带 "0x" 前缀、无多余前导零的以太坊十六进制数量字符串。
func toHexBig(v *big.Int) string {
	if v == nil || v.Sign() == 0 {
		return "0x0"
	}
	return "0x" + v.Text(16)
}

// parseJSONAddress 从 JSON-RPC 原始参数中解析并校验 20 字节以太坊地址。
func parseJSONAddress(raw json.RawMessage) (types.Address, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return types.Address{}, err
	}
	return types.ParseAddress(s)
}

// decodeHexBytes 解码带可选 0x 前缀的十六进制字符串（奇数长度时自动左侧补 0）。
func decodeHexBytes(s string) ([]byte, error) {
	cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "0x"), "0X")
	if len(cleaned)%2 == 1 {
		cleaned = "0" + cleaned
	}
	if cleaned == "" {
		return nil, nil
	}
	return hex.DecodeString(cleaned)
}

// parseBlockTag 解析以太坊区块标签（latest/pending/safe/finalized/earliest 或十六进制高度）为具体区块高度。
func parseBlockTag(tag string, latest uint32) (uint32, error) {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "latest", "pending", "safe", "finalized", "":
		return latest, nil
	case "earliest":
		return 0, nil
	default:
		cleaned := strings.TrimPrefix(strings.TrimPrefix(tag, "0x"), "0X")
		v, err := strconv.ParseUint(cleaned, 16, 32)
		if err != nil {
			return 0, err
		}
		return uint32(v), nil
	}
}

// formatEthBlock 将内部 core.Block 转换为以太坊 JSON-RPC eth_getBlockByNumber/ByHash 兼容格式（支持 fullTx 开关）。
func formatEthBlock(b *core.Block, bc *core.BlockChain, fullTx bool) map[string]any {
	blockHash := b.HashBlock(core.BlockHasher{})
	var gasUsed uint64
	txEntries := make([]any, 0, len(b.Transactions))
	for i, tx := range b.Transactions {
		txHash := tx.Hash(core.TxHasher{})
		if rec, ok := bc.GetTxReceipt(txHash); ok {
			gasUsed += rec.GasUsed
		}
		if fullTx {
			txEntries = append(txEntries, formatEthTransaction(tx, blockHash, b.Height, uint32(i)))
		} else {
			txEntries = append(txEntries, txHash.Hex())
		}
	}

	emptyBloom := "0x" + strings.Repeat("00", 256)
	tsSec := b.Timestamp / 1e9
	if tsSec < 0 {
		tsSec = 0
	}

	stateRoot := b.DataHash.Hex()
	receiptsRoot := b.DataHash.Hex()
	if b.Header.Version >= 2 {
		stateRoot = b.StateRoot.Hex()
		receiptsRoot = b.ReceiptsRoot.Hex()
	}

	return map[string]any{
		"number":           fmt.Sprintf("0x%x", b.Height),
		"hash":             blockHash.Hex(),
		"parentHash":       b.PrevBlockHash.Hex(),
		"nonce":            "0x0000000000000000",
		"sha3Uncles":       "0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347",
		"logsBloom":        emptyBloom,
		"transactionsRoot": b.DataHash.Hex(),
		"stateRoot":        stateRoot,
		"receiptsRoot":     receiptsRoot,
		"miner":            b.Validator.Address().Hex(),
		"difficulty":       "0x1",
		"totalDifficulty":  fmt.Sprintf("0x%x", b.Height+1),
		"extraData":        "0x",
		"size":             "0x100",
		"gasLimit":         "0x1c9c380",
		"gasUsed":          fmt.Sprintf("0x%x", gasUsed),
		"timestamp":        fmt.Sprintf("0x%x", tsSec),
		"transactions":     txEntries,
		"uncles":           []any{},
		"baseFeePerGas":    "0x3b9aca00",
	}
}

// formatEthTransaction 将内部 core.Transaction 转换为以太坊标准交易 JSON-RPC 对象。
func formatEthTransaction(tx *core.Transaction, blockHash types.Hash, blockNum uint32, txIndex uint32) map[string]any {
	var toVal any = nil
	if tx.To != nil {
		toVal = tx.To.Hex()
	}
	var bHash any = nil
	var bNum any = nil
	var tIdx any = nil
	if !blockHash.IsZero() {
		bHash = blockHash.Hex()
		bNum = fmt.Sprintf("0x%x", blockNum)
		tIdx = fmt.Sprintf("0x%x", txIndex)
	}
	return map[string]any{
		"hash":             tx.Hash(core.TxHasher{}).Hex(),
		"nonce":            fmt.Sprintf("0x%x", tx.Nonce),
		"blockHash":        bHash,
		"blockNumber":      bNum,
		"transactionIndex": tIdx,
		"from":             tx.From().Hex(),
		"to":               toVal,
		"value":            toHexBig(tx.ValueBig()),
		"gasPrice":         toHexBig(tx.EffectiveGasPrice(big.NewInt(1_000_000_000))),
		"gas":              fmt.Sprintf("0x%x", tx.GasLimit),
		"input":            "0x" + hex.EncodeToString(tx.Data),
		"v":                toHexBig(tx.V),
		"r":                toHexBig(tx.R),
		"s":                toHexBig(tx.S),
		"type":             fmt.Sprintf("0x%x", tx.TxTypeByte),
		"chainId":          toHexBig(tx.ChainID),
	}
}

// formatEthReceipt 将内部 core.TxReceipt 转换为以太坊标准交易回执 JSON-RPC 对象。
func formatEthReceipt(rec *core.TxReceipt, txType byte) map[string]any {
	status := "0x0"
	if rec.Success {
		status = "0x1"
	}
	var toVal any = nil
	if rec.To != nil {
		toVal = rec.To.Hex()
	}
	var contractAddr any = nil
	if rec.ContractAddress != nil {
		contractAddr = rec.ContractAddress.Hex()
	}
	logs := make([]map[string]any, 0, len(rec.Logs))
	for _, lg := range rec.Logs {
		logs = append(logs, formatEthLog(lg))
	}
	return map[string]any{
		"transactionHash":   rec.TxHash.Hex(),
		"transactionIndex":  fmt.Sprintf("0x%x", rec.TxIndex),
		"blockHash":         rec.BlockHash.Hex(),
		"blockNumber":       fmt.Sprintf("0x%x", rec.BlockHeight),
		"from":              rec.From.Hex(),
		"to":                toVal,
		"cumulativeGasUsed": fmt.Sprintf("0x%x", rec.GasUsed),
		"gasUsed":           fmt.Sprintf("0x%x", rec.GasUsed),
		"effectiveGasPrice": toHexBig(rec.EffectiveGas),
		"contractAddress":   contractAddr,
		"logs":              logs,
		"logsBloom":         "0x" + strings.Repeat("00", 256),
		"status":            status,
		"type":              fmt.Sprintf("0x%x", txType),
	}
}

// formatEthLog 将内部 core.EthLog 转换为以太坊标准事件日志 JSON-RPC 对象。
func formatEthLog(lg core.EthLog) map[string]any {
	topics := make([]string, len(lg.Topics))
	for i, t := range lg.Topics {
		topics[i] = t.Hex()
	}
	return map[string]any{
		"address":          lg.Address.Hex(),
		"topics":           topics,
		"data":             "0x" + hex.EncodeToString(lg.Data),
		"blockNumber":      fmt.Sprintf("0x%x", lg.BlockHeight),
		"transactionHash":  lg.TxHash.Hex(),
		"transactionIndex": fmt.Sprintf("0x%x", lg.TxIndex),
		"blockHash":        lg.BlockHash.Hex(),
		"logIndex":         fmt.Sprintf("0x%x", lg.LogIndex),
		"removed":          false,
	}
}
