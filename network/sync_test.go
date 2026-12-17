package network

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/api"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/handlers"
	"github.com/yinfengjiujian/blockChain/types"
)

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func TestPoAClusterBlockProductionSyncAndTimeoutSkip(t *testing.T) {
	dir := t.TempDir()
	val0 := crypto.NewPrivateKeyFromSeed("sync-test-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("sync-test-val-1")
	val2 := crypto.NewPrivateKeyFromSeed("sync-test-val-2")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey(), val2.PublicKey()}
	genesis := DefaultGenesisBlock()
	chainID := big.NewInt(13370)

	sender := crypto.NewPrivateKeyFromSeed("sync-test-sender")
	receiver := crypto.NewPrivateKeyFromSeed("sync-test-receiver")
	senderAddr := sender.PublicKey().Address()
	recvAddr := receiver.PublicKey().Address()

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	alloc := map[types.Address]*big.Int{
		senderAddr: new(big.Int).Mul(big.NewInt(100), oneCoin),
	}

	addr0 := freeTCPAddr(t)
	addr1 := freeTCPAddr(t)
	addr2 := freeTCPAddr(t)

	// Start only val0 and val1 (val2 is intentionally offline to test PoA timeout-skip!)
	s0, err := NewService(ServerOpts{
		ID:                "val0",
		ChainID:           chainID,
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr0,
		SeedNodes:         []string{addr1},
		DataDir:           filepath.Join(dir, "node0"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         250 * time.Millisecond,
		PrivateKey:        &val0,
	})
	require.NoError(t, err)

	s1, err := NewService(ServerOpts{
		ID:                "val1",
		ChainID:           chainID,
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr1,
		SeedNodes:         []string{addr0},
		DataDir:           filepath.Join(dir, "node1"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         250 * time.Millisecond,
		PrivateKey:        &val1,
	})
	require.NoError(t, err)

	go s0.Start()
	go s1.Start()

	// Chain must keep advancing past height 2 (where offline val2 was primary) via timeout-skip!
	require.Eventually(t, func() bool {
		return s0.Chain.Height() >= 4 && s1.Chain.Height() >= 4
	}, 8*time.Second, 100*time.Millisecond, fmt.Sprintf("heights s0=%d s1=%d", s0.Chain.Height(), s1.Chain.Height()))

	transferVal := new(big.Int).Mul(big.NewInt(3), oneCoin)
	tx := &core.Transaction{
		ChainID:  chainID,
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvAddr,
		Value:    transferVal,
	}
	require.NoError(t, tx.SignEIP155(chainID, sender))
	s0.txChan <- tx

	require.Eventually(t, func() bool {
		b0, err0 := s0.Chain.AccountState.GetBalance(recvAddr)
		b1, err1 := s1.Chain.AccountState.GetBalance(recvAddr)
		return err0 == nil && err1 == nil && b0.Cmp(transferVal) == 0 && b1.Cmp(transferVal) == 0
	}, 5*time.Second, 100*time.Millisecond)

	// Late-joining follower syncs from s0
	s2, err := NewService(ServerOpts{
		ID:                "sync2",
		ChainID:           chainID,
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr2,
		SeedNodes:         []string{addr0},
		DataDir:           filepath.Join(dir, "node2"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         250 * time.Millisecond,
	})
	require.NoError(t, err)
	go s2.Start()

	require.Eventually(t, func() bool {
		b2, err2 := s2.Chain.AccountState.GetBalance(recvAddr)
		return err2 == nil && b2.Cmp(transferVal) == 0 && s2.Chain.Height() >= 4
	}, 6*time.Second, 100*time.Millisecond)

	savedHeight := s2.Chain.Height()
	s0.Stop()
	s1.Stop()
	s2.Stop()

	s2Restarted, err := NewService(ServerOpts{
		ID:         "sync2",
		ChainID:    chainID,
		Logger:     log.NewNopLogger(),
		ListenAddr: freeTCPAddr(t),
		DataDir:    filepath.Join(dir, "node2"),
		Genesis:    genesis,
		Validators: validators,
	})
	require.NoError(t, err)
	defer s2Restarted.Stop()

	assert.Equal(t, savedHeight, s2Restarted.Chain.Height())
	recvBal, err := s2Restarted.Chain.AccountState.GetBalance(recvAddr)
	require.NoError(t, err)
	assert.Equal(t, transferVal, recvBal)
}

func TestEthereumJSONRPCEndpoints(t *testing.T) {
	genesis := DefaultGenesisBlock()
	sender := crypto.NewPrivateKeyFromSeed("rpc-sender")
	receiver := crypto.NewPrivateKeyFromSeed("rpc-receiver")
	senderAddr := sender.PublicKey().Address()
	recvAddr := receiver.PublicKey().Address()
	chainID := big.NewInt(13370)

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	bc, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:  log.NewNopLogger(),
		Genesis: genesis,
		Store:   core.NewMemoryStore(),
		ChainID: chainID,
		GenesisAllocation: map[types.Address]*big.Int{
			senderAddr: new(big.Int).Mul(big.NewInt(50), oneCoin),
		},
	})
	require.NoError(t, err)

	txChan := make(chan *core.Transaction, 16)
	svcAPI := api.NewServerAPI(api.ServerConfig{
		Logger:       log.NewNopLogger(),
		NodeID:       "test-rpc",
		ChainName:    "duanBlock Testnet",
		NativeSymbol: "DUAN",
		FaucetKey:    &sender,
	}, bc, txChan)

	rpcHandler := handlers.NewEthRPCHandler(svcAPI)
	e := echo.New()

	// 1. Batch RPC: eth_chainId + eth_getBalance
	batchPayload := fmt.Sprintf(`[
		{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]},
		{"jsonrpc":"2.0","id":2,"method":"eth_getBalance","params":["%s","latest"]}
	]`, senderAddr.Hex())
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(batchPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	require.NoError(t, rpcHandler.HandleRPC(e.NewContext(req, rec)))
	assert.Equal(t, http.StatusOK, rec.Code)

	var batchResp []map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &batchResp))
	require.Len(t, batchResp, 2)
	assert.Equal(t, "0x343a", batchResp[0]["result"])

	// 2. eth_sendRawTransaction with EIP-155 tx
	tx := &core.Transaction{
		ChainID:  chainID,
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvAddr,
		Value:    oneCoin,
	}
	require.NoError(t, tx.SignEIP155(chainID, sender))
	sendPayload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "eth_sendRawTransaction",
		"params":  []string{"0x" + hex.EncodeToString(tx.RawBytes)},
	})
	req2 := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(sendPayload))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	require.NoError(t, rpcHandler.HandleRPC(e.NewContext(req2, rec2)))
	assert.Equal(t, http.StatusOK, rec2.Code)

	var sendResp map[string]any
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &sendResp))
	assert.Equal(t, tx.Hash(core.TxHasher{}).Hex(), sendResp["result"])
	assert.Len(t, txChan, 1)
}


