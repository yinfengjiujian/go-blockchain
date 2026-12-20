package core

import (
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func buildSignedBlockAt(t *testing.T, prev *Header, ts int64, val crypto.PrivateKey, txs []*Transaction) *Block {
	t.Helper()
	dataHash, err := CalculateDataHash(txs)
	require.NoError(t, err)
	h := &Header{
		Version:       1,
		DataHash:      dataHash,
		PrevBlockHash: BlockHasher{}.Hash(prev),
		Timestamp:     ts,
		Height:        prev.Height + 1,
	}
	b, err := NewBlock(h, txs)
	require.NoError(t, err)
	require.NoError(t, b.Sign(val))
	return b
}

func TestBlockChainReorgAndBoltStorePersistence(t *testing.T) {
	dir := t.TempDir()
	dbPathA := filepath.Join(dir, "a.db")
	dbPathB := filepath.Join(dir, "b.db")

	val0 := crypto.NewPrivateKeyFromSeed("reorg-val-0")
	sender := crypto.NewPrivateKeyFromSeed("reorg-sender")
	receiverA := crypto.NewPrivateKeyFromSeed("reorg-recv-a").PublicKey().Address()
	receiverB := crypto.NewPrivateKeyFromSeed("reorg-recv-b").PublicKey().Address()
	senderAddr := sender.PublicKey().Address()

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	alloc := map[types.Address]*big.Int{
		senderAddr: new(big.Int).Mul(big.NewInt(100), oneCoin),
	}

	genesisKey := crypto.NewPrivateKeyFromSeed("reorg-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	storeA, err := NewBoltStore(dbPathA)
	require.NoError(t, err)
	bcA, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             storeA,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: alloc,
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Second,
		MinGasPrice:       big.NewInt(1_000_000_000),
		TokenCreateFee:    new(big.Int).Mul(big.NewInt(10), oneCoin),
	})
	require.NoError(t, err)

	storeB, err := NewBoltStore(dbPathB)
	require.NoError(t, err)
	bcB, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             storeB,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: alloc,
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Second,
		MinGasPrice:       big.NewInt(1_000_000_000),
		TokenCreateFee:    new(big.Int).Mul(big.NewInt(10), oneCoin),
	})
	require.NoError(t, err)
	defer bcB.Close()

	// Common blocks 1..2
	h0, _ := bcA.GetHeader(0)
	b1 := buildSignedBlockAt(t, h0, h0.Timestamp+int64(time.Second), val0, nil)
	require.NoError(t, bcA.AddBlock(b1))
	require.NoError(t, bcB.AddBlock(b1))

	txCommon := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &receiverA,
		Value:    new(big.Int).Mul(big.NewInt(2), oneCoin),
	}
	require.NoError(t, txCommon.SignEIP155(big.NewInt(13370), sender))
	b2 := buildSignedBlockAt(t, b1.Header, b1.Timestamp+int64(time.Second), val0, []*Transaction{txCommon})
	require.NoError(t, bcA.AddBlock(b2))
	require.NoError(t, bcB.AddBlock(b2))

	// Fork A (shorter): block 3 transfers 5 DUAN to receiverA
	txOrphan := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &receiverA,
		Value:    new(big.Int).Mul(big.NewInt(5), oneCoin),
	}
	require.NoError(t, txOrphan.SignEIP155(big.NewInt(13370), sender))
	b3A := buildSignedBlockAt(t, b2.Header, b2.Timestamp+int64(time.Second), val0, []*Transaction{txOrphan})
	require.NoError(t, bcA.AddBlock(b3A))

	// Fork B (longer): blocks 3, 4, 5 transfer 7 DUAN to receiverB + create ERC20 token
	txB3 := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &receiverB,
		Value:    new(big.Int).Mul(big.NewInt(7), oneCoin),
	}
	require.NoError(t, txB3.SignEIP155(big.NewInt(13370), sender))
	b3B := buildSignedBlockAt(t, b2.Header, b2.Timestamp+int64(2*time.Second), val0, []*Transaction{txB3})
	require.NoError(t, bcB.AddBlock(b3B))

	factory := TokenFactoryAddress
	supply := new(big.Int).Mul(big.NewInt(1000), oneCoin)
	txB4 := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    2,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("ForkToken", "FRK", 18, supply),
	}
	require.NoError(t, txB4.SignEIP155(big.NewInt(13370), sender))
	b4B := buildSignedBlockAt(t, b3B.Header, b3B.Timestamp+int64(time.Second), val0, []*Transaction{txB4})
	require.NoError(t, bcB.AddBlock(b4B))

	b5B := buildSignedBlockAt(t, b4B.Header, b4B.Timestamp+int64(time.Second), val0, nil)
	require.NoError(t, bcB.AddBlock(b5B))

	// Negative test: reorg to equal/shorter chain must fail and leave bcA untouched
	_, err = bcA.Reorg(2, []*Block{b3B})
	assert.Error(t, err)
	assert.Equal(t, uint32(3), bcA.Height())

	// Negative test: reorg with invalid block signature must fail and leave bcA untouched
	badB4 := buildSignedBlockAt(t, b3B.Header, b3B.Timestamp+int64(time.Second), sender, nil) // sender is not validator
	_, err = bcA.Reorg(2, []*Block{b3B, badB4})
	assert.Error(t, err)
	assert.Equal(t, uint32(3), bcA.Height())

	// Positive test: reorg bcA onto fork B from common ancestor 2
	orphaned, err := bcA.Reorg(2, []*Block{b3B, b4B, b5B})
	require.NoError(t, err)
	require.Len(t, orphaned, 1)
	assert.Equal(t, txOrphan.Hash(TxHasher{}), orphaned[0].Hash(TxHasher{}))

	assert.Equal(t, uint32(5), bcA.Height())
	gotB5, err := bcA.GetBlock(5)
	require.NoError(t, err)
	assert.Equal(t, b5B.HashBlock(BlockHasher{}), gotB5.HashBlock(BlockHasher{}))

	// Check state rollback & replay
	balA, err := bcA.AccountState.GetBalance(receiverA)
	require.NoError(t, err)
	assert.Equal(t, new(big.Int).Mul(big.NewInt(2), oneCoin), balA) // only block 2 tx, block 3A rolled back!

	balB, err := bcA.AccountState.GetBalance(receiverB)
	require.NoError(t, err)
	assert.Equal(t, new(big.Int).Mul(big.NewInt(7), oneCoin), balB)

	tokAddr := ComputeContractAddress(senderAddr, 2)
	tok, ok := bcA.TokenState.GetToken(tokAddr)
	require.True(t, ok)
	assert.Equal(t, "FRK", tok.Symbol)

	// Old orphaned tx must no longer exist in bcA's tx store
	_, err = bcA.GetTxByHash(txOrphan.Hash(TxHasher{}))
	assert.Error(t, err)

	// Re-open dbPathA from disk to verify BoltStore.ReplaceChain persisted atomically
	require.NoError(t, bcA.Close())
	storeReloaded, err := NewBoltStore(dbPathA)
	require.NoError(t, err)
	bcReloaded, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:        log.NewNopLogger(),
		Genesis:       genesis,
		Store:         storeReloaded,
		Validators:    []crypto.PublicKey{val0.PublicKey()},
		ChainID:       big.NewInt(13370),
		BlockInterval: time.Second,
	})
	require.NoError(t, err)
	defer bcReloaded.Close()

	assert.Equal(t, uint32(5), bcReloaded.Height())
	balBReloaded, err := bcReloaded.AccountState.GetBalance(receiverB)
	require.NoError(t, err)
	assert.Equal(t, new(big.Int).Mul(big.NewInt(7), oneCoin), balBReloaded)
	_, ok = bcReloaded.TokenState.GetToken(tokAddr)
	require.True(t, ok)
}

