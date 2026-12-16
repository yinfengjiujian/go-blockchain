package api

import (
	"context"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/handlers"
	"github.com/yinfengjiujian/blockChain/routes"
	"github.com/yinfengjiujian/blockChain/types"
)

type ServerConfig struct {
	Logger     log.Logger
	ListenAddr string
	NodeID     string
	DataDir    string
}

type ServiceAPI struct {
	ServerConfig
	BlockChain *core.BlockChain
	txChan     chan *core.Transaction
	router     *routes.Router
}

func NewServerAPI(cfg ServerConfig, bc *core.BlockChain, txChan chan *core.Transaction) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
		BlockChain:   bc,
		txChan:       txChan,
	}
}

func (s *ServiceAPI) GetBlock(height uint32) (*core.Block, error) {
	return s.BlockChain.GetBlock(height)
}

func (s *ServiceAPI) GetBlockByHash(hash types.Hash) (*core.Block, error) {
	return s.BlockChain.GetBlockByHash(hash)
}

func (s *ServiceAPI) GetTxByHash(hash types.Hash) (*core.Transaction, error) {
	return s.BlockChain.GetTxByHash(hash)
}

func (s *ServiceAPI) GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool) {
	return s.BlockChain.GetTxReceipt(hash)
}

func (s *ServiceAPI) GetAccount(addr types.Address) (core.Account, bool) {
	return s.BlockChain.AccountState.GetAccountReadOnly(addr)
}

func (s *ServiceAPI) GetCollection(hash types.Hash) (*core.StoredCollection, bool) {
	return s.BlockChain.GetCollection(hash)
}

func (s *ServiceAPI) GetMint(hash types.Hash) (*core.MintTx, bool) {
	return s.BlockChain.GetMint(hash)
}

func (s *ServiceAPI) GetStatus() handlers.NodeStatus {
	height := s.BlockChain.Height()
	latestHash := ""
	if b, err := s.BlockChain.GetBlock(height); err == nil {
		latestHash = b.HashBlock(core.BlockHasher{}).String()
	}

	vals := s.BlockChain.Validators()
	valAddrs := make([]string, len(vals))
	for i, v := range vals {
		valAddrs[i] = v.Address().String()
	}

	return handlers.NodeStatus{
		NodeID:     s.NodeID,
		Height:     height,
		LatestHash: latestHash,
		Validators: valAddrs,
		DataDir:    s.DataDir,
	}
}

func (s *ServiceAPI) TxChan() chan *core.Transaction {
	return s.txChan
}

func (s *ServiceAPI) StartAPI() error {
	router := routes.New()
	s.router = router
	router.RegisterModule(routes.NewBlockModule(handlers.NewBlockHandler(s)))
	return router.Run(s.ListenAddr)
}

func (s *ServiceAPI) Shutdown(ctx context.Context) error {
	if s.router != nil {
		return s.router.Shutdown(ctx)
	}
	return nil
}
