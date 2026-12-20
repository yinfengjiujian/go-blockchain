package routes

import (
	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/handlers"
)

// BlockModule 将区块浏览器 REST 处理器与以太坊 JSON-RPC 处理器组合为一个路由模块。
type BlockModule struct {
	handle *handlers.BlockHandler  // 处理 Web UI、区块/交易/账户/代币查询与水龙头请求
	rpc    *handlers.EthRPCHandler // 处理兼容 MetaMask 的以太坊 JSON-RPC 2.0 请求
}

// NewBlockModule 创建并返回一个实现了 RouteModule 接口的 BlockModule 实例。
func NewBlockModule(handle *handlers.BlockHandler, rpc *handlers.EthRPCHandler) RouteModule {
	return &BlockModule{
		handle: handle,
		rpc:    rpc,
	}
}

// register 向 Echo 注册 Web UI 页面、JSON-RPC 入口、浏览器 REST 查询及旧版交易提交路由。
func (bm *BlockModule) register(e *echo.Echo) {
	// 区块浏览器与 MetaMask 钱包交互主页
	e.GET("/", bm.handle.HandleWebUI)

	// 以太坊 JSON-RPC 2.0 端点（供 MetaMask、ethers.js、viem 调用）
	if bm.rpc != nil {
		e.POST("/", bm.rpc.HandleRPC)
		e.POST("/rpc", bm.rpc.HandleRPC)
	}

	// 区块浏览器与钱包 REST 查询及领水接口
	e.GET("/status", bm.handle.HandleGetStatus)
	e.GET("/blocks", bm.handle.HandleGetBlocks)
	e.GET("/block/:hashorid", bm.handle.HandleGetBlock)
	e.GET("/tx/:hash", bm.handle.HandleGetTx)
	e.GET("/account/:address", bm.handle.HandleGetAccount)
	e.GET("/address/:address/txs", bm.handle.HandleGetAddressTxs)
	e.GET("/txs/recent", bm.handle.HandleGetRecentTxs)
	e.GET("/tokens", bm.handle.HandleListTokens)
	e.GET("/token/:address", bm.handle.HandleGetToken)
	e.GET("/stats/users", bm.handle.HandleGetUserStats)
	e.POST("/faucet", bm.handle.HandleFaucet)

	// 旧版 Gob 二进制交易提交与原生 NFT 查询接口
	e.POST("/submit/tx", bm.handle.HandleSubmitTx)
	e.GET("/nft/collection/:hash", bm.handle.HandleGetCollection)
	e.GET("/nft/:hash", bm.handle.HandleGetMint)
}