func TestFailedTxDoesNotPolluteBoltDelta(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "delta.db")

	val0 := crypto.NewPrivateKeyFromSeed("delta-val-0")
	sender := crypto.NewPrivateKeyFromSeed("delta-sender")
	senderAddr := sender.PublicKey().Address()

	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	// Exactly 10 DUAN: enough for tokenCreateFee (10 DUAN), NOT enough for gas fee (120,000 * 1 Gwei)!
	// So ExecuteFactoryCall mutates in-memory TokenState & txDelta, then gas debit fails!
	initialBal := new(big.Int).Mul(big.NewInt(10), oneCoin)

	genesisKey := crypto.NewPrivateKeyFromSeed("delta-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	store, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{senderAddr: initialBal},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Second,
		MinGasPrice:       big.NewInt(1_000_000_000),
		TokenCreateFee:    new(big.Int).Mul(big.NewInt(10), oneCoin),
	})
	require.NoError(t, err)

	factory := TokenFactoryAddress
	supply := new(big.Int).Mul(big.NewInt(500), oneCoin)
	failTx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("Ghost", "GHOST", 18, supply),
	}
	require.NoError(t, failTx.SignEIP155(big.NewInt(13370), sender))

	h0, _ := bc.GetHeader(0)
	b1 := buildSignedBlockAt(t, h0, h0.Timestamp+int64(time.Second), val0, []*Transaction{failTx})
	require.NoError(t, bc.AddBlock(b1))

	rec, ok := bc.GetTxReceipt(failTx.Hash(TxHasher{}))
	require.True(t, ok)
	assert.False(t, rec.Success)
	assert.Empty(t, bc.TokenState.ListTokens())

	bal, err := bc.AccountState.GetBalance(senderAddr)
	require.NoError(t, err)
	assert.Equal(t, initialBal, bal)
	require.NoError(t, bc.Close())

	// Reload from bbolt: ghost token must NOT exist on disk either!
	store2, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc2, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:        log.NewNopLogger(),
		Genesis:       genesis,
		Store:         store2,
		Validators:    []crypto.PublicKey{val0.PublicKey()},
		ChainID:       big.NewInt(13370),
		BlockInterval: time.Second,
	})
	require.NoError(t, err)
	defer bc2.Close()

	assert.Empty(t, bc2.TokenState.ListTokens())
	bal2, err := bc2.AccountState.GetBalance(senderAddr)
	require.NoError(t, err)
	assert.Equal(t, initialBal, bal2)
}

