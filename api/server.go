// Package api 提供区块链节点的 HTTP、REST 浏览器接口、水龙头与以太坊 JSON-RPC 服务封装。
package api

import (
	"context"
	"errors"
	"math/big"
	"sync"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/handlers"
	"github.com/yinfengjiujian/blockChain/routes"
	"github.com/yinfengjiujian/blockChain/types"
)

// ServerConfig 保存 HTTP API 服务启动所需的节点元信息与水龙头密钥配置。
type ServerConfig struct {
	Logger       log.Logger         // 结构化日志记录器
	ListenAddr   string             // HTTP 服务监听地址（如 ":9991"）
	NodeID       string             // 节点名称标识
	ChainName    string             // 链显示名称
	NativeSymbol string             // 原生代币符号（如 DUAN）
	DataDir      string             // 数据存储目录路径（用于状态展示）
	FaucetKey    *crypto.PrivateKey // 水龙头私钥（为 nil 时禁用领水功能）
}

// ServiceAPI 实现 handlers.BlockService 接口，将 HTTP 路由层与底层 core.BlockChain 及交易注入通道桥接起来。
type ServiceAPI struct {
	ServerConfig
	BlockChain     *core.BlockChain             // 关联的本地区块链实例
	txChan         chan *core.Transaction       // 向 P2P Server 投递新交易的通道
	PendingNonceFn func(types.Address) uint64   // 可选的交易池连续 pending Nonce 查询回调
	router         *routes.Router               // Echo HTTP 路由器实例
	faucetMu       sync.Mutex                   // 保护水龙头连续发放时 Nonce 递增的互斥锁
	faucetNonce    *uint64                      // 水龙头本地缓存的最新已分配 Nonce，防止高频领水产生 Nonce 冲突
	faucetNonceAt  time.Time                    // 上次预留 faucetNonce 的时间，超时未上链/未入池自动回落对齐
}

// PendingNonce 返回指定地址的下一个连续可用 Nonce（优先结合交易池中排队交易）。
func (s *ServiceAPI) PendingNonce(addr types.Address) uint64 {
	if s.PendingNonceFn != nil {
		return s.PendingNonceFn(addr)
	}
	return s.BlockChain.AccountState.GetNonce(addr)
}

// NewServerAPI 根据配置、区块链实例与交易通道创建 ServiceAPI 实例。
func NewServerAPI(cfg ServerConfig, bc *core.BlockChain, txChan chan *core.Transaction) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
		BlockChain:   bc,
		txChan:       txChan,
	}
}

// Chain 返回底层 *core.BlockChain 实例。
func (s *ServiceAPI) Chain() *core.BlockChain {
	return s.BlockChain
}

// GetBlock 根据区块高度查询区块。
func (s *ServiceAPI) GetBlock(height uint32) (*core.Block, error) {
	return s.BlockChain.GetBlock(height)
}

// GetBlockByHash 根据区块哈希查询区块。
func (s *ServiceAPI) GetBlockByHash(hash types.Hash) (*core.Block, error) {
	return s.BlockChain.GetBlockByHash(hash)
}

// GetTxByHash 根据交易哈希查询已上链的交易对象。
func (s *ServiceAPI) GetTxByHash(hash types.Hash) (*core.Transaction, error) {
	return s.BlockChain.GetTxByHash(hash)
}

// GetTxReceipt 根据交易哈希查询交易执行回执。
func (s *ServiceAPI) GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool) {
	return s.BlockChain.GetTxReceipt(hash)
}

// GetAccount 以只读方式查询指定地址的原生余额与 Nonce 状态。
func (s *ServiceAPI) GetAccount(addr types.Address) (core.Account, bool) {
	return s.BlockChain.AccountState.GetAccountReadOnly(addr)
}

// GetCollection 根据交易哈希查询原生 NFT 合集记录。
func (s *ServiceAPI) GetCollection(hash types.Hash) (*core.StoredCollection, bool) {
	return s.BlockChain.GetCollection(hash)
}

// GetMint 根据交易或 NFT 哈希查询原生 NFT 铸造记录。
func (s *ServiceAPI) GetMint(hash types.Hash) (*core.MintTx, bool) {
	return s.BlockChain.GetMint(hash)
}

// GetStatus 汇总节点运行状态、当前链高度、最新块哈希、验证者列表、代币数量及费用配置，供 /status 接口返回。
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

// formatWei 将整数 Wei 金额按指定小数精度格式化为十进制字符串。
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

// SendFaucet 使用内置水龙头私钥向目标地址签发一笔 20 DUAN 的 EIP-155 转账交易并推入 txChan。
func (s *ServiceAPI) SendFaucet(to types.Address) (types.Hash, string, error) {
	if s.FaucetKey == nil {
		return types.Hash{}, "", errors.New("faucet is not enabled on this node")
	}

	s.faucetMu.Lock()
	defer s.faucetMu.Unlock()

	faucetAddr := s.FaucetKey.PublicKey().Address()
	useNonce := s.BlockChain.AccountState.GetNonce(faucetAddr)
	if s.PendingNonceFn != nil {
		useNonce = s.PendingNonceFn(faucetAddr)
	}
	// 短时间窗口（30s）内允许连发递增以覆盖 txChan 在途交易；若超时仍未入池/上链则自动回落至连续可用 Nonce，杜绝永久跳号卡死
	if s.faucetNonce != nil && *s.faucetNonce > useNonce && time.Since(s.faucetNonceAt) < 30*time.Second {
		useNonce = *s.faucetNonce
	}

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
	select {
	case s.txChan <- tx:
	default:
		return types.Hash{}, "", errors.New("transaction queue busy, please retry")
	}
	next := useNonce + 1
	s.faucetNonce = &next
	s.faucetNonceAt = time.Now()
	return tx.Hash(core.TxHasher{}), "20 " + s.NativeSymbol, nil
}

// TxChan 返回用于向 P2P 节点提交待处理交易的通道。
func (s *ServiceAPI) TxChan() chan *core.Transaction {
	return s.txChan
}

// WebHTML 返回内嵌的区块浏览器与 MetaMask 钱包交互网页 HTML 内容。
func (s *ServiceAPI) WebHTML() string {
	return explorerWebHTML
}

// StartAPI 创建 HTTP 路由器、注册区块链 REST 与以太坊 JSON-RPC 模块并阻塞启动监听。
func (s *ServiceAPI) StartAPI() error {
	router := routes.New()
	s.router = router
	router.RegisterModule(routes.NewBlockModule(handlers.NewBlockHandler(s), handlers.NewEthRPCHandler(s)))
	return router.Run(s.ListenAddr)
}

// Shutdown 优雅关闭正在运行的 HTTP 服务。
func (s *ServiceAPI) Shutdown(ctx context.Context) error {
	if s.router != nil {
		return s.router.Shutdown(ctx)
	}
	return nil
}
