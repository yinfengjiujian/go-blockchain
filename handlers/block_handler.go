package handlers

import (
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

type TxResponse struct {
	TxCount uint
	Hashes  []string
}

type BlockTxSummary struct {
	Hash    string `json:"hash"`
	From    string `json:"from"`
	To      string `json:"to"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Success bool   `json:"success"`
}

type Block struct {
	Hash          string
	Version       uint32
	DataHash      string
	PrevBlockHash string
	Timestamp     int64
	Height        uint32
	Validator     string
	Signature     string
	TxResponse    TxResponse
	Transactions  []BlockTxSummary `json:"transactions"`
}

type NodeStatus struct {
	NodeID         string   `json:"nodeId"`
	ChainID        uint64   `json:"chainId"`
	ChainName      string   `json:"chainName"`
	NativeSymbol   string   `json:"nativeSymbol"`
	Height         uint32   `json:"height"`
	LatestHash     string   `json:"latestHash"`
	Validators     []string `json:"validators"`
	TokenFactory   string   `json:"tokenFactory"`
	TokenCount     int      `json:"tokenCount"`
	MinGasPriceWei string   `json:"minGasPriceWei"`
	TokenCreateFee string   `json:"tokenCreateFee"`
	FaucetAddr     string   `json:"faucetAddress,omitempty"`
	DataDir        string   `json:"dataDir"`
}

type TokenBalanceView struct {
	Address          string `json:"address"`
	Name             string `json:"name"`
	Symbol           string `json:"symbol"`
	Decimals         uint8  `json:"decimals"`
	BalanceRaw       string `json:"balanceRaw"`
	BalanceFormatted string `json:"balanceFormatted"`
}

type AccountResponse struct {
	Address          string             `json:"address"`
	BalanceWei       string             `json:"balanceWei"`
	BalanceFormatted string             `json:"balanceFormatted"`
	Nonce            uint64             `json:"nonce"`
	Tokens           []TokenBalanceView `json:"tokens"`
}

type TxDetailResponse struct {
	Hash            string            `json:"hash"`
	Kind            string            `json:"kind"`
	Summary         string            `json:"summary"`
	From            string            `json:"from"`
	To              string            `json:"to"`
	ValueWei        string            `json:"valueWei"`
	ValueFormatted  string            `json:"valueFormatted"`
	Nonce           uint64            `json:"nonce"`
	GasLimit        uint64            `json:"gasLimit"`
	GasUsed         uint64            `json:"gasUsed"`
	GasPrice        string            `json:"gasPrice"`
	BlockHeight     uint32            `json:"blockHeight"`
	BlockHash       string            `json:"blockHash"`
	Timestamp       int64             `json:"timestamp"`
	Success         bool              `json:"success"`
	Error           string            `json:"error,omitempty"`
	ContractAddress string            `json:"contractAddress,omitempty"`
	InputHex        string            `json:"inputHex"`
	Logs            []map[string]any  `json:"logs"`
	Transaction     *core.Transaction `json:"transaction,omitempty"`
	Receipt         *core.TxReceipt   `json:"receipt,omitempty"`
}

type TokenView struct {
	Address              string `json:"address"`
	Creator              string `json:"creator"`
	Name                 string `json:"name"`
	Symbol               string `json:"symbol"`
	Decimals             uint8  `json:"decimals"`
	TotalSupplyRaw       string `json:"totalSupplyRaw"`
	TotalSupplyFormatted string `json:"totalSupplyFormatted"`
	CreatedAt            uint32 `json:"createdAt"`
	TxHash               string `json:"txHash"`
}

type APIError struct {
	Error string `json:"error"`
}

// BlockService defines the backend capabilities required by HTTP/RPC/Explorer handlers.
type BlockService interface {
	Chain() *core.BlockChain
	GetBlock(height uint32) (*core.Block, error)
	GetBlockByHash(hash types.Hash) (*core.Block, error)
	GetTxByHash(hash types.Hash) (*core.Transaction, error)
	GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool)
	GetAccount(addr types.Address) (core.Account, bool)
	GetCollection(hash types.Hash) (*core.StoredCollection, bool)
	GetMint(hash types.Hash) (*core.MintTx, bool)
	GetStatus() NodeStatus
	SendFaucet(to types.Address) (types.Hash, string, error)
	TxChan() chan *core.Transaction
	WebHTML() string
}

type BlockHandler struct {
	service      BlockService
	faucetMu     sync.Mutex
	faucetLast   map[types.Address]time.Time
	faucetIPLast map[string]time.Time
	faucetIPHour map[string][]time.Time
	faucetGlobal []time.Time
}

func NewBlockHandler(service BlockService) *BlockHandler {
	return &BlockHandler{
		service:      service,
		faucetLast:   make(map[types.Address]time.Time),
		faucetIPLast: make(map[string]time.Time),
		faucetIPHour: make(map[string][]time.Time),
	}
}

func (bh *BlockHandler) HandleWebUI(context echo.Context) error {
	return context.HTML(http.StatusOK, bh.service.WebHTML())
}

func (bh *BlockHandler) HandleGetStatus(context echo.Context) error {
	return context.JSON(http.StatusOK, bh.service.GetStatus())
}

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

	return Block{
		Hash:          block.HashBlock(core.BlockHasher{}).Hex(),
		Version:       block.Header.Version,
		Height:        block.Header.Height,
		DataHash:      block.DataHash.Hex(),
		PrevBlockHash: block.PrevBlockHash.Hex(),
		Timestamp:     block.Header.Timestamp,
		Validator:     block.Validator.Address().Hex(),
		Signature:     block.Signature.String(),
		TxResponse:    txResponse,
		Transactions:  summaries,
	}
}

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

func (bh *BlockHandler) HandleListTokens(context echo.Context) error {
	tokens := bh.service.Chain().TokenState.ListTokens()
	out := make([]TokenView, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, intoTokenView(t))
	}
	return context.JSON(http.StatusOK, out)
}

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

	bh.faucetLast[addr] = now
	bh.faucetIPLast[clientIP] = now
	bh.faucetIPHour[clientIP] = append(recentIP, now)
	bh.faucetGlobal = append(recentGlobal, now)
	bh.faucetMu.Unlock()

	txHash, amountStr, err := bh.service.SendFaucet(addr)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusAccepted, map[string]string{
		"status": "accepted",
		"txHash": txHash.Hex(),
		"amount": amountStr,
		"to":     addr.Hex(),
	})
}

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