func TestVersion2StateAndReceiptsRootVerification(t *testing.T) {
	val0 := crypto.NewPrivateKeyFromSeed("v2-val-0")
	sender := crypto.NewPrivateKeyFromSeed("v2-sender")
	recv := crypto.NewPrivateKeyFromSeed("v2-recv").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	genesisKey := crypto.NewPrivateKeyFromSeed("v2-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             NewMemoryStore(),
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(50), oneCoin)},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Millisecond,
	})
	require.NoError(t, err)

	tx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recv,
		Value:    new(big.Int).Mul(big.NewInt(3), oneCoin),
	}
	require.NoError(t, tx.SignEIP155(big.NewInt(13370), sender))

	h0, _ := bc.GetHeader(0)
	b1, err := bc.BuildNextBlock(h0, []*Transaction{tx}, val0.PublicKey().Address())
	require.NoError(t, err)
	assert.Equal(t, uint32(2), b1.Header.Version)
	assert.False(t, b1.Header.StateRoot.IsZero())
	assert.False(t, b1.Header.ReceiptsRoot.IsZero())

	// Tampered StateRoot must be rejected even if re-signed by validator
	tampered, err := bc.BuildNextBlock(h0, []*Transaction{tx}, val0.PublicKey().Address())
	require.NoError(t, err)
	tampered.Header.StateRoot[0] ^= 0xff
	require.NoError(t, tampered.Sign(val0))
	err = bc.AddBlock(tampered)
	require.ErrorContains(t, err, "state root mismatch")
	assert.Equal(t, uint32(0), bc.Height())

	// Valid v2 block succeeds
	require.NoError(t, b1.Sign(val0))
	require.NoError(t, bc.AddBlock(b1))
	assert.Equal(t, uint32(1), bc.Height())
}

