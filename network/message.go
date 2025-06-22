package network

type GetBlocksMessage struct {
	Form uint32
	To   uint32
}

type GetStatusMessage struct {
}

type StatusMessage struct {
	ID            string
	CurrentHeight uint32
	Version       uint32
}
