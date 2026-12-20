package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

type mockBlockService struct {
	bc           *core.BlockChain
	txCh         chan *core.Transaction
	pendingNonce map[types.Address]uint64
	faucetErr    error
	faucetCalls  int
}

func (m *mockBlockService) Chain() *core.BlockChain                  { return m.bc }
func (m *mockBlockService) GetBlock(height uint32) (*core.Block, error) {
	return m.bc.GetBlock(height)
}
func (m *mockBlockService) GetBlockByHash(hash types.Hash) (*core.Block, error) {
	return m.bc.GetBlockByHash(hash)
}
func (m *mockBlockService) GetTxByHash(hash types.Hash) (*core.Transaction, error) {
	return m.bc.GetTxByHash(hash)
}
func (m *mockBlockService) GetTxReceipt(hash types.Hash) (*core.TxReceipt, bool) {
	return m.bc.GetTxReceipt(hash)
}
func (m *mockBlockService) GetAccount(addr types.Address) (core.Account, bool) {
	acc, err := m.bc.AccountState.GetAccount(addr)
	if err != nil || acc == nil {
		return core.Account{Address: addr, Balance: big.NewInt(0)}, false
	}
	return *acc, true
}
func (m *mockBlockService) PendingNonce(addr types.Address) uint64 {
	if n, ok := m.pendingNonce[addr]; ok {
		return n
	}
	return m.bc.AccountState.GetNonce(addr)
}
func (m *mockBlockService) GetCollection(hash types.Hash) (*core.StoredCollection, bool) {
	return m.bc.GetCollection(hash)
}
func (m *mockBlockService) GetMint(hash types.Hash) (*core.MintTx, bool) {
	return m.bc.GetMint(hash)
}
func (m *mockBlockService) GetStatus() NodeStatus {
	return NodeStatus{
		NodeID:       "test-node",
		ChainID:      m.bc.ChainID().Uint64(),
		ChainName:    "duanBlock Test",
		NativeSymbol: "DUAN",
		Height:       m.bc.Height(),
		TokenFactory: core.TokenFactoryAddress.Hex(),
		TokenCount:   len(m.bc.TokenState.ListTokens()),
	}
}
func (m *mockBlockService) SendFaucet(to types.Address) (types.Hash, string, error) {
	m.faucetCalls++
	if m.faucetErr != nil {
		return types.Hash{}, "", m.faucetErr
	}
	return types.Hash{0xaa, 0xbb}, "20", nil
}
func (m *mockBlockService) TxChan() chan *core.Transaction { return m.txCh }
func (m *mockBlockService) WebHTML() string                { return "<html>ok</html>" }

type testEnv struct {
	svc      *mockBlockService
	bh       *BlockHandler
	rpc      *EthRPCHandler
	e        *echo.Echo
	val      crypto.PrivateKey
	sender   crypto.PrivateKey
	receiver crypto.PrivateKey
	tokenAddr types.Address
	tx1Hash  types.Hash
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	val := crypto.GeneratePrivateKey()
	sender := crypto.GeneratePrivateKey()
	receiver := crypto.GeneratePrivateKey()
	chainID := big.NewInt(13370)
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	dataHash, err := core.CalculateDataHash(nil)
	require.NoError(t, err)
	genesis, err := core.NewBlock(&core.Header{
		Version:   1,
		DataHash:  dataHash,
		Height:    0,
		Timestamp: time.Now().Add(-10 * time.Second).UnixNano(),
	}, nil)
	require.NoError(t, err)

	bc, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:        log.NewNopLogger(),
		Genesis:       genesis,
		Store:         core.NewMemoryStore(),
		Validators:    []crypto.PublicKey{val.PublicKey()},
		ChainID:       chainID,
		BlockInterval: time.Second,
		MinGasPrice:   big.NewInt(1_000_000_000),
		GenesisAllocation: map[types.Address]*big.Int{
			sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(1000), oneCoin),
		},
	})
	require.NoError(t, err)

	// Commit block 1 with a native transfer and an ERC-20 CreateToken tx.
	recvAddr := receiver.PublicKey().Address()
	tx1 := &core.Transaction{
		ChainID:  chainID,
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvAddr,
		Value:    new(big.Int).Mul(big.NewInt(5), oneCoin),
	}
	require.NoError(t, tx1.SignEIP155(chainID, sender))

	factoryAddr := core.TokenFactoryAddress
	supply := new(big.Int).Mul(big.NewInt(1_000_000), oneCoin)
	tx2 := &core.Transaction{
		ChainID:  chainID,
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factoryAddr,
		Value:    big.NewInt(0),
		Data:     core.EncodeCreateTokenCalldata("TestCoin", "TST", 18, supply),
	}
	require.NoError(t, tx2.SignEIP155(chainID, sender))

	b1, err := bc.BuildNextBlock(genesis.Header, []*core.Transaction{tx1, tx2}, val.PublicKey().Address())
	require.NoError(t, err)
	require.NoError(t, b1.Sign(val))
	require.NoError(t, bc.AddBlock(b1))

	svc := &mockBlockService{
		bc:           bc,
		txCh:         make(chan *core.Transaction, 16),
		pendingNonce: make(map[types.Address]uint64),
	}
	e := echo.New()
	return &testEnv{
		svc:       svc,
		bh:        NewBlockHandler(svc),
		rpc:       NewEthRPCHandler(svc),
		e:         e,
		val:       val,
		sender:    sender,
		receiver:  receiver,
		tokenAddr: core.ComputeContractAddress(sender.PublicKey().Address(), 1),
		tx1Hash:   tx1.Hash(core.TxHasher{}),
	}
}

