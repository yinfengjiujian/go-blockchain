package api

import (
	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/handlers"
	"github.com/yinfengjiujian/blockChain/routes"
	"github.com/yinfengjiujian/blockChain/types"
)

type ServerConfig struct {
	Logger     log.Logger
	ListenAddr string
}

type ServiceAPI struct {
	ServerConfig
	BlockChain *core.BlockChain
	txChan     chan *core.Transaction
}

func NewServerAPI(cfg ServerConfig, bc *core.BlockChain, txChan chan *core.Transaction) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
		BlockChain:   bc,
		txChan:       txChan,
	}
}

// 实现 BlockService 接口
func (s *ServiceAPI) GetBlock(height uint32) (*core.Block, error) {
	return s.BlockChain.GetBlock(height)
}
func (s *ServiceAPI) GetBlockByHash(hash types.Hash) (*core.Block, error) {
	return s.BlockChain.GetBlockByHash(hash)
}
func (s *ServiceAPI) GetTxByHash(hash types.Hash) (*core.Transaction, error) {
	return s.BlockChain.GetTxByHash(hash)
}
func (s *ServiceAPI) TxChan() chan *core.Transaction {
	return s.txChan
}

func (s *ServiceAPI) StartAPI() error {
	router := routes.New()

	// 只能通过Register方法注册路由
	router.RegisterModule(routes.NewBlockModule(handlers.NewBlockHandler(s)))

	return router.Run(s.ListenAddr)
}