func TestColdHotStorageAndCheckpointReorg(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "coldhot.db")

	val0 := crypto.NewPrivateKeyFromSeed("ch-val-0")
	sender := crypto.NewPrivateKeyFromSeed("ch-sender")
	recv := crypto.NewPrivateKeyFromSeed("ch-recv").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	genesisKey := crypto.NewPrivateKeyFromSeed("ch-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	store, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(100), oneCoin)},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Millisecond,
	})
	require.NoError(t, err)

	// Produce blocks crossing CheckpointInterval (> hotBlockCacheLimit=256)
	cpH := CheckpointInterval
	totalBlocks := int(cpH) + 25
	ancestorH := cpH + 10
	forkEndH := int(cpH) + 35

	var coldTxHash types.Hash
	ts := genesis.Timestamp
	for i := 1; i <= totalBlocks; i++ {
		prev, _ := bc.GetHeader(bc.Height())
		var txs []*Transaction
		if i == 10 {
			tx := &Transaction{
				ChainID:  big.NewInt(13370),
				Nonce:    0,
				GasPrice: big.NewInt(1_000_000_000),
				GasLimit: 21_000,
				To:       &recv,
				Value:    oneCoin,
			}
			require.NoError(t, tx.SignEIP155(big.NewInt(13370), sender))
			coldTxHash = tx.Hash(TxHasher{})
			txs = []*Transaction{tx}
		}
		ts += int64(2 * time.Millisecond)
		b := buildSignedBlockAt(t, prev, ts, val0, txs)
		require.NoError(t, bc.AddBlock(b))
	}

	// Memory hot cache must be bounded while cold block & tx remain queryable from bbolt
	bc.lock.RLock()
	hotCount := len(bc.hotBlocks)
	bc.lock.RUnlock()
	assert.LessOrEqual(t, hotCount, int(hotBlockCacheLimit)+1)

	coldBlk, err := bc.GetBlock(10)
	require.NoError(t, err)
	assert.Equal(t, uint32(10), coldBlk.Height)
	coldTx, err := bc.GetTxByHash(coldTxHash)
	require.NoError(t, err)
	assert.Equal(t, coldTxHash, coldTx.Hash(TxHasher{}))

	// Checkpoint must exist at CheckpointInterval
	cp, err := store.GetLatestCheckpointBefore(ancestorH)
	require.NoError(t, err)
	require.NotNil(t, cp)
	assert.Equal(t, cpH, cp.Height)

	// Reorg from ancestor to a longer branch (replaying only 10 blocks from checkpoint)
	hAnc, err := bc.GetHeader(ancestorH)
	require.NoError(t, err)
	forkTs := hAnc.Timestamp + int64(10*time.Millisecond)
	var forkBlocks []*Block
	prevHdr := hAnc
	for h := int(ancestorH) + 1; h <= forkEndH; h++ {
		forkTs += int64(2 * time.Millisecond)
		b := buildSignedBlockAt(t, prevHdr, forkTs, val0, nil)
		forkBlocks = append(forkBlocks, b)
		prevHdr = b.Header
	}
	_, err = bc.Reorg(ancestorH, forkBlocks)
	require.NoError(t, err)
	assert.Equal(t, uint32(forkEndH), bc.Height())

	// Cold tx at block 10 must still be intact after tail reorg!
	_, err = bc.GetTxByHash(coldTxHash)
	require.NoError(t, err)
	require.NoError(t, bc.Close())

	// Restart from disk verifies startup loads only hot window + world state
	store2, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	bc2, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:        log.NewNopLogger(),
		Genesis:       genesis,
		Store:         store2,
		Validators:    []crypto.PublicKey{val0.PublicKey()},
		ChainID:       big.NewInt(13370),
		BlockInterval: time.Millisecond,
	})
	require.NoError(t, err)
	defer bc2.Close()

	assert.Equal(t, uint32(forkEndH), bc2.Height())
	bc2.lock.RLock()
	hotCount2 := len(bc2.hotBlocks)
	bc2.lock.RUnlock()
	assert.LessOrEqual(t, hotCount2, int(hotBlockCacheLimit)+1)
	bal, err := bc2.AccountState.GetBalance(recv)
	require.NoError(t, err)
	assert.Equal(t, oneCoin, bal)
}