func doRPC(t *testing.T, env *testEnv, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(payload))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := env.e.NewContext(req, rec)
	require.NoError(t, env.rpc.HandleRPC(c))
	return rec
}

func TestBlockHandlerRESTEndpoints(t *testing.T) {
	env := newTestEnv(t)

	// GET /status
	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	rec := httptest.NewRecorder()
	require.NoError(t, env.bh.HandleGetStatus(env.e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)
	var status NodeStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	assert.Equal(t, uint64(13370), status.ChainID)
	assert.Equal(t, uint32(1), status.Height)
	assert.Equal(t, 1, status.TokenCount)

	// GET /blocks
	req = httptest.NewRequest(http.MethodGet, "/blocks?limit=10&offset=0", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, env.bh.HandleGetBlocks(env.e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)
	var blocks []Block
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &blocks))
	assert.Len(t, blocks, 2)
	assert.Equal(t, uint32(1), blocks[0].Height)

	// GET /block/1
	req = httptest.NewRequest(http.MethodGet, "/block/1", nil)
	rec = httptest.NewRecorder()
	c := env.e.NewContext(req, rec)
	c.SetParamNames("hashorid")
	c.SetParamValues("1")
	require.NoError(t, env.bh.HandleGetBlock(c))
	assert.Equal(t, http.StatusOK, rec.Code)
	var blk Block
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &blk))
	assert.Equal(t, uint(2), blk.TxResponse.TxCount)

	// GET /tx/:hash
	req = httptest.NewRequest(http.MethodGet, "/tx/"+env.tx1Hash.Hex(), nil)
	rec = httptest.NewRecorder()
	c = env.e.NewContext(req, rec)
	c.SetParamNames("hash")
	c.SetParamValues(env.tx1Hash.Hex())
	require.NoError(t, env.bh.HandleGetTx(c))
	assert.Equal(t, http.StatusOK, rec.Code)
	var txDetail TxDetailResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &txDetail))
	assert.True(t, txDetail.Success)
	assert.Equal(t, uint32(1), txDetail.BlockHeight)

	// GET /account/:address
	senderHex := env.sender.PublicKey().Address().Hex()
	req = httptest.NewRequest(http.MethodGet, "/account/"+senderHex, nil)
	rec = httptest.NewRecorder()
	c = env.e.NewContext(req, rec)
	c.SetParamNames("address")
	c.SetParamValues(senderHex)
	require.NoError(t, env.bh.HandleGetAccount(c))
	assert.Equal(t, http.StatusOK, rec.Code)
	var acc AccountResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &acc))
	assert.Equal(t, uint64(2), acc.Nonce)
	assert.Len(t, acc.Tokens, 1)
	assert.Equal(t, "TST", acc.Tokens[0].Symbol)

	// GET /tokens & /token/:address
	req = httptest.NewRequest(http.MethodGet, "/tokens", nil)
	rec = httptest.NewRecorder()
	require.NoError(t, env.bh.HandleListTokens(env.e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)
	var tokens []TokenView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tokens))
	require.Len(t, tokens, 1)
	assert.Equal(t, env.tokenAddr.Hex(), tokens[0].Address)

	req = httptest.NewRequest(http.MethodGet, "/token/"+env.tokenAddr.Hex(), nil)
	rec = httptest.NewRecorder()
	c = env.e.NewContext(req, rec)
	c.SetParamNames("address")
	c.SetParamValues(env.tokenAddr.Hex())
	require.NoError(t, env.bh.HandleGetToken(c))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestBlockHandlerFaucetLimitsAndRollback(t *testing.T) {
	env := newTestEnv(t)
	poor := crypto.GeneratePrivateKey().PublicKey().Address()

	callFaucet := func(addr, remoteIP string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"address": addr})
		req := httptest.NewRequest(http.MethodPost, "/faucet", bytes.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		req.RemoteAddr = remoteIP + ":12345"
		rec := httptest.NewRecorder()
		require.NoError(t, env.bh.HandleFaucet(env.e.NewContext(req, rec)))
		return rec
	}

	// Invalid address -> 400
	rec := callFaucet("not-an-address", "10.0.0.1")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Sender already holds >= 20 DUAN -> 429
	rec = callFaucet(env.sender.PublicKey().Address().Hex(), "10.0.0.1")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// SendFaucet failure must roll back cooldown so user can retry immediately
	env.svc.faucetErr = errors.New("mempool busy")
	rec = callFaucet(poor.Hex(), "10.0.0.2")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	env.svc.faucetErr = nil
	rec = callFaucet(poor.Hex(), "10.0.0.2")
	assert.Equal(t, http.StatusAccepted, rec.Code)

	// Immediate second claim from same address/IP -> 429 cooldown
	rec = callFaucet(poor.Hex(), "10.0.0.3")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Body.String(), "cooldown")
}

