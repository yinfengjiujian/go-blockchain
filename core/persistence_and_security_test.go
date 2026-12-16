package core

import (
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

	tx := &Transaction{
		To:    receiver.PublicKey(),
		Value: 100,
		Nonce: 0,
	}
	require.NoError(t, tx.Sign(sender))
	require.NoError(t, tx.Verify())

	// Tamper Value -> signature verification must fail
	txTamperValue := *tx
	txTamperValue.Value = 999999
	assert.Error(t, txTamperValue.Verify())

	// Tamper To -> signature verification must fail
	txTamperTo := *tx
	txTamperTo.To = attacker.PublicKey()
	assert.Error(t, txTamperTo.Verify())

	// Tamper Nonce -> signature verification must fail
	txTamperNonce := *tx
	txTamperNonce.Nonce = 42
	assert.Error(t, txTamperNonce.Verify())
}

func TestVMSafetyNoPanic(t *testing.T) {
	// Empty stack underflow
	vm := NewVm([]byte{byte(InstrAdd)}, NewState())
	assert.ErrorIs(t, vm.Run(), ErrStackUnderflow)

	// Push at ip 0
	vmPushZero := NewVm([]byte{byte(InstrPushInt)}, NewState())
	assert.Error(t, vmPushZero.Run())

	// Divide by zero
	vmDivZero := NewVm([]byte{0x04, byte(InstrPushInt), 0x00, byte(InstrPushInt), byte(InstrDiv)}, NewState())
	assert.ErrorIs(t, vmDivZero.Run(), ErrDivisionByZero)
}

func TestBoltStorePersistenceAndRecovery(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "chain.db")

	val0 := crypto.NewPrivateKeyFromSeed("test-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("test-val-1")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()}

	genesisKey := crypto.NewPrivateKeyFromSeed("test-genesis")
	genesis, err := NewBlock(&Header{Version: 1, Height: 0, Timestamp: 1000}, nil)
	require.NoError(t, err)
	require.NoError(t, genesis.Sign(genesisKey))

	sender := crypto.NewPrivateKeyFromSeed("test-sender")
	receiver := crypto.NewPrivateKeyFromSeed("test-receiver")
	alloc := map[types.Address]uint64{
		sender.PublicKey().Address(): 5000,
	}

	store1, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc1, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store1,
		Validators:        validators,
		GenesisAllocation: alloc,
	})
	require.NoError(t, err)

	// Block 1 (expected validator: val1 since 1 % 2 == 1)
	// Include a transfer tx, a collection tx, and a VM store tx.
	txTransfer := &Transaction{
		To:    receiver.PublicKey(),
		Value: 300,
		Nonce: 0,
	}
	require.NoError(t, txTransfer.Sign(sender))

	txCol := &Transaction{
		Type:  TxTypeCollection,
		Nonce: 1,
		Data:  []byte{0x05, byte(InstrPushInt), 0x4b, byte(InstrPushByte), 0x01, byte(InstrPushInt), byte(InstrPack), byte(InstrStore)},
		TxInner: CollectionTx{
			Fee:      100,
			MetaData: []byte("persisted-collection"),
		},
	}
	require.NoError(t, txCol.Sign(sender))

	h0, err := bc1.GetHeader(0)
	require.NoError(t, err)
	b1, err := NewBlockFormPreHeader(h0, []*Transaction{txTransfer, txCol})
	require.NoError(t, err)

	// Wrong validator (val0 instead of val1) must be rejected
	require.NoError(t, b1.Sign(val0))
	assert.Error(t, bc1.AddBlock(b1))

	// Correct validator (val1) succeeds and persists to disk
	require.NoError(t, b1.Sign(val1))
	require.NoError(t, bc1.AddBlock(b1))

	// Block 2 (val0): mint NFT under the persisted collection
	colHash := txCol.Hash(TxHasher{})
	nftHash := types.RandomHash()
	txMint := &Transaction{
		Type:  TxTypeMint,
		Nonce: 2,
		TxInner: MintTx{
			Fee:             50,
			NFT:             nftHash,
			Collection:      colHash,
			MetaData:        []byte(`{"tier":"gold"}`),
			CollectionOwner: sender.PublicKey(),
		},
	}
	require.NoError(t, txMint.Sign(sender))

	h1, err := bc1.GetHeader(1)
	require.NoError(t, err)
	b2, err := NewBlockFormPreHeader(h1, []*Transaction{txMint})
	require.NoError(t, err)
	require.NoError(t, b2.Sign(val0))
	require.NoError(t, bc1.AddBlock(b2))

	require.NoError(t, bc1.Close())

	// Reopen from disk with a brand new BlockChain instance (no GenesisAllocation applied again!)
	store2, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc2, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:     log.NewNopLogger(),
		Genesis:    genesis,
		Store:      store2,
		Validators: validators,
	})
	require.NoError(t, err)
	defer bc2.Close()

	assert.Equal(t, uint32(2), bc2.Height())

	senderBal, err := bc2.AccountState.GetBalance(sender.PublicKey().Address())
	require.NoError(t, err)
	assert.Equal(t, uint64(5000-300-100-50), senderBal)
	assert.Equal(t, uint64(3), bc2.AccountState.GetNonce(sender.PublicKey().Address()))

	recvBal, err := bc2.AccountState.GetBalance(receiver.PublicKey().Address())
	require.NoError(t, err)
	assert.Equal(t, uint64(300), recvBal)

	_, ok := bc2.GetCollection(colHash)
	assert.True(t, ok)

	_, ok = bc2.GetMint(nftHash)
	assert.True(t, ok)

	vmVal, err := bc2.contractState.Get([]byte("K"))
	require.NoError(t, err)
	assert.Equal(t, int64(5), deserializeInt64(vmVal))

	rec, ok := bc2.GetTxReceipt(txTransfer.Hash(TxHasher{}))
	assert.True(t, ok)
	assert.True(t, rec.Success)
	assert.Equal(t, uint32(1), rec.BlockHeight)
}
