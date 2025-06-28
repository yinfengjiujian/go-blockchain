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

type APIError struct {
	Error string
}

// BlockService 只定义业务接口
type BlockService interface {
	GetBlock(height uint32) (*core.Block, error)
	GetBlockByHash(hash types.Hash) (*core.Block, error)
	GetTxByHash(hash types.Hash) (*core.Transaction, error)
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

// 根据HASH 或者区块高度 获取区块
func (bh *BlockHandler) HandleGetBlock(context echo.Context) error {
	hashOrId := context.Param("hashorid")
	// 如果是数字区块高度
	height, err := strconv.Atoi(hashOrId)
	if err == nil {
		block, err := bh.service.GetBlock(uint32(height))
		if err != nil {
			return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
		}

		blockJSON := intoJSONBlock(block)
		return context.JSON(http.StatusOK, blockJSON)
	}

	// 如果是交易HASH
	b, err := hex.DecodeString(hashOrId)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	block, err := bh.service.GetBlockByHash(types.HashFormBytes(b))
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

// 根据HASH获取对应的事务
func (bh *BlockHandler) HandleGetTx(context echo.Context) error {
	hash := context.Param("hash")
	b, err := hex.DecodeString(hash)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	tx, err := bh.service.GetTxByHash(types.HashFormBytes(b))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusOK, tx)
}

// 通过RPC请求，发送事务提交到区块上
func (bh *BlockHandler) HandleSubmitTx(context echo.Context) error {
	tx := &core.Transaction{}
	if err := gob.NewDecoder(context.Request().Body).Decode(tx); err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	bh.service.TxChan() <- tx
	return nil
}
