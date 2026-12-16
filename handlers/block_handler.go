package handlers

import (
	"encoding/gob"
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

type TxResponse struct {
	TxCount uint
	Hashes  []string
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
}

type NodeStatus struct {
	NodeID      string   `json:"nodeId"`
	Height      uint32   `json:"height"`
	LatestHash  string   `json:"latestHash"`
	Validators  []string `json:"validators"`
	DataDir     string   `json:"dataDir"`
}

type AccountResponse struct {
	Address string `json:"address"`
	Balance uint64 `json:"balance"`
	Nonce   uint64 `json:"nonce"`
}

type TxDetailResponse struct {
	Hash        string          `json:"hash"`
	Transaction *core.Transaction `json:"transaction"`
	Receipt     *core.TxReceipt `json:"receipt,omitempty"`
}

type APIError struct {
	Error string
}

// BlockService 只定义业务接口
type BlockService interface {
	GetBlock(height uint32) (*core.Block, error)
	GetBlockByHash(hash types.Hash) (*core.Block, error)
	GetTxByHash(hash types.Hash) (*core.Transaction, error)
	GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool)
	GetAccount(addr types.Address) (core.Account, bool)
	GetCollection(hash types.Hash) (*core.StoredCollection, bool)
	GetMint(hash types.Hash) (*core.MintTx, bool)
	GetStatus() NodeStatus
	TxChan() chan *core.Transaction
}

type BlockHandler struct {
	service BlockService
}

func NewBlockHandler(service BlockService) *BlockHandler {
	return &BlockHandler{
		service: service,
	}
}

func (bh *BlockHandler) HandleGetStatus(context echo.Context) error {
	return context.JSON(http.StatusOK, bh.service.GetStatus())
}

// 根据HASH 或者区块高度 获取区块
func (bh *BlockHandler) HandleGetBlock(context echo.Context) error {
	hashOrId := context.Param("hashorid")
	// 如果是数字区块高度
	height, err := strconv.Atoi(hashOrId)
	if err == nil {
		if height < 0 {
			return context.JSON(http.StatusBadRequest, APIError{Error: "invalid negative height"})
		}
		block, err := bh.service.GetBlock(uint32(height))
		if err != nil {
			return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
		}

		blockJSON := intoJSONBlock(block)
		return context.JSON(http.StatusOK, blockJSON)
	}

	b, err := hex.DecodeString(hashOrId)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	h, err := types.HashFromBytes(b)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	block, err := bh.service.GetBlockByHash(h)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusOK, intoJSONBlock(block))
}

func intoJSONBlock(block *core.Block) Block {
	txResponse := TxResponse{
		TxCount: uint(len(block.Transactions)),
		Hashes:  make([]string, len(block.Transactions)),
	}

	for i := 0; i < len(block.Transactions); i++ {
		txResponse.Hashes[i] = block.Transactions[i].Hash(core.TxHasher{}).String()
	}

	return Block{
		Hash:          block.HashBlock(core.BlockHasher{}).String(),
		Version:       block.Header.Version,
		Height:        block.Header.Height,
		DataHash:      block.DataHash.String(),
		PrevBlockHash: block.PrevBlockHash.String(),
		Timestamp:     block.Header.Timestamp,
		Validator:     block.Validator.Address().String(),
		Signature:     block.Signature.String(),
		TxResponse:    txResponse,
	}
}

// 根据HASH获取对应的事务及回执
func (bh *BlockHandler) HandleGetTx(context echo.Context) error {
	hashStr := context.Param("hash")
	b, err := hex.DecodeString(hashStr)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	h, err := types.HashFromBytes(b)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	tx, err := bh.service.GetTxByHash(h)
	if err != nil {
		return context.JSON(http.StatusNotFound, APIError{Error: err.Error()})
	}
	receipt, _ := bh.service.GetTxReceipt(h)
	return context.JSON(http.StatusOK, TxDetailResponse{
		Hash:        h.String(),
		Transaction: tx,
		Receipt:     receipt,
	})
}

func (bh *BlockHandler) HandleGetAccount(context echo.Context) error {
	addrStr := context.Param("address")
	b, err := hex.DecodeString(addrStr)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	if len(b) != 20 {
		return context.JSON(http.StatusBadRequest, APIError{Error: "address must be 20 bytes (40 hex chars)"})
	}
	addr := types.AddressFromBytes(b)
	acc, _ := bh.service.GetAccount(addr)
	return context.JSON(http.StatusOK, AccountResponse{
		Address: addr.String(),
		Balance: acc.Balance,
		Nonce:   acc.Nonce,
	})
}

func (bh *BlockHandler) HandleGetCollection(context echo.Context) error {
	hashStr := context.Param("hash")
	b, err := hex.DecodeString(hashStr)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	h, err := types.HashFromBytes(b)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	col, ok := bh.service.GetCollection(h)
	if !ok {
		return context.JSON(http.StatusNotFound, APIError{Error: "collection not found"})
	}
	return context.JSON(http.StatusOK, map[string]any{
		"hash":     h.String(),
		"owner":    col.Owner.Address().String(),
		"fee":      col.Tx.Fee,
		"metadata": string(col.Tx.MetaData),
	})
}

func (bh *BlockHandler) HandleGetMint(context echo.Context) error {
	hashStr := context.Param("hash")
	b, err := hex.DecodeString(hashStr)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	h, err := types.HashFromBytes(b)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	mint, ok := bh.service.GetMint(h)
	if !ok {
		return context.JSON(http.StatusNotFound, APIError{Error: "NFT mint not found"})
	}
	return context.JSON(http.StatusOK, map[string]any{
		"nft":        mint.NFT.String(),
		"collection": mint.Collection.String(),
		"owner":      mint.CollectionOwner.Address().String(),
		"fee":        mint.Fee,
		"metadata":   string(mint.MetaData),
	})
}

// 通过RPC请求，发送事务提交到区块上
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
		"txHash": tx.Hash(core.TxHasher{}).String(),
	})
}