func TestAssembleNextBlockAndZeroCopyStateRoot(t *testing.T) {
	val0 := crypto.NewPrivateKeyFromSeed("asm-val-0")
	sender := crypto.NewPrivateKeyFromSeed("asm-sender")
	recv := crypto.NewPrivateKeyFromSeed("asm-recv").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	genesisKey := crypto.NewPrivateKeyFromSeed("asm-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             NewMemoryStore(),
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(10), oneCoin)},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Millisecond,
		MinGasPrice:       big.NewInt(1_000_000_000),
	})
	require.NoError(t, err)

	// Confirm zero-copy streaming StateRoot matches snapshot ComputeStateRoot byte-for-byte
	toks, bals, allows := bc.TokenState.ExportState()
	legacyRoot := ComputeStateRoot(bc.AccountState.Snapshot(), toks, bals, allows, bc.collectionState, bc.mintState, bc.contractState.Snapshot())
	zeroCopyRoot := ComputeStateRootZeroCopy(bc.AccountState, bc.TokenState, bc.collectionState, bc.mintState, bc.contractState)
	assert.Equal(t, legacyRoot, zeroCopyRoot)

	// Valid tx (nonce 0), over-balance tx (nonce 1 -> dropped), future tx (nonce 2 -> skipped)
	txGood := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recv,
		Value:    oneCoin,
	}
	require.NoError(t, txGood.SignEIP155(big.NewInt(13370), sender))

	txBad := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recv,
		Value:    new(big.Int).Mul(big.NewInt(999), oneCoin),
	}
	require.NoError(t, txBad.SignEIP155(big.NewInt(13370), sender))

	txFuture := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    2,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recv,
		Value:    oneCoin,
	}
	require.NoError(t, txFuture.SignEIP155(big.NewInt(13370), sender))

	h0, _ := bc.GetHeader(0)
	blk, validTxs, dropHashes, err := bc.AssembleNextBlock(h0, []*Transaction{txGood, txBad, txFuture}, val0.PublicKey().Address())
	require.NoError(t, err)
	require.Len(t, validTxs, 1)
	assert.Equal(t, txGood.Hash(TxHasher{}), validTxs[0].Hash(TxHasher{}))
	require.Len(t, dropHashes, 1)
	assert.Equal(t, txBad.Hash(TxHasher{}), dropHashes[0])
	assert.Equal(t, uint32(2), blk.Header.Version)

	require.NoError(t, blk.Sign(val0))
	require.NoError(t, bc.AddBlock(blk))
	assert.Equal(t, uint32(1), bc.Height())

	// Verify O(1) append-only address_tx_idx stored the tx hash
	hashes := bc.GetAddressTxHashes(recv)
	require.Len(t, hashes, 1)
	assert.Equal(t, txGood.Hash(TxHasher{}), hashes[0])
}

func TestBoltStoreAddressTxIndexMergeAndReorgCleanup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "addridx.db")
	store, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	defer store.Close()

	val0 := crypto.NewPrivateKeyFromSeed("idx-val-0")
	sender := crypto.NewPrivateKeyFromSeed("idx-sender")
	recv := crypto.NewPrivateKeyFromSeed("idx-recv").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	genesisKey := crypto.NewPrivateKeyFromSeed("idx-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(50), oneCoin)},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Millisecond,
	})
	require.NoError(t, err)

	// Block 1 has tx1 (stored in new O(1) address_tx_idx)
	tx1 := &Transaction{ChainID: big.NewInt(13370), Nonce: 0, GasPrice: big.NewInt(1_000_000_000), GasLimit: 21_000, To: &recv, Value: oneCoin}
	require.NoError(t, tx1.SignEIP155(big.NewInt(13370), sender))
	h0, _ := bc.GetHeader(0)
	b1 := buildSignedBlockAt(t, h0, h0.Timestamp+int64(2*time.Millisecond), val0, []*Transaction{tx1})
	require.NoError(t, bc.AddBlock(b1))

	// Block 2 (will be orphaned) has tx2
	tx2 := &Transaction{ChainID: big.NewInt(13370), Nonce: 1, GasPrice: big.NewInt(1_000_000_000), GasLimit: 21_000, To: &recv, Value: oneCoin}
	require.NoError(t, tx2.SignEIP155(big.NewInt(13370), sender))
	b2Old := buildSignedBlockAt(t, b1.Header, b1.Timestamp+int64(2*time.Millisecond), val0, []*Transaction{tx2})
	require.NoError(t, bc.AddBlock(b2Old))

	assert.Len(t, bc.GetAddressTxHashes(recv), 2)

	// Reorg from ancestor 1 to empty blocks 2..3
	b2New := buildSignedBlockAt(t, b1.Header, b1.Timestamp+int64(4*time.Millisecond), val0, nil)
	b3New := buildSignedBlockAt(t, b2New.Header, b2New.Timestamp+int64(2*time.Millisecond), val0, nil)
	orphaned, err := bc.Reorg(1, []*Block{b2New, b3New})
	require.NoError(t, err)
	require.Len(t, orphaned, 1)

	got := bc.GetAddressTxHashes(recv)
	require.Len(t, got, 1)
	assert.Equal(t, tx1.Hash(TxHasher{}), got[0])
}

