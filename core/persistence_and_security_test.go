package core

import (
	"math/big"
	"path/filepath"
	"testing"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func TestTxHasherCoversAllFields(t *testing.T) {
	sender := crypto.GeneratePrivateKey()
	receiver := crypto.GeneratePrivateKey()
	attacker := crypto.GeneratePrivateKey()
	recvAddr := receiver.PublicKey().Address()
	attAddr := attacker.PublicKey().Address()

	tx := &Transaction{
		To:       &recvAddr,
		Value:    big.NewInt(100),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21000,
	}
	require.NoError(t, tx.Sign(sender))
	require.NoError(t, tx.Verify())

	// Tamper Value -> signature verification fails
	txTamperValue := *tx
	txTamperValue.Value = big.NewInt(999999)
	assert.Error(t, txTamperValue.Verify())

	// Tamper To -> signature verification fails
	txTamperTo := *tx
	txTamperTo.To = &attAddr
	assert.Error(t, txTamperTo.Verify())

	// Tamper Nonce -> signature verification fails
	txTamperNonce := *tx
	txTamperNonce.Nonce = 42
	assert.Error(t, txTamperNonce.Verify())
}

func TestVMSafetyNoPanic(t *testing.T) {
	vm := NewVm([]byte{byte(InstrAdd)}, NewState())
	assert.ErrorIs(t, vm.Run(), ErrStackUnderflow)

	vmPushZero := NewVm([]byte{byte(InstrPushInt)}, NewState())
	assert.Error(t, vmPushZero.Run())

	vmDivZero := NewVm([]byte{0x04, byte(InstrPushInt), 0x00, byte(InstrPushInt), byte(InstrDiv)}, NewState())
	assert.ErrorIs(t, vmDivZero.Run(), ErrDivisionByZero)
}

func TestEIP1559DecodeAndERC20TokenFactoryPersistence(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "chain.db")

	val0 := crypto.NewPrivateKeyFromSeed("test-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("test-val-1")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()}

	genesisKey := crypto.NewPrivateKeyFromSeed("test-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, err := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1000}, nil)
	require.NoError(t, err)
	require.NoError(t, genesis.Sign(genesisKey))

	sender := crypto.NewPrivateKeyFromSeed("test-sender")
	receiver := crypto.NewPrivateKeyFromSeed("test-receiver")
	senderAddr := sender.PublicKey().Address()
	recvAddr := receiver.PublicKey().Address()

	initialBal := new(big.Int).Mul(big.NewInt(100), big.NewInt(1e18))
	alloc := map[types.Address]*big.Int{
		senderAddr: initialBal,
	}

	store1, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc1, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store1,
		Validators:        validators,
		GenesisAllocation: alloc,
		ChainID:           big.NewInt(13370),
	})
	require.NoError(t, err)

	// Block 1 (val1): create an ERC-20 token via TokenFactoryAddress
	totalSupply := new(big.Int).Mul(big.NewInt(1_000_000), big.NewInt(1e18))
	factoryAddr := TokenFactoryAddress
	txCreateTok := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factoryAddr,
		Value:    big.NewInt(0),
		Data:     EncodeCreateTokenCalldata("TeamCoin", "TMC", 18, totalSupply),
	}
	require.NoError(t, txCreateTok.Sign(sender))

	decodedCreate, err := DecodeRawEthTransaction(txCreateTok.RawBytes)
	require.NoError(t, err)
	assert.Equal(t, senderAddr, decodedCreate.From())

	h0, err := bc1.GetHeader(0)
	require.NoError(t, err)
	b1, err := NewBlockFormPreHeader(h0, []*Transaction{decodedCreate})
	require.NoError(t, err)
	require.NoError(t, b1.Sign(val1))
	require.NoError(t, bc1.AddBlock(b1))

	expectedTokenAddr := ComputeContractAddress(senderAddr, 0)
	tokInfo, ok := bc1.TokenState.GetToken(expectedTokenAddr)
	require.True(t, ok)
	assert.Equal(t, "TeamCoin", tokInfo.Name)
	assert.Equal(t, "TMC", tokInfo.Symbol)

	// Block 2 (val0): transfer 250 TMC from sender to receiver via ERC-20 transfer()
	transferAmt := new(big.Int).Mul(big.NewInt(250), big.NewInt(1e18))
	txTokTransfer := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 80_000,
		To:       &expectedTokenAddr,
		Value:    big.NewInt(0),
		Data:     EncodeERC20TransferCalldata(recvAddr, transferAmt),
	}
	require.NoError(t, txTokTransfer.Sign(sender))

	// Also verify eth_call balanceOf works
	callRes, err := bc1.TokenState.SimulateEthCall(expectedTokenAddr, append(SelBalanceOf[:], ABIEncodeAddress(senderAddr)...))
	require.NoError(t, err)
	balOut, err := ABIDecodeUint256(callRes)
	require.NoError(t, err)
	assert.Equal(t, totalSupply, balOut)

	h1, err := bc1.GetHeader(1)
	require.NoError(t, err)
	b2, err := NewBlockFormPreHeader(h1, []*Transaction{txTokTransfer})
	require.NoError(t, err)
	require.NoError(t, b2.Sign(val0))
	require.NoError(t, bc1.AddBlock(b2))

	require.NoError(t, bc1.Close())

	// Reopen from disk and verify incremental persistence restored token + balances + receipts + logs
	store2, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc2, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:     log.NewNopLogger(),
		Genesis:    genesis,
		Store:      store2,
		Validators: validators,
		ChainID:    big.NewInt(13370),
	})
	require.NoError(t, err)
	defer bc2.Close()

	assert.Equal(t, uint32(2), bc2.Height())
	assert.Equal(t, uint64(2), bc2.AccountState.GetNonce(senderAddr))
	assert.Equal(t, transferAmt, bc2.TokenState.BalanceOf(expectedTokenAddr, recvAddr))

	rec, ok := bc2.GetTxReceipt(txTokTransfer.Hash(TxHasher{}))
	require.True(t, ok)
	assert.True(t, rec.Success)
	assert.Equal(t, "token_transfer", rec.Kind)
	assert.Len(t, rec.Logs, 1)
	assert.Equal(t, TopicTransfer, rec.Logs[0].Topics[0])

	// Address history index works
	recvTxs := bc2.GetAddressTxHashes(recvAddr)
	assert.Contains(t, recvTxs, txTokTransfer.Hash(TxHasher{}))
}


