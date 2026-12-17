package api

import (
	"context"
	"errors"
	"math/big"
	"sync"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/handlers"
	"github.com/yinfengjiujian/blockChain/routes"
	"github.com/yinfengjiujian/blockChain/types"
)

type ServerConfig struct {
	Logger       log.Logger
	ListenAddr   string
	NodeID       string
	ChainName    string
	NativeSymbol string
	DataDir      string
	FaucetKey    *crypto.PrivateKey
}

type ServiceAPI struct {
	ServerConfig
	BlockChain  *core.BlockChain
	txChan      chan *core.Transaction
	router      *routes.Router
	faucetMu    sync.Mutex
	faucetNonce *uint64
}

func NewServerAPI(cfg ServerConfig, bc *core.BlockChain, txChan chan *core.Transaction) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
		BlockChain:   bc,
		txChan:       txChan,
	}
}

func (s *ServiceAPI) Chain() *core.BlockChain {
	return s.BlockChain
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
		latestHash = b.HashBlock(core.BlockHasher{}).Hex()
	}

	vals := s.BlockChain.Validators()
	valAddrs := make([]string, len(vals))
	for i, v := range vals {
		valAddrs[i] = v.Address().Hex()
	}

	faucetAddr := ""
	if s.FaucetKey != nil {
		faucetAddr = s.FaucetKey.PublicKey().Address().Hex()
	}

	return handlers.NodeStatus{
		NodeID:         s.NodeID,
		ChainID:        s.BlockChain.ChainID().Uint64(),
		ChainName:      s.ChainName,
		NativeSymbol:   s.NativeSymbol,
		Height:         height,
		LatestHash:     latestHash,
		Validators:     valAddrs,
		TokenFactory:   core.TokenFactoryAddress.Hex(),
		TokenCount:     len(s.BlockChain.TokenState.ListTokens()),
		MinGasPriceWei: s.BlockChain.MinGasPrice().String(),
		TokenCreateFee: formatWei(s.BlockChain.TokenCreateFee(), 18) + " " + s.NativeSymbol,
		FaucetAddr:     faucetAddr,
		DataDir:        s.DataDir,
	}
}

func formatWei(amount *big.Int, decimals uint8) string {
	if amount == nil || amount.Sign() == 0 {
		return "0"
	}
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	whole, rem := new(big.Int).QuoRem(amount, denom, new(big.Int))
	if rem.Sign() == 0 {
		return whole.String()
	}
	s := whole.String() + "." + rem.String()
	return s
}

func (s *ServiceAPI) SendFaucet(to types.Address) (types.Hash, string, error) {
	if s.FaucetKey == nil {
		return types.Hash{}, "", errors.New("faucet is not enabled on this node")
	}

	s.faucetMu.Lock()
	defer s.faucetMu.Unlock()

	faucetAddr := s.FaucetKey.PublicKey().Address()
	chainNonce := s.BlockChain.AccountState.GetNonce(faucetAddr)
	if s.faucetNonce == nil || *s.faucetNonce < chainNonce {
		n := chainNonce
		s.faucetNonce = &n
	}
	useNonce := *s.faucetNonce
	*s.faucetNonce = useNonce + 1

	amount := new(big.Int).Mul(big.NewInt(20), new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)) // 20 DUAN
	tx := &core.Transaction{
		ChainID:  s.BlockChain.ChainID(),
		Nonce:    useNonce,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &to,
		Value:    amount,
	}
	if err := tx.SignEIP155(s.BlockChain.ChainID(), *s.FaucetKey); err != nil {
		return types.Hash{}, "", err
	}
	if err := s.BlockChain.ValidateTxForPool(tx); err != nil {
		return types.Hash{}, "", err
	}
	s.txChan <- tx
	return tx.Hash(core.TxHasher{}), "20 " + s.NativeSymbol, nil
}

func (s *ServiceAPI) TxChan() chan *core.Transaction {
	return s.txChan
}

func (s *ServiceAPI) WebHTML() string {
	return explorerWebHTML
}

func (s *ServiceAPI) StartAPI() error {
	router := routes.New()
	s.router = router
	router.RegisterModule(routes.NewBlockModule(handlers.NewBlockHandler(s), handlers.NewEthRPCHandler(s)))
	return router.Run(s.ListenAddr)
}

func (s *ServiceAPI) Shutdown(ctx context.Context) error {
	if s.router != nil {
		return s.router.Shutdown(ctx)
	}
	return nil
}
