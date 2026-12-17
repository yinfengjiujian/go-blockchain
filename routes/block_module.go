package routes

import (
	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/handlers"
)

type BlockModule struct {
	handle *handlers.BlockHandler
	rpc    *handlers.EthRPCHandler
}

func NewBlockModule(handle *handlers.BlockHandler, rpc *handlers.EthRPCHandler) RouteModule {
	return &BlockModule{
		handle: handle,
		rpc:    rpc,
	}
}

func (bm *BlockModule) register(e *echo.Echo) {
	// Web Explorer + MetaMask Wallet UI
	e.GET("/", bm.handle.HandleWebUI)

	// Ethereum JSON-RPC 2.0 endpoint (used by MetaMask, ethers.js, viem)
	if bm.rpc != nil {
		e.POST("/", bm.rpc.HandleRPC)
		e.POST("/rpc", bm.rpc.HandleRPC)
	}

	// Explorer & Wallet REST APIs
	e.GET("/status", bm.handle.HandleGetStatus)
	e.GET("/blocks", bm.handle.HandleGetBlocks)
	e.GET("/block/:hashorid", bm.handle.HandleGetBlock)
	e.GET("/tx/:hash", bm.handle.HandleGetTx)
	e.GET("/account/:address", bm.handle.HandleGetAccount)
	e.GET("/address/:address/txs", bm.handle.HandleGetAddressTxs)
	e.GET("/tokens", bm.handle.HandleListTokens)
	e.GET("/token/:address", bm.handle.HandleGetToken)
	e.POST("/faucet", bm.handle.HandleFaucet)

	// Legacy gob submission & NFT inspection
	e.POST("/submit/tx", bm.handle.HandleSubmitTx)
	e.GET("/nft/collection/:hash", bm.handle.HandleGetCollection)
	e.GET("/nft/:hash", bm.handle.HandleGetMint)
}
