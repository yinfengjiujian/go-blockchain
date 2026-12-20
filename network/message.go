package network

import (
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/types"
)

// GetBlocksMessage 表示向对等节点请求同步指定高度区间 [Form, To] 区块的消息。
// 注：保留原有字段名拼写（Form）以保持 gob 序列化字段兼容。
type GetBlocksMessage struct {
	Form uint32 // 请求的起始区块高度
	To   uint32 // 请求的结束区块高度（0 表示同步至对方当前最高高度）
}

// BlocksMessage 表示响应区块同步请求时批量返回的区块列表消息。
type BlocksMessage struct {
	Blocks []*core.Block // 连续高度区间的区块切片
}

// GetHeadersMessage 表示在检测到大链分叉时，向对等节点请求指定高度区间区块头以定位公共祖先的消息。
type GetHeadersMessage struct {
	From uint32 // 请求的起始区块高度
	To   uint32 // 请求的结束区块高度
}

// HeadersMessage 表示响应 GetHeadersMessage 返回的一批有序区块头列表。
type HeadersMessage struct {
	Headers []*core.Header // 连续高度区间的区块头切片
}

// GetStatusMessage 表示向对等节点查询其当前链状态（高度、节点 ID 等）的握手请求消息。
type GetStatusMessage struct {
}

// StatusMessage 表示节点返回的链状态信息，用于判断是否落后并校验同链身份（ChainID 与 GenesisHash）以防异链节点混入。
type StatusMessage struct {
	ID            string     // 节点标识 ID
	CurrentHeight uint32     // 节点当前主链最新高度
	Version       uint32     // 节点协议版本号
	ChainID       uint64     // 节点配置的 ChainID，用于握手防错链
	GenesisHash   types.Hash // 节点创世区块哈希，用于握手防异链同步
}