func TestEthRPCEndpoints(t *testing.T) {
	env := newTestEnv(t)
	senderHex := env.sender.PublicKey().Address().Hex()
	env.svc.pendingNonce[env.sender.PublicKey().Address()] = 5

	// Invalid JSON -> 400, -32700
	rec := doRPC(t, env, `{bad json`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var errResp jsonRPCResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
	require.NotNil(t, errResp.Error)
	assert.Equal(t, -32700, errResp.Error.Code)

	// Batch request: chainId, blockNumber, pending nonce, unknown method
	batch := `[
		{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]},
		{"jsonrpc":"2.0","id":2,"method":"eth_blockNumber","params":[]},
		{"jsonrpc":"2.0","id":3,"method":"eth_getTransactionCount","params":["` + senderHex + `","pending"]},
		{"jsonrpc":"2.0","id":4,"method":"eth_getTransactionCount","params":["` + senderHex + `","latest"]},
		{"jsonrpc":"2.0","id":5,"method":"eth_nonExistent","params":[]}
	]`
	rec = doRPC(t, env, batch)
	assert.Equal(t, http.StatusOK, rec.Code)
	var resps []jsonRPCResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resps))
	require.Len(t, resps, 5)
	assert.Equal(t, "0x343a", resps[0].Result)
	assert.Equal(t, "0x1", resps[1].Result)
	assert.Equal(t, "0x5", resps[2].Result)
	assert.Equal(t, "0x2", resps[3].Result)
	require.NotNil(t, resps[4].Error)
	assert.Equal(t, -32601, resps[4].Error.Code)

	// eth_getTransactionReceipt for confirmed tx1
	rec = doRPC(t, env, `{"jsonrpc":"2.0","id":6,"method":"eth_getTransactionReceipt","params":["`+env.tx1Hash.Hex()+`"]}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	var receiptResp struct {
		Result map[string]any `json:"result"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &receiptResp))
	assert.Equal(t, "0x1", receiptResp.Result["status"])

	// eth_call symbol() on created ERC-20 token (selector 0x95d89b41)
	rec = doRPC(t, env, `{"jsonrpc":"2.0","id":7,"method":"eth_call","params":[{"to":"`+env.tokenAddr.Hex()+`","data":"0x95d89b41"},"latest"]}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	var callResp jsonRPCResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &callResp))
	outHex, ok := callResp.Result.(string)
	require.True(t, ok)
	assert.Contains(t, outHex, hex.EncodeToString([]byte("TST")))

	// eth_sendRawTransaction accepts valid EIP-155 tx and pushes to TxChan
	recvAddr := env.receiver.PublicKey().Address()
	newTx := &core.Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    2,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvAddr,
		Value:    big.NewInt(100),
	}
	require.NoError(t, newTx.SignEIP155(big.NewInt(13370), env.sender))
	rec = doRPC(t, env, `{"jsonrpc":"2.0","id":8,"method":"eth_sendRawTransaction","params":["0x`+hex.EncodeToString(newTx.RawBytes)+`"]}`)
	assert.Equal(t, http.StatusOK, rec.Code)
	var sendResp jsonRPCResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sendResp))
	assert.Equal(t, newTx.Hash(core.TxHasher{}).Hex(), sendResp.Result)
	select {
	case got := <-env.svc.txCh:
		assert.Equal(t, newTx.Hash(core.TxHasher{}), got.Hash(core.TxHasher{}))
	default:
		t.Fatal("expected tx to be pushed to TxChan")
	}
}
