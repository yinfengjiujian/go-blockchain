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
	// 查询区块
	context.GET("/block/:hashorid", bm.handle.HandleGetBlock)
	// 查询事务
	context.GET("/tx/:hash", bm.handle.HandleGetTx)
	// 通过RPC请求，发送事务提交到区块上
	context.POST("/submit/tx", bm.handle.HandleSubmitTx)
}
