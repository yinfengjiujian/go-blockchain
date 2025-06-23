package network

import "github.com/yinfengjiujian/blockChain/core"

type GetBlocksMessage struct {
	Form uint32
	To   uint32
}

type BlocksMessage struct {
	Blocks []*core.Block
}

type GetStatusMessage struct {
}

type StatusMessage struct {
	ID            string
	CurrentHeight uint32
	Version       uint32
}
