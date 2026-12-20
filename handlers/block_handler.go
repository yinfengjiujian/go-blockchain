// Package handlers 实现区块链节点的所有 HTTP REST 控制器与以太坊 JSON-RPC 2.0 协议处理器。
package handlers

import (
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

// TxResponse 表示 HTTP 区块响应中内嵌的交易数量及哈希列表摘要。
type TxResponse struct {
	TxCount uint     // 区块内交易总数
	Hashes  []string // 区块内所有交易的十六进制哈希列表
}

// BlockTxSummary 表示区块列表中每笔交易的精简展示结构。
type BlockTxSummary struct {
	Hash    string `json:"hash"`    // 交易哈希
	From    string `json:"from"`    // 发送方地址
	To      string `json:"to"`      // 接收方或合约地址
	Kind    string `json:"kind"`    // 交易类型分类
	Summary string `json:"summary"` // 可读业务摘要
	Success bool   `json:"success"` // 是否执行成功
}

// Block 表示面向浏览器 REST API 返回的区块 JSON 视图结构体。
type Block struct {
	Hash          string           // 当前区块哈希
	Version       uint32           // 区块协议版本
	DataHash      string           // 交易集摘要 DataHash
	PrevBlockHash string           // 父区块哈希
	Timestamp     int64            // 区块时间戳（纳秒）
	Height        uint32           // 区块高度
	Validator     string           // 出块验证者地址
	Signature     string           // 验证者签名字符串
	TxResponse    TxResponse       // 交易数量与哈希列表
	Transactions  []BlockTxSummary `json:"transactions"` // 交易摘要列表
}

// NodeStatus 表示 /status 接口返回的节点与链配置实时状态快照。
type NodeStatus struct {
	NodeID         string   `json:"nodeId"`                  // 节点标识 ID
	ChainID        uint64   `json:"chainId"`                 // 链 ID
	ChainName      string   `json:"chainName"`               // 链显示名称
	NativeSymbol   string   `json:"nativeSymbol"`            // 原生代币符号（DUAN）
	Height         uint32   `json:"height"`                  // 当前最新区块高度
	LatestHash     string   `json:"latestHash"`              // 最新区块哈希
	Validators     []string `json:"validators"`              // PoA 验证者地址列表
	TokenFactory   string   `json:"tokenFactory"`            // 系统代币工厂合约地址
	TokenCount     int      `json:"tokenCount"`              // 链上已发行 ERC-20 代币数量
	MinGasPriceWei string   `json:"minGasPriceWei"`          // 最低 Gas 单价（Wei）
	TokenCreateFee string   `json:"tokenCreateFee"`          // 发币手续费可读字符串
	FaucetAddr     string   `json:"faucetAddress,omitempty"` // 水龙头账户地址（开启时存在）
	DataDir        string   `json:"dataDir"`                 // 节点数据存储路径
}

// TokenBalanceView 表示账户名下单个 ERC-20 代币余额的展示视图。
type TokenBalanceView struct {
	Address          string `json:"address"`          // 代币合约地址
	Name             string `json:"name"`             // 代币名称
	Symbol           string `json:"symbol"`           // 代币简称
	Decimals         uint8  `json:"decimals"`         // 小数精度
	BalanceRaw       string `json:"balanceRaw"`       // 最小单位原始整数余额字符串
	BalanceFormatted string `json:"balanceFormatted"` // 格式化后的小数余额字符串
}

// AccountResponse 表示 /account/:address 接口返回的账户原生余额、Nonce 及持仓代币列表。
type AccountResponse struct {
	Address          string             `json:"address"`          // 查询的账户地址
	BalanceWei       string             `json:"balanceWei"`       // 原生币余额（Wei）
	BalanceFormatted string             `json:"balanceFormatted"` // 原生币可读余额（DUAN）
	Nonce            uint64             `json:"nonce"`            // 当前账户 Nonce
	Tokens           []TokenBalanceView `json:"tokens"`           // 持有的非零余额 ERC-20 代币清单
}

// TxDetailResponse 表示 /tx/:hash 与地址交易历史接口返回的完整交易详情与执行回执。
type TxDetailResponse struct {
	Hash            string            `json:"hash"`                      // 交易哈希
	Kind            string            `json:"kind"`                      // 交易分类
	Summary         string            `json:"summary"`                   // 可读执行摘要
	From            string            `json:"from"`                      // 发送方地址
	To              string            `json:"to"`                        // 接收方地址
	ValueWei        string            `json:"valueWei"`                  // 转账原生金额（Wei）
	ValueFormatted  string            `json:"valueFormatted"`            // 格式化原生金额
	Nonce           uint64            `json:"nonce"`                     // 交易 Nonce
	GasLimit        uint64            `json:"gasLimit"`                  // Gas 上限
	GasUsed         uint64            `json:"gasUsed"`                   // 实际消耗 Gas
	GasPrice        string            `json:"gasPrice"`                  // 生效 Gas 单价（Wei）
	BlockHeight     uint32            `json:"blockHeight"`               // 所在区块高度
	BlockHash       string            `json:"blockHash"`                 // 所在区块哈希
	Timestamp       int64             `json:"timestamp"`                 // 所在区块时间戳
	Success         bool              `json:"success"`                   // 是否执行成功
	Error           string            `json:"error,omitempty"`           // 失败原因（若有）
	ContractAddress string            `json:"contractAddress,omitempty"` // 新建合约地址（若有）
	InputHex        string            `json:"inputHex"`                  // 十六进制 Calldata
	IsDemo          bool              `json:"isDemo,omitempty"`          // 是否为演示 Bot 发起的交易
	Logs            []map[string]any  `json:"logs"`                      // 以太坊风格事件日志列表
	Transaction     *core.Transaction `json:"transaction,omitempty"`     // 原始交易对象
	Receipt         *core.TxReceipt   `json:"receipt,omitempty"`         // 原始回执对象
}

// TokenView 表示 /tokens 与 /token/:address 接口返回的 ERC-20 代币详细信息视图。
type TokenView struct {
	Address              string `json:"address"`              // 代币合约地址
	Creator              string `json:"creator"`              // 创建者地址
	Name                 string `json:"name"`                 // 代币名称
	Symbol               string `json:"symbol"`               // 代币符号
	Decimals             uint8  `json:"decimals"`             // 小数位数
	TotalSupplyRaw       string `json:"totalSupplyRaw"`       // 总供应量（原始整数）
	TotalSupplyFormatted string `json:"totalSupplyFormatted"` // 格式化总供应量
	CreatedAt            uint32 `json:"createdAt"`            // 创建区块高度
	TxHash               string `json:"txHash"`               // 创建交易哈希
}

// APIError 表示 REST 接口错误时的标准 JSON 返回体。
type APIError struct {
	Error string `json:"error"` // 错误描述信息
}

// BlockService 定义 HTTP/RPC/浏览器处理器所需的后端区块链服务抽象接口，
// 解耦 handlers 包与具体节点实现（api.ServiceAPI）。
type BlockService interface {
	Chain() *core.BlockChain
	GetBlock(height uint32) (*core.Block, error)
	GetBlockByHash(hash types.Hash) (*core.Block, error)
	GetTxByHash(hash types.Hash) (*core.Transaction, error)
	GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool)
	GetAccount(addr types.Address) (core.Account, bool)
	PendingNonce(addr types.Address) uint64
	GetCollection(hash types.Hash) (*core.StoredCollection, bool)
	GetMint(hash types.Hash) (*core.MintTx, bool)
	GetStatus() NodeStatus
	SendFaucet(to types.Address) (types.Hash, string, error)
	TxChan() chan *core.Transaction
	WebHTML() string
}

