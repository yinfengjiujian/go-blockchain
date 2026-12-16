package routes

import (
	"github.com/labstack/echo/v4"
	"github.com/yinfengjiujian/blockChain/handlers"
)

type BlockModule struct {
	handle *handlers.BlockHandler
}

func NewBlockModule(handle *handlers.BlockHandler) RouteModule {
	return &BlockModule{
		handle: handle,
	}
}

func (bm *BlockModule) register(context *echo.Echo) {
	// 节点与链状态
	context.GET("/status", bm.handle.HandleGetStatus)
	// 查询区块
	context.GET("/block/:hashorid", bm.handle.HandleGetBlock)
	// 查询事务与回执
	context.GET("/tx/:hash", bm.handle.HandleGetTx)
	// 查询账户余额与Nonce
	context.GET("/account/:address", bm.handle.HandleGetAccount)
	// 查询NFT集合与铸造信息
	context.GET("/nft/collection/:hash", bm.handle.HandleGetCollection)
	context.GET("/nft/:hash", bm.handle.HandleGetMint)
	// 通过RPC请求，发送事务提交到区块上
	context.POST("/submit/tx", bm.handle.HandleSubmitTx)
}