func TestAntiSpamControls(t *testing.T) {
	val0 := crypto.NewPrivateKeyFromSeed("spam-val-0")
	genesisKey := crypto.NewPrivateKeyFromSeed("spam-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, err := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1000}, nil)
	require.NoError(t, err)
	require.NoError(t, genesis.Sign(genesisKey))

	rich := crypto.GeneratePrivateKey()
	poor := crypto.GeneratePrivateKey()
	richAddr := rich.PublicKey().Address()
	poorAddr := poor.PublicKey().Address()

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	tenCoins := new(big.Int).Mul(big.NewInt(10), oneCoin)

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:         log.NewNopLogger(),
		Genesis:        genesis,
		Store:          NewMemoryStore(),
		Validators:     []crypto.PublicKey{val0.PublicKey()},
		ChainID:        big.NewInt(13370),
		MinGasPrice:    big.NewInt(1_000_000_000),
		TokenCreateFee: tenCoins,
		GenesisAllocation: map[types.Address]*big.Int{
			richAddr: new(big.Int).Mul(big.NewInt(25), oneCoin),
		},
	})
	require.NoError(t, err)

	// 1. Zero gasPrice must be rejected
	zeroGasTx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(0),
		GasLimit: 21_000,
		To:       &poorAddr,
		Value:    oneCoin,
	}
	require.NoError(t, zeroGasTx.SignEIP155(big.NewInt(13370), rich))
	assert.ErrorContains(t, bc.ValidateTxForPool(zeroGasTx), "below minimum")

	// 2. Zero-balance wallet must be rejected at pool validation
	poorTx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &richAddr,
		Value:    big.NewInt(1),
	}
	require.NoError(t, poorTx.SignEIP155(big.NewInt(13370), poor))
	assert.ErrorContains(t, bc.ValidateTxForPool(poorTx), "insufficient DUAN balance")

	// 3. Reserved symbol "DUAN" and duplicate symbols must fail
	factory := TokenFactoryAddress
	supply := new(big.Int).Mul(big.NewInt(1000), oneCoin)
	txReserved := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("Fake Duan", "duan", 18, supply),
	}
	require.NoError(t, txReserved.SignEIP155(big.NewInt(13370), rich))

	txValid := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("Alpha", "ALPHA", 18, supply),
	}
	require.NoError(t, txValid.SignEIP155(big.NewInt(13370), rich))

	h0, _ := bc.GetHeader(0)
	b1, err := NewBlockFormPreHeader(h0, []*Transaction{txReserved, txValid})
	require.NoError(t, err)
	require.NoError(t, b1.Sign(val0))
	require.NoError(t, bc.AddBlock(b1))

	recReserved, ok := bc.GetTxReceipt(txReserved.Hash(TxHasher{}))
	require.True(t, ok)
	assert.False(t, recReserved.Success)

	recValid, ok := bc.GetTxReceipt(txValid.Hash(TxHasher{}))
	require.True(t, ok)
	assert.True(t, recValid.Success)

	// Duplicate case-insensitive symbol "alpha" in block 2 must also fail
	txDup := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("Alpha Clone", "alpha", 18, supply),
	}
	require.NoError(t, txDup.SignEIP155(big.NewInt(13370), rich))
	h1, _ := bc.GetHeader(1)
	b2, err := NewBlockFormPreHeader(h1, []*Transaction{txDup})
	require.NoError(t, err)
	require.NoError(t, b2.Sign(val0))
	require.NoError(t, bc.AddBlock(b2))

	recDup, ok := bc.GetTxReceipt(txDup.Hash(TxHasher{}))
	require.True(t, ok)
	assert.False(t, recDup.Success)
	assert.Contains(t, recDup.Error, "already exists")

	// Rich account should have spent 10 DUAN creation fee + gas for txValid (and gas for txDup rolled back? No, txDup rolled back!).
	richBal, err := bc.AccountState.GetBalance(richAddr)
	require.NoError(t, err)
	assert.True(t, richBal.Cmp(new(big.Int).Mul(big.NewInt(15), oneCoin)) < 0)
}