// BlockHandler 处理区块浏览器 REST API、前端页面渲染以及带多级防刷限流的水龙头领水请求。
type BlockHandler struct {
	service           BlockService                // 后端区块链服务接口
	faucetMu          sync.Mutex                  // 保护水龙头频控状态表的互斥锁
	faucetLast        map[types.Address]time.Time // 每个目标地址最近一次领水时间（10 分钟冷却）
	faucetIPLast      map[string]time.Time        // 每个客户端 IP 最近一次领水时间（60 秒冷却）
	faucetIPHour      map[string][]time.Time      // 每个 IP 过去 1 小时内的领水时间戳窗口（限 5 次/小时）
	faucetGlobal      []time.Time                 // 全局过去 1 分钟内的领水时间戳窗口（限 20 次/分钟）
	faucetLastCleanup time.Time                   // 上次清理过期水龙头限流记录的时间戳
	recentMu          sync.Mutex                  // 保护最近交易缓存的互斥锁
	recentCachedAt    time.Time                   // 最近交易缓存更新时间
	recentCachedItems []TxDetailResponse          // 缓存的最近交易列表（避免首页轮询重复扫描索引）
}

// NewBlockHandler 创建一个关联指定 BlockService 的 BlockHandler 实例。
func NewBlockHandler(service BlockService) *BlockHandler {
	return &BlockHandler{
		service:           service,
		faucetLast:        make(map[types.Address]time.Time),
		faucetIPLast:      make(map[string]time.Time),
		faucetIPHour:      make(map[string][]time.Time),
		faucetLastCleanup: time.Now(),
	}
}