func TestFaucetAntiFarmingLimits(t *testing.T) {
	genesis := DefaultGenesisBlock()
	faucetKey := crypto.NewPrivateKeyFromSeed("faucet-spam-test")
	richUser := crypto.GeneratePrivateKey().PublicKey().Address()
	user1 := crypto.GeneratePrivateKey().PublicKey().Address()
	user2 := crypto.GeneratePrivateKey().PublicKey().Address()
	chainID := big.NewInt(13370)

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	bc, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:      log.NewNopLogger(),
		Genesis:     genesis,
		Store:       core.NewMemoryStore(),
		ChainID:     chainID,
		MinGasPrice: big.NewInt(1_000_000_000),
		GenesisAllocation: map[types.Address]*big.Int{
			faucetKey.PublicKey().Address(): new(big.Int).Mul(big.NewInt(10_000), oneCoin),
			richUser:                        new(big.Int).Mul(big.NewInt(25), oneCoin),
		},
	})
	require.NoError(t, err)

	txChan := make(chan *core.Transaction, 16)
	svcAPI := api.NewServerAPI(api.ServerConfig{
		Logger:       log.NewNopLogger(),
		NodeID:       "test-faucet",
		ChainName:    "duanBlock Testnet",
		NativeSymbol: "DUAN",
		FaucetKey:    &faucetKey,
	}, bc, txChan)

	h := handlers.NewBlockHandler(svcAPI)
	e := echo.New()

	// 1. Wallet already holding >= 20 DUAN is rejected
	reqRich := httptest.NewRequest(http.MethodPost, "/faucet", strings.NewReader(fmt.Sprintf(`{"address":"%s"}`, richUser.Hex())))
	reqRich.Header.Set("Content-Type", "application/json")
	reqRich.RemoteAddr = "10.0.0.1:1234"
	recRich := httptest.NewRecorder()
	require.NoError(t, h.HandleFaucet(e.NewContext(reqRich, recRich)))
	assert.Equal(t, http.StatusTooManyRequests, recRich.Code)

	// 2. Fresh user1 from IP 10.0.0.2 succeeds with 20 DUAN
	req1 := httptest.NewRequest(http.MethodPost, "/faucet", strings.NewReader(fmt.Sprintf(`{"address":"%s"}`, user1.Hex())))
	req1.Header.Set("Content-Type", "application/json")
	req1.RemoteAddr = "10.0.0.2:1234"
	rec1 := httptest.NewRecorder()
	require.NoError(t, h.HandleFaucet(e.NewContext(req1, rec1)))
	assert.Equal(t, http.StatusAccepted, rec1.Code)
	assert.Contains(t, rec1.Body.String(), "20 DUAN")

	// 3. Different wallet user2 from SAME IP 10.0.0.2 within 60s is blocked by IP cooldown
	req2 := httptest.NewRequest(http.MethodPost, "/faucet", strings.NewReader(fmt.Sprintf(`{"address":"%s"}`, user2.Hex())))
	req2.Header.Set("Content-Type", "application/json")
	req2.RemoteAddr = "10.0.0.2:5678"
	rec2 := httptest.NewRecorder()
	require.NoError(t, h.HandleFaucet(e.NewContext(req2, rec2)))
	assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "IP cooldown")
}
