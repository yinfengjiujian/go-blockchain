package api

import (
	"encoding/gob"
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/go-kit/log"
	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

type APIError struct {
	Error string
}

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

type ServerConfig struct {
	Logger     log.Logger
	ListenAddr string
}

type ServiceAPI struct {
	ServerConfig
	bc     *core.BlockChain
	txChan chan *core.Transaction
}

func NewServerAPI(cfg ServerConfig, bc *core.BlockChain, txChan chan *core.Transaction) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
		bc:           bc,
		txChan:       txChan,
	}
}

func (s *ServiceAPI) StartAPI() error {
	e := echo.New()
	// 查询区块
	e.GET("/block/:hashorid", s.handleGetBlock)
	// 查询事务
	e.GET("/tx/:hash", s.handleGetTx)
	// 通过RPC请求，发送事务提交到区块上
	e.POST("/submit/tx", s.handleSubmitTx)

	return e.Start(s.ListenAddr)
}

// 通过RPC请求，发送事务提交到区块上
func (s *ServiceAPI) handleSubmitTx(context echo.Context) error {
	tx := &core.Transaction{}
	if err := gob.NewDecoder(context.Request().Body).Decode(tx); err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	s.txChan <- tx
	return nil
}

// 根据HASH获取对应的事务
func (s *ServiceAPI) handleGetTx(context echo.Context) error {
	hash := context.Param("hash")
	b, err := hex.DecodeString(hash)
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	tx, err := s.bc.GetTxByHash(types.HashFormBytes(b))
	if err != nil {
		return context.JSON(http.StatusBadRequest, APIError{Error: err.Error()})
	}
	return context.JSON(http.StatusOK, tx)
}

// 根据HASH 或者区块高度 获取区块
func (s *ServiceAPI) handleGetBlock(context echo.Context) error {
	hashOrId := context.Param("hashorid")
	// 如果是数字区块高度
	height, err := strconv.Atoi(hashOrId)
	if err == nil {
		block, err := s.bc.GetBlock(uint32(height))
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
	block, err := s.bc.GetBlockByHash(types.HashFormBytes(b))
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