// pruneFaucetLimitsLocked 清理已过期的地址/IP 领水冷却与小时窗口记录，防止长期运行内存缓慢增长（调用方需持有 faucetMu）。
func (bh *BlockHandler) pruneFaucetLimitsLocked(now time.Time) {
	if now.Sub(bh.faucetLastCleanup) < time.Minute && len(bh.faucetLast) <= 256 && len(bh.faucetIPLast) <= 256 {
		return
	}
	for addr, ts := range bh.faucetLast {
		if now.Sub(ts) >= 10*time.Minute {
			delete(bh.faucetLast, addr)
		}
	}
	for ip, ts := range bh.faucetIPLast {
		if now.Sub(ts) >= 60*time.Second {
			delete(bh.faucetIPLast, ip)
		}
	}
	for ip, list := range bh.faucetIPHour {
		kept := list[:0]
		for _, ts := range list {
			if now.Sub(ts) < time.Hour {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(bh.faucetIPHour, ip)
		} else {
			bh.faucetIPHour[ip] = kept
		}
	}
	bh.faucetLastCleanup = now
}

// HandleWebUI 处理 GET / 请求，返回内嵌区块浏览器与钱包交互 HTML 页面。
func (bh *BlockHandler) HandleWebUI(context echo.Context) error {
	return context.HTML(http.StatusOK, bh.service.WebHTML())
}

// HandleGetStatus 处理 GET /status 请求，返回节点状态与链参数摘要。
func (bh *BlockHandler) HandleGetStatus(context echo.Context) error {
	return context.JSON(http.StatusOK, bh.service.GetStatus())
}

// HandleGetBlocks 处理 GET /blocks 请求，支持 limit 与 offset 分页参数按高度倒序返回最近区块列表。
func (bh *BlockHandler) HandleGetBlocks(context echo.Context) error {
	limit := 20
	if lStr := context.QueryParam("limit"); lStr != "" {
		if v, err := strconv.Atoi(lStr); err == nil && v > 0 && v <= 100 {
			limit = v
		}
	}
	offset := 0
	if oStr := context.QueryParam("offset"); oStr != "" {
		if v, err := strconv.Atoi(oStr); err == nil && v >= 0 {
			offset = v
		}
	}

	bc := bh.service.Chain()
	top := int(bc.Height())
	start := top - offset
	if start < 0 {
		return context.JSON(http.StatusOK, []Block{})
	}
	out := make([]Block, 0, limit)
	for h := start; h >= 0 && len(out) < limit; h-- {
		b, err := bc.GetBlock(uint32(h))
		if err != nil {
			continue
		}
		out = append(out, intoJSONBlock(b, bc))
	}
	return context.JSON(http.StatusOK, out)
}

// HandleGetBlock 处理 GET /block/:hashorid 请求，同时支持按十进制区块高度或 32 字节十六进制哈希查询区块详情。
func (bh *BlockHandler) HandleGetBlock(context echo.Context) error {
	hashOrId := context.Param("hashorid")
	bc := bh.service.Chain()

	if height, err := strconv.Atoi(hashOrId); err == nil {
		if height < 0 {
			return context.JSON(http.StatusBadRequest, APIError{Error: "invalid negative height"})
		}
		block, err := bh.service.GetBlock(uint32(height))
		if err != nil {
			return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
		}
		return context.JSON(http.StatusOK, intoJSONBlock(block, bc))
	}

	h, err := types.ParseHash(hashOrId)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	block, err := bh.service.GetBlockByHash(h)
	if err != nil {
		return context.JSON(http.StatusNotFound, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusOK, intoJSONBlock(block, bc))
}

// intoJSONBlock 将核心 core.Block 与其内部每笔交易的执行回执摘要转换为面向 HTTP 接口的 Block 视图结构。
func intoJSONBlock(block *core.Block, bc *core.BlockChain) Block {
	txResponse := TxResponse{
		TxCount: uint(len(block.Transactions)),
		Hashes:  make([]string, len(block.Transactions)),
	}
	summaries := make([]BlockTxSummary, len(block.Transactions))

	for i, tx := range block.Transactions {
		txHash := tx.Hash(core.TxHasher{})
		txResponse.Hashes[i] = txHash.Hex()
		toStr := ""
		if tx.To != nil {
			toStr = tx.To.Hex()
		}
		rec, hasRec := bc.GetTxReceipt(txHash)
		kind := "tx"
		summary := ""
		success := true
		if hasRec {
			kind = rec.Kind
			summary = rec.Summary
			success = rec.Success
		}
		summaries[i] = BlockTxSummary{
			Hash:    txHash.Hex(),
			From:    tx.From().Hex(),
			To:      toStr,
			Kind:    kind,
			Summary: summary,
			Success: success,
		}
	}

	sigStr := ""
	if block.Signature != nil {
		sigStr = block.Signature.String()
	}

	return Block{
		Hash:          block.HashBlock(core.BlockHasher{}).Hex(),
		Version:       block.Header.Version,
		Height:        block.Header.Height,
		DataHash:      block.DataHash.Hex(),
		PrevBlockHash: block.PrevBlockHash.Hex(),
		Timestamp:     block.Header.Timestamp,
		Validator:     block.Validator.Address().Hex(),
		Signature:     sigStr,
		TxResponse:    txResponse,
		Transactions:  summaries,
	}
}

// HandleGetTx 处理 GET /tx/:hash 请求，查询单笔交易的详细信息、执行回执与事件日志。
func (bh *BlockHandler) HandleGetTx(context echo.Context) error {
	h, err := types.ParseHash(context.Param("hash"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	tx, err := bh.service.GetTxByHash(h)
	if err != nil {
		return context.JSON(http.StatusNotFound, APIError{Error: err.Error()})
	}
	rec, _ := bh.service.GetTxReceipt(h)
	return context.JSON(http.StatusOK, bh.buildTxDetail(tx, rec))
}

// buildTxDetail 将 core.Transaction 与可选的 core.TxReceipt 组装为完整的 TxDetailResponse 响应对象。
func (bh *BlockHandler) buildTxDetail(tx *core.Transaction, rec *core.TxReceipt) TxDetailResponse {
	txHash := tx.Hash(core.TxHasher{})
	toStr := ""
	if tx.To != nil {
		toStr = tx.To.Hex()
	}
	detail := TxDetailResponse{
		Hash:           txHash.Hex(),
		Kind:           "native_transfer",
		From:           tx.From().Hex(),
		To:             toStr,
		ValueWei:       tx.ValueBig().String(),
		ValueFormatted: formatWei(tx.ValueBig(), 18),
		Nonce:          tx.Nonce,
		GasLimit:       tx.GasLimit,
		GasPrice:       tx.EffectiveGasPrice(big.NewInt(1_000_000_000)).String(),
		InputHex:       "0x" + hex.EncodeToString(tx.Data),
		Logs:           []map[string]any{},
		Transaction:    tx,
		Receipt:        rec,
	}
	if rec != nil {
		detail.Kind = rec.Kind
		detail.Summary = rec.Summary
		detail.GasUsed = rec.GasUsed
		detail.BlockHeight = rec.BlockHeight
		detail.BlockHash = rec.BlockHash.Hex()
		detail.Success = rec.Success
		detail.Error = rec.Error
		if rec.ContractAddress != nil {
			detail.ContractAddress = rec.ContractAddress.Hex()
		}
		if b, err := bh.service.GetBlock(rec.BlockHeight); err == nil {
			detail.Timestamp = b.Timestamp
		}
		for _, lg := range rec.Logs {
			detail.Logs = append(detail.Logs, formatEthLog(lg))
		}
	}
	return detail
}

// HandleGetAccount 处理 GET /account/:address 请求，返回账户原生 DUAN 余额、Nonce 与持有的 ERC-20 代币余额列表。
func (bh *BlockHandler) HandleGetAccount(context echo.Context) error {
	addr, err := types.ParseAddress(context.Param("address"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	acc, _ := bh.service.GetAccount(addr)
	bc := bh.service.Chain()
	tokBalances := bc.TokenState.BalancesForOwner(addr)
	tokens := make([]TokenBalanceView, 0, len(tokBalances))
	for _, tb := range tokBalances {
		tokens = append(tokens, TokenBalanceView{
			Address:          tb.Token.Address.Hex(),
			Name:             tb.Token.Name,
			Symbol:           tb.Token.Symbol,
			Decimals:         tb.Token.Decimals,
			BalanceRaw:       tb.Balance.String(),
			BalanceFormatted: formatWei(tb.Balance, tb.Token.Decimals),
		})
	}
	return context.JSON(http.StatusOK, AccountResponse{
		Address:          addr.Hex(),
		BalanceWei:       acc.BalanceBig().String(),
		BalanceFormatted: formatWei(acc.BalanceBig(), 18),
		Nonce:            acc.Nonce,
		Tokens:           tokens,
	})
}

// HandleGetAddressTxs 处理 GET /address/:address/txs 请求，按倒序返回指定地址最近参与的最多 50 笔交易详情。
func (bh *BlockHandler) HandleGetAddressTxs(context echo.Context) error {
	addr, err := types.ParseAddress(context.Param("address"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	bc := bh.service.Chain()
	hashes := bc.GetAddressTxHashes(addr)
	out := make([]TxDetailResponse, 0, len(hashes))
	for i := len(hashes) - 1; i >= 0 && len(out) < 50; i-- {
		tx, err := bc.GetTxByHash(hashes[i])
		if err != nil {
			continue
		}
		rec, _ := bc.GetTxReceipt(hashes[i])
		out = append(out, bh.buildTxDetail(tx, rec))
	}
	return context.JSON(http.StatusOK, out)
}

// loadDemoAddresses 从环境变量 DUANBLOCK_DEMO_ADDRESSES 读取逗号分隔的演示 Bot 地址集合，
// 用于在 /stats/users 中将演示钱包与真实朋友钱包区分开来。
func loadDemoAddresses() map[types.Address]bool {
	out := make(map[types.Address]bool)
	raw := strings.TrimSpace(os.Getenv("DUANBLOCK_DEMO_ADDRESSES"))
	if raw == "" {
		return out
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if addr, err := types.ParseAddress(part); err == nil {
			out[addr] = true
		}
	}
	return out
}

// collectKnownAddresses 收集当前链上所有出现过的唯一地址（原生余额账户、代币创建者、ERC-20 持币地址）。
func (bh *BlockHandler) collectKnownAddresses(bc *core.BlockChain) []types.Address {
	addrSet := make(map[types.Address]struct{})
	bc.AccountState.WithReadLock(func(accounts map[types.Address]*core.Account) {
		for addr := range accounts {
			if !addr.IsZero() {
				addrSet[addr] = struct{}{}
			}
		}
	})
	for _, t := range bc.TokenState.ListTokens() {
		if !t.Creator.IsZero() {
			addrSet[t.Creator] = struct{}{}
		}
		if !t.Address.IsZero() {
			addrSet[t.Address] = struct{}{}
		}
	}
	for _, owner := range bc.TokenState.AllOwners() {
		if !owner.IsZero() {
			addrSet[owner] = struct{}{}
		}
	}
	out := make([]types.Address, 0, len(addrSet))
	for a := range addrSet {
		out = append(out, a)
	}
	return out
}

// HandleGetRecentTxs 处理 GET /txs/recent 请求，返回全链最近上链的交易列表（默认 limit=15、最多 50 条）。
// 默认通过 maxDemo=3 限制最多展示 3 笔最新 DEMO 交易，其余位置优先保留真实交易，防止演示流量覆盖真实朋友活动。
func (bh *BlockHandler) HandleGetRecentTxs(context echo.Context) error {
	limit := 15
	if lStr := context.QueryParam("limit"); lStr != "" {
		if v, err := strconv.Atoi(lStr); err == nil && v > 0 && v <= 50 {
			limit = v
		}
	}
	maxDemo := 3
	if dStr := context.QueryParam("maxDemo"); dStr != "" {
		if v, err := strconv.Atoi(dStr); err == nil && v >= 0 && v <= 50 {
			maxDemo = v
		}
	}

	filterRecent := func(all []TxDetailResponse) []TxDetailResponse {
		out := make([]TxDetailResponse, 0, limit)
		demoCount := 0
		for _, item := range all {
			if item.IsDemo {
				if demoCount >= maxDemo {
					continue
				}
				demoCount++
			}
			out = append(out, item)
			if len(out) >= limit {
				break
			}
		}
		return out
	}

	now := time.Now()
	bh.recentMu.Lock()
	if now.Sub(bh.recentCachedAt) < 3*time.Second && bh.recentCachedItems != nil {
		cached := bh.recentCachedItems
		bh.recentMu.Unlock()
		return context.JSON(http.StatusOK, filterRecent(cached))
	}
	bh.recentMu.Unlock()

	bc := bh.service.Chain()
	demoSet := loadDemoAddresses()
	addrs := bh.collectKnownAddresses(bc)

	seen := make(map[types.Hash]struct{})
	type txOrder struct {
		hash   types.Hash
		height uint32
		index  uint32
		isDemo bool
	}
	realOrdered := make([]txOrder, 0, 64)
	demoOrdered := make([]txOrder, 0, 16)
	for _, addr := range addrs {
		hashes := bc.GetAddressTxHashes(addr)
		start := 0
		if len(hashes) > 60 {
			start = len(hashes) - 60
		}
		for _, h := range hashes[start:] {
			if _, dup := seen[h]; dup {
				continue
			}
			seen[h] = struct{}{}
			rec, ok := bh.service.GetTxReceipt(h)
			if !ok || rec == nil {
				continue
			}
			entry := txOrder{hash: h, height: rec.BlockHeight, index: rec.TxIndex, isDemo: demoSet[rec.From]}
			if entry.isDemo {
				demoOrdered = append(demoOrdered, entry)
			} else {
				realOrdered = append(realOrdered, entry)
			}
		}
	}

	sortDesc := func(list []txOrder) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].height != list[j].height {
				return list[i].height > list[j].height
			}
			return list[i].index > list[j].index
		})
	}
	sortDesc(realOrdered)
	sortDesc(demoOrdered)
	if len(realOrdered) > 50 {
		realOrdered = realOrdered[:50]
	}
	if len(demoOrdered) > 50 {
		demoOrdered = demoOrdered[:50]
	}

	// 分开截断后再合并排序，确保即使 DEMO 交易量再大也永远不会把真实交易挤出缓存
	merged := make([]txOrder, 0, len(realOrdered)+len(demoOrdered))
	merged = append(merged, realOrdered...)
	merged = append(merged, demoOrdered...)
	sortDesc(merged)

	items := make([]TxDetailResponse, 0, len(merged))
	for _, entry := range merged {
		tx, err := bh.service.GetTxByHash(entry.hash)
		if err != nil {
			continue
		}
		rec, _ := bh.service.GetTxReceipt(entry.hash)
		detail := bh.buildTxDetail(tx, rec)
		if entry.isDemo {
			detail.IsDemo = true
		}
		items = append(items, detail)
	}

	bh.recentMu.Lock()
	bh.recentCachedItems = items
	bh.recentCachedAt = now
	bh.recentMu.Unlock()

	return context.JSON(http.StatusOK, filterRecent(items))
}

// UserStatsItem 表示单个地址的链上使用摘要（用于 GET /stats/users 零额外磁盘占用查询）。
type UserStatsItem struct {
	Address          string            `json:"address"`                 // 钱包地址
	IsSystem         bool              `json:"isSystem,omitempty"`      // 是否为系统或演示 Bot 地址
	IsDemo           bool              `json:"isDemo,omitempty"`        // 是否为演示 Bot 地址
	BalanceFormatted string            `json:"balanceFormatted"`        // 原生 DUAN 余额（格式化字符串）
	Nonce            uint64            `json:"nonce"`                   // 已发送并上链的交易数
	TxCount          int               `json:"txCount"`                 // 参与过的链上交易总数（含收发）
	FaucetClaims     int               `json:"faucetClaims"`            // 从水龙头领取次数
	FirstHeight      uint32            `json:"firstHeight,omitempty"`   // 首次活跃区块高度
	LastHeight       uint32            `json:"lastHeight,omitempty"`    // 最近活跃区块高度
	FirstTime        string            `json:"firstTime,omitempty"`     // 首次活跃时间（RFC3339）
	LastTime         string            `json:"lastTime,omitempty"`      // 最近活跃时间（RFC3339）
	TokensCreated    []string          `json:"tokensCreated,omitempty"` // 创建过的 ERC-20 代币符号列表
	TokenBalances    map[string]string `json:"tokenBalances,omitempty"` // 持有的非零 ERC-20 代币余额（symbol -> formatted）
}

// HandleGetUserStats 处理 GET /stats/users 请求，直接从 AccountState、TokenState 与 chain.db 索引实时聚合所有链上使用过的朋友地址，
// 零额外磁盘日志占用且不受 /address/:addr/txs 的 50 笔截断限制。
func (bh *BlockHandler) HandleGetUserStats(context echo.Context) error {
	limit := 200
	if lStr := context.QueryParam("limit"); lStr != "" {
		if v, err := strconv.Atoi(lStr); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}
	includeSystem := context.QueryParam("includeSystem") == "true"

	bc := bh.service.Chain()
	status := bh.service.GetStatus()

	var faucetAddr types.Address
	hasFaucet := false
	if status.FaucetAddr != "" {
		if a, err := types.ParseAddress(status.FaucetAddr); err == nil {
			faucetAddr = a
			hasFaucet = true
		}
	}

	demoSet := loadDemoAddresses()
	systemSet := map[types.Address]bool{
		core.TokenFactoryAddress: true,
	}
	for da := range demoSet {
		systemSet[da] = true
	}
	if hasFaucet {
		systemSet[faucetAddr] = true
	}
	for _, vs := range status.Validators {
		if va, err := types.ParseAddress(vs); err == nil {
			systemSet[va] = true
		}
	}

	tokens := bc.TokenState.ListTokens()
	createdBy := make(map[types.Address][]string)
	for _, t := range tokens {
		systemSet[t.Address] = true
		if !t.Creator.IsZero() {
			createdBy[t.Creator] = append(createdBy[t.Creator], fmt.Sprintf("%s (%s)", t.Name, t.Symbol))
		}
	}

	// 收集所有出现过的唯一地址（原生余额账户、代币创建者、ERC-20 持币地址）
	addrSet := make(map[types.Address]struct{})
	bc.AccountState.WithReadLock(func(accounts map[types.Address]*core.Account) {
		for addr := range accounts {
			if !addr.IsZero() {
				addrSet[addr] = struct{}{}
			}
		}
	})
	for creator := range createdBy {
		addrSet[creator] = struct{}{}
	}
	for _, owner := range bc.TokenState.AllOwners() {
		addrSet[owner] = struct{}{}
	}

	totalUsers := 0
	candidates := make([]types.Address, 0, len(addrSet))
	for addr := range addrSet {
		isSys := systemSet[addr]
		if !isSys {
			totalUsers++
		}
		if includeSystem || !isSys {
			candidates = append(candidates, addr)
		}
	}

	// 按地址字典序预排序，保证截断上限下的结果稳定可重复
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Hex() < candidates[j].Hex()
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	items := make([]UserStatsItem, 0, len(candidates))
	for _, addr := range candidates {
		acc, _ := bh.service.GetAccount(addr)
		hashes := bc.GetAddressTxHashes(addr)
		item := UserStatsItem{
			Address:          addr.Hex(),
			IsSystem:         systemSet[addr],
			IsDemo:           demoSet[addr],
			BalanceFormatted: formatWei(acc.BalanceBig(), 18),
			Nonce:            acc.Nonce,
			TxCount:          len(hashes),
			TokensCreated:    createdBy[addr],
		}

		if len(hashes) > 0 {
			if firstRec, ok := bh.service.GetTxReceipt(hashes[0]); ok && firstRec != nil {
				item.FirstHeight = firstRec.BlockHeight
				if b, err := bh.service.GetBlock(firstRec.BlockHeight); err == nil {
					item.FirstTime = time.Unix(0, b.Timestamp).UTC().Format(time.RFC3339)
				}
			}
			if lastRec, ok := bh.service.GetTxReceipt(hashes[len(hashes)-1]); ok && lastRec != nil {
				item.LastHeight = lastRec.BlockHeight
				if b, err := bh.service.GetBlock(lastRec.BlockHeight); err == nil {
					item.LastTime = time.Unix(0, b.Timestamp).UTC().Format(time.RFC3339)
				}
			}
			if hasFaucet && addr != faucetAddr && len(hashes) <= 200 {
				for _, th := range hashes {
					if rec, ok := bh.service.GetTxReceipt(th); ok && rec != nil && rec.From == faucetAddr {
						item.FaucetClaims++
					}
				}
			}
		}

		tokBals := bc.TokenState.BalancesForOwner(addr)
		if len(tokBals) > 0 {
			tbMap := make(map[string]string, len(tokBals))
			for _, tb := range tokBals {
				if tb.Balance != nil && tb.Balance.Sign() > 0 {
					tbMap[tb.Token.Symbol] = formatWei(tb.Balance, tb.Token.Decimals)
				}
			}
			if len(tbMap) > 0 {
				item.TokenBalances = tbMap
			}
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].LastHeight != items[j].LastHeight {
			return items[i].LastHeight > items[j].LastHeight
		}
		if items[i].Nonce != items[j].Nonce {
			return items[i].Nonce > items[j].Nonce
		}
		return items[i].Address < items[j].Address
	})

	totalFaucetClaims := 0
	faucetBal := "0"
	if hasFaucet {
		totalFaucetClaims = len(bc.GetAddressTxHashes(faucetAddr))
		if fAcc, ok := bh.service.GetAccount(faucetAddr); ok {
			faucetBal = formatWei(fAcc.BalanceBig(), 18)
		}
	}

	return context.JSON(http.StatusOK, map[string]any{
		"chainHeight":       bc.Height(),
		"totalUsers":        totalUsers,
		"totalFaucetClaims": totalFaucetClaims,
		"faucetBalance":     faucetBal,
		"totalTokens":       len(tokens),
		"users":             items,
	})
}

// HandleListTokens 处理 GET /tokens 请求，返回链上所有已发行 ERC-20 代币列表。
func (bh *BlockHandler) HandleListTokens(context echo.Context) error {
	tokens := bh.service.Chain().TokenState.ListTokens()
	out := make([]TokenView, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, intoTokenView(t))
	}
	return context.JSON(http.StatusOK, out)
}

// HandleGetToken 处理 GET /token/:address 请求，根据合约地址查询单个 ERC-20 代币详情。
func (bh *BlockHandler) HandleGetToken(context echo.Context) error {
	addr, err := types.ParseAddress(context.Param("address"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	t, ok := bh.service.Chain().TokenState.GetToken(addr)
	if !ok {
		return context.JSON(http.StatusNotFound, APIError{Error: "token not found"})
	}
	return context.JSON(http.StatusOK, intoTokenView(t))
}

// intoTokenView 将内部 core.TokenInfo 转换为包含格式化总供应量的前端视图 TokenView。
func intoTokenView(t core.TokenInfo) TokenView {
	return TokenView{
		Address:              t.Address.Hex(),
		Creator:              t.Creator.Hex(),
		Name:                 t.Name,
		Symbol:               t.Symbol,
		Decimals:             t.Decimals,
		TotalSupplyRaw:       t.TotalSupply.String(),
		TotalSupplyFormatted: formatWei(t.TotalSupply, t.Decimals),
		CreatedAt:            t.CreatedAt,
		TxHash:               t.TxHash.Hex(),
	}
}

// HandleFaucet 处理 POST /faucet 领水请求：
// 检查目标地址余额上限（>=20 DUAN 拒绝）、单地址 10 分钟冷却、单 IP 60 秒冷却与每小时 5 次上限、全局每分钟 20 次上限，
// 校验通过后调用服务签发 20 DUAN 水龙头交易。
func (bh *BlockHandler) HandleFaucet(context echo.Context) error {
	var req struct {
		Address string `json:"address"`
	}
	if err := context.Bind(&req); err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: "invalid JSON body"})
	}
	addr, err := types.ParseAddress(req.Address)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}

	// Reject faucet claims if address already holds >= 20 DUAN.
	capBalance := new(big.Int).Mul(big.NewInt(20), new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil))
	if acc, ok := bh.service.GetAccount(addr); ok && acc.BalanceBig().Cmp(capBalance) >= 0 {
		return context.JSON(http.StatusTooManyRequests, APIError{Error: "wallet already holds >= 20 DUAN; no faucet needed"})
	}

	clientIP := context.RealIP()
	now := time.Now()

	bh.faucetMu.Lock()
	bh.pruneFaucetLimitsLocked(now)
	// 1. Per-address 10-minute cooldown
	if last, ok := bh.faucetLast[addr]; ok && now.Sub(last) < 10*time.Minute {
		waitSec := int((10*time.Minute - now.Sub(last)).Seconds()) + 1
		bh.faucetMu.Unlock()
		return context.JSON(http.StatusTooManyRequests, APIError{Error: fmt.Sprintf("address cooldown active: wait %ds", waitSec)})
	}
	// 2. Per-IP 60-second cooldown & max 5 claims per hour (blocks batch-wallet AI scripts)
	if lastIP, ok := bh.faucetIPLast[clientIP]; ok && now.Sub(lastIP) < 60*time.Second {
		waitSec := int((60*time.Second - now.Sub(lastIP)).Seconds()) + 1
		bh.faucetMu.Unlock()
		return context.JSON(http.StatusTooManyRequests, APIError{Error: fmt.Sprintf("IP cooldown active: wait %ds", waitSec)})
	}
	recentIP := make([]time.Time, 0, len(bh.faucetIPHour[clientIP]))
	for _, ts := range bh.faucetIPHour[clientIP] {
		if now.Sub(ts) < time.Hour {
			recentIP = append(recentIP, ts)
		}
	}
	if len(recentIP) >= 5 {
		bh.faucetIPHour[clientIP] = recentIP
		bh.faucetMu.Unlock()
		return context.JSON(http.StatusTooManyRequests, APIError{Error: "IP hourly faucet limit (5/hour) reached"})
	}
	// 3. Global 20 claims/minute cap
	recentGlobal := make([]time.Time, 0, len(bh.faucetGlobal))
	for _, ts := range bh.faucetGlobal {
		if now.Sub(ts) < time.Minute {
			recentGlobal = append(recentGlobal, ts)
		}
	}
	if len(recentGlobal) >= 20 {
		bh.faucetGlobal = recentGlobal
		bh.faucetMu.Unlock()
		return context.JSON(http.StatusTooManyRequests, APIError{Error: "global faucet busy, please retry in a minute"})
	}

	prevAddrTs, hadAddrTs := bh.faucetLast[addr]
	prevIPTs, hadIPTs := bh.faucetIPLast[clientIP]
	prevIPHourLen := len(recentIP)
	prevGlobalLen := len(recentGlobal)

	bh.faucetLast[addr] = now
	bh.faucetIPLast[clientIP] = now
	bh.faucetIPHour[clientIP] = append(recentIP, now)
	bh.faucetGlobal = append(recentGlobal, now)
	bh.faucetMu.Unlock()

	txHash, amountStr, err := bh.service.SendFaucet(addr)
	if err != nil {
		// 领水签发或入池失败时回滚刚才占用的冷却与配额记录，避免误锁正常用户
		bh.faucetMu.Lock()
		if cur, ok := bh.faucetLast[addr]; ok && cur.Equal(now) {
			if hadAddrTs {
				bh.faucetLast[addr] = prevAddrTs
			} else {
				delete(bh.faucetLast, addr)
			}
		}
		if cur, ok := bh.faucetIPLast[clientIP]; ok && cur.Equal(now) {
			if hadIPTs {
				bh.faucetIPLast[clientIP] = prevIPTs
			} else {
				delete(bh.faucetIPLast, clientIP)
			}
		}
		if list := bh.faucetIPHour[clientIP]; len(list) == prevIPHourLen+1 && list[len(list)-1].Equal(now) {
			if prevIPHourLen == 0 {
				delete(bh.faucetIPHour, clientIP)
			} else {
				bh.faucetIPHour[clientIP] = list[:prevIPHourLen]
			}
		}
		if len(bh.faucetGlobal) == prevGlobalLen+1 && bh.faucetGlobal[len(bh.faucetGlobal)-1].Equal(now) {
			bh.faucetGlobal = bh.faucetGlobal[:prevGlobalLen]
		}
		bh.faucetMu.Unlock()
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusAccepted, map[string]string{
		"status": "accepted",
		"txHash": txHash.Hex(),
		"amount": amountStr,
		"to":     addr.Hex(),
	})
}