func TestReorgCleansParticipantTokenAddressIndexAndCompact(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "part.db")

	store, err := NewBoltStore(dbPath)
	require.NoError(t, err)

	val0 := crypto.NewPrivateKeyFromSeed("part-val-0")
	sender := crypto.NewPrivateKeyFromSeed("part-sender")
	senderAddr := sender.PublicKey().Address()
	erc20Recv := crypto.NewPrivateKeyFromSeed("part-erc20-recv").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

	genesisKey := crypto.NewPrivateKeyFromSeed("part-genesis")
	dataHash, _ := CalculateDataHash(nil)
	genesis, _ := NewBlock(&Header{Version: 1, DataHash: dataHash, Height: 0, Timestamp: 1700000000000000000}, nil)
	require.NoError(t, genesis.Sign(genesisKey))

	bc, err := NewBlockChainWithConfig(BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             store,
		Validators:        []crypto.PublicKey{val0.PublicKey()},
		GenesisAllocation: map[types.Address]*big.Int{senderAddr: new(big.Int).Mul(big.NewInt(100), oneCoin)},
		ChainID:           big.NewInt(13370),
		BlockInterval:     time.Millisecond,
		MinGasPrice:       big.NewInt(1_000_000_000),
		TokenCreateFee:    new(big.Int).Mul(big.NewInt(10), oneCoin),
	})
	require.NoError(t, err)

	// Block 1 creates token at deterministic address ComputeContractAddress(senderAddr, 0)
	factory := TokenFactoryAddress
	supply := new(big.Int).Mul(big.NewInt(1000), oneCoin)
	createTx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 150_000,
		To:       &factory,
		Data:     EncodeCreateTokenCalldata("PartCoin", "PART", 18, supply),
	}
	require.NoError(t, createTx.SignEIP155(big.NewInt(13370), sender))
	h0, _ := bc.GetHeader(0)
	b1 := buildSignedBlockAt(t, h0, h0.Timestamp+int64(2*time.Millisecond), val0, []*Transaction{createTx})
	require.NoError(t, bc.AddBlock(b1))

	tokAddr := ComputeContractAddress(senderAddr, 0)
	assert.Len(t, bc.GetAddressTxHashes(tokAddr), 1)

	// Block 2 (will be orphaned) sends ERC-20 tokens to erc20Recv
	xferTx := &Transaction{
		ChainID:  big.NewInt(13370),
		Nonce:    1,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 100_000,
		To:       &tokAddr,
		Data:     EncodeERC20TransferCalldata(erc20Recv, oneCoin),
	}
	require.NoError(t, xferTx.SignEIP155(big.NewInt(13370), sender))
	b2Old := buildSignedBlockAt(t, b1.Header, b1.Timestamp+int64(2*time.Millisecond), val0, []*Transaction{xferTx})
	require.NoError(t, bc.AddBlock(b2Old))

	// Both tokAddr and erc20Recv must have the ERC-20 transfer indexed
	assert.Len(t, bc.GetAddressTxHashes(tokAddr), 2)
	assert.Len(t, bc.GetAddressTxHashes(erc20Recv), 1)

	// Reorg from ancestor 1 to empty blocks 2..3
	b2New := buildSignedBlockAt(t, b1.Header, b1.Timestamp+int64(4*time.Millisecond), val0, nil)
	b3New := buildSignedBlockAt(t, b2New.Header, b2New.Timestamp+int64(2*time.Millisecond), val0, nil)
	_, err = bc.Reorg(1, []*Block{b2New, b3New})
	require.NoError(t, err)

	// ERC-20 recipient (which was NOT tx.To!) must have ZERO dangling hashes after reorg
	assert.Empty(t, bc.GetAddressTxHashes(erc20Recv))
	assert.Len(t, bc.GetAddressTxHashes(tokAddr), 1)

	// Verify offline CompactBoltDB preserves all data cleanly
	require.NoError(t, bc.Close())
	before, after, err := CompactBoltDB(dbPath)
	require.NoError(t, err)
	assert.Greater(t, before, int64(0))
	assert.LessOrEqual(t, after, before)

	reopened, err := NewBoltStore(dbPath)
	require.NoError(t, err)
	defer reopened.Close()
	reloadedHashes, err := reopened.GetAddressTxHashes(tokAddr)
	require.NoError(t, err)
	assert.Len(t, reloadedHashes, 1)
}