// HandleGetCollection 处理 GET /nft/collection/:hash 请求，查询原生 NFT 合集的元数据与创建者信息。
func (bh *BlockHandler) HandleGetCollection(context echo.Context) error {
	h, err := types.ParseHash(context.Param("hash"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	col, ok := bh.service.GetCollection(h)
	if !ok {
		return context.JSON(http.StatusNotFound, APIError{Error: "collection not found"})
	}
	return context.JSON(http.StatusOK, map[string]any{
		"hash":     h.Hex(),
		"owner":    col.Owner.Address().Hex(),
		"fee":      col.Tx.Fee,
		"metadata": string(col.Tx.MetaData),
	})
}

// HandleGetMint 处理 GET /nft/:hash 请求，查询单个原生 NFT 的铸造详情与所属合集。
func (bh *BlockHandler) HandleGetMint(context echo.Context) error {
	h, err := types.ParseHash(context.Param("hash"))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	mint, ok := bh.service.GetMint(h)
	if !ok {
		return context.JSON(http.StatusNotFound, APIError{Error: "NFT mint not found"})
	}
	return context.JSON(http.StatusOK, map[string]any{
		"nft":        mint.NFT.Hex(),
		"collection": mint.Collection.Hex(),
		"owner":      mint.CollectionOwner.Address().Hex(),
		"fee":        mint.Fee,
		"metadata":   string(mint.MetaData),
	})
}

// HandleSubmitTx 处理 POST /submit/tx 请求，接收 gob 编码的交易体、验签后推入交易处理通道。
func (bh *BlockHandler) HandleSubmitTx(context echo.Context) error {
	tx := &core.Transaction{}
	if err := gob.NewDecoder(context.Request().Body).Decode(tx); err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	if err := tx.Verify(); err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	bh.service.TxChan() <- tx
	return context.JSON(http.StatusAccepted, map[string]string{
		"status": "accepted",
		"txHash": tx.Hash(core.TxHasher{}).Hex(),
	})
}

// formatWei 将带 decimals 位小数放大的 *big.Int 金额格式化为去除末尾多余零的十进制字符串。
func formatWei(amount *big.Int, decimals uint8) string {
	if amount == nil {
		return "0"
	}
	if decimals == 0 {
		return amount.String()
	}
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	whole, rem := new(big.Int).QuoRem(amount, denom, new(big.Int))
	if rem.Sign() == 0 {
		return whole.String()
	}
	frac := fmt.Sprintf("%0*s", int(decimals), rem.String())
	for len(frac) > 0 && frac[len(frac)-1] == '0' {
		frac = frac[:len(frac)-1]
	}
	return whole.String() + "." + frac
}
