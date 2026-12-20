package network

import (
	"math/big"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

func addSyntheticBlock(t *testing.T, bc *core.BlockChain, val crypto.PrivateKey, ts int64, txs []*core.Transaction) *core.Block {
	t.Helper()
	prev, err := bc.GetHeader(bc.Height())
	require.NoError(t, err)
	dataHash, err := core.CalculateDataHash(txs)
	require.NoError(t, err)
	b, err := core.NewBlock(&core.Header{
		Version:       1,
		DataHash:      dataHash,
		PrevBlockHash: core.BlockHasher{}.Hash(prev),
		Timestamp:     ts,
		Height:        prev.Height + 1,
	}, txs)
	require.NoError(t, err)
	require.NoError(t, b.Sign(val))
	require.NoError(t, bc.AddBlock(b))
	return b
}

func TestForkDetectionAndAutomaticReorg(t *testing.T) {
	dir := t.TempDir()
	val0 := crypto.NewPrivateKeyFromSeed("net-reorg-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("net-reorg-val-1")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()}
	genesis := DefaultGenesisBlock()
	chainID := big.NewInt(13370)
	blockTime := 200 * time.Millisecond

	sender := crypto.NewPrivateKeyFromSeed("net-reorg-sender")
	recvA := crypto.NewPrivateKeyFromSeed("net-reorg-recv-a").PublicKey().Address()
	recvB := crypto.NewPrivateKeyFromSeed("net-reorg-recv-b").PublicKey().Address()
	oneCoin := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	alloc := map[types.Address]*big.Int{
		sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(100), oneCoin),
	}

	addr0 := freeTCPAddr(t)
	addr1 := freeTCPAddr(t)

	// Pre-populate two diverged BoltStores sharing blocks 0..2, then diverging at height 3:
	// node0 has longer fork (height 6); node1 has shorter fork (height 3).
	db0, err := core.NewBoltStore(filepath.Join(dir, "node0", "chain.db"))
	require.NoError(t, err)
	bc0, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             db0,
		Validators:        validators,
		GenesisAllocation: alloc,
		ChainID:           chainID,
		BlockInterval:     blockTime,
	})
	require.NoError(t, err)

	db1, err := core.NewBoltStore(filepath.Join(dir, "node1", "chain.db"))
	require.NoError(t, err)
	bc1, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
		Logger:            log.NewNopLogger(),
		Genesis:           genesis,
		Store:             db1,
		Validators:        validators,
		GenesisAllocation: alloc,
		ChainID:           chainID,
		BlockInterval:     blockTime,
	})
	require.NoError(t, err)

	now := time.Now().UnixNano()
	b1 := addSyntheticBlock(t, bc0, val1, now-int64(10*time.Second), nil)
	require.NoError(t, bc1.AddBlock(b1))
	b2 := addSyntheticBlock(t, bc0, val0, b1.Timestamp+int64(blockTime), nil)
	require.NoError(t, bc1.AddBlock(b2))

	// node0 canonical fork: heights 3..6
	tx0 := &core.Transaction{
		ChainID:  chainID,
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvA,
		Value:    new(big.Int).Mul(big.NewInt(4), oneCoin),
	}
	require.NoError(t, tx0.SignEIP155(chainID, sender))
	b3Canonical := addSyntheticBlock(t, bc0, val1, b2.Timestamp+int64(blockTime), []*core.Transaction{tx0})
	b4Canonical := addSyntheticBlock(t, bc0, val0, b3Canonical.Timestamp+int64(blockTime), nil)
	b5Canonical := addSyntheticBlock(t, bc0, val1, b4Canonical.Timestamp+int64(blockTime), nil)
	b6Canonical := addSyntheticBlock(t, bc0, val0, b5Canonical.Timestamp+int64(blockTime), nil)
	_ = b6Canonical

	// node1 shorter fork: height 3 with different tx & timestamp
	tx1 := &core.Transaction{
		ChainID:  chainID,
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &recvB,
		Value:    new(big.Int).Mul(big.NewInt(9), oneCoin),
	}
	require.NoError(t, tx1.SignEIP155(chainID, sender))
	addSyntheticBlock(t, bc1, val0, b2.Timestamp+int64(3*blockTime), []*core.Transaction{tx1})

	require.NoError(t, bc0.Close())
	require.NoError(t, bc1.Close())

	// Start node0 (without validator key so height stays deterministic during catch-up check) and node1 (syncing from node0)
	s0, err := NewService(ServerOpts{
		ID:            "node0",
		ChainID:       chainID,
		Logger:        log.NewNopLogger(),
		ListenAddr:    addr0,
		DataDir:       filepath.Join(dir, "node0"),
		Genesis:       genesis,
		Validators:    validators,
		BlockTime:     blockTime,
	})
	require.NoError(t, err)
	defer s0.Stop()

	s1, err := NewService(ServerOpts{
		ID:            "node1",
		ChainID:       chainID,
		Logger:        log.NewNopLogger(),
		ListenAddr:    addr1,
		SeedNodes:     []string{addr0},
		DataDir:       filepath.Join(dir, "node1"),
		Genesis:       genesis,
		Validators:    validators,
		BlockTime:     blockTime,
	})
	require.NoError(t, err)
	defer s1.Stop()

	go s0.Start()
	go s1.Start()

	require.Eventually(t, func() bool {
		if s1.Chain.Height() != 6 {
			return false
		}
		blk0, err0 := s0.Chain.GetBlock(6)
		blk1, err1 := s1.Chain.GetBlock(6)
		if err0 != nil || err1 != nil {
			return false
		}
		return blk0.HashBlock(core.BlockHasher{}) == blk1.HashBlock(core.BlockHasher{})
	}, 8*time.Second, 100*time.Millisecond)

	balA, err := s1.Chain.AccountState.GetBalance(recvA)
	require.NoError(t, err)
	assert.Equal(t, new(big.Int).Mul(big.NewInt(4), oneCoin), balA)

	accB, ok := s1.Chain.AccountState.GetAccountReadOnly(recvB)
	assert.False(t, ok)
	assert.Equal(t, 0, accB.BalanceBig().Sign())
}

func TestRestartAtNonZeroHeightNoStampedeFork(t *testing.T) {
	dir := t.TempDir()
	val0 := crypto.NewPrivateKeyFromSeed("wake-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("wake-val-1")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()}
	genesis := DefaultGenesisBlock()
	chainID := big.NewInt(13370)
	blockTime := 250 * time.Millisecond

	// Pre-populate both nodes at height 3 with timestamps 1 hour in the past (simulating sleep/downtime)
	pastBase := time.Now().Add(-1 * time.Hour).UnixNano()
	for _, sub := range []string{"node0", "node1"} {
		db, err := core.NewBoltStore(filepath.Join(dir, sub, "chain.db"))
		require.NoError(t, err)
		bc, err := core.NewBlockChainWithConfig(core.BlockChainConfig{
			Logger:        log.NewNopLogger(),
			Genesis:       genesis,
			Store:         db,
			Validators:    validators,
			ChainID:       chainID,
			BlockInterval: blockTime,
		})
		require.NoError(t, err)
		b1 := addSyntheticBlock(t, bc, val1, pastBase, nil)
		b2 := addSyntheticBlock(t, bc, val0, b1.Timestamp+int64(blockTime), nil)
		_ = addSyntheticBlock(t, bc, val1, b2.Timestamp+int64(blockTime), nil)
		require.NoError(t, bc.Close())
	}

	addr0 := freeTCPAddr(t)
	addr1 := freeTCPAddr(t)

	s0, err := NewService(ServerOpts{
		ID:         "node0",
		ChainID:    chainID,
		Logger:     log.NewNopLogger(),
		ListenAddr: addr0,
		SeedNodes:  []string{addr1},
		DataDir:    filepath.Join(dir, "node0"),
		Genesis:    genesis,
		Validators: validators,
		BlockTime:  blockTime,
		PrivateKey: &val0,
	})
	require.NoError(t, err)
	defer s0.Stop()

	s1, err := NewService(ServerOpts{
		ID:         "node1",
		ChainID:    chainID,
		Logger:     log.NewNopLogger(),
		ListenAddr: addr1,
		SeedNodes:  []string{addr0},
		DataDir:    filepath.Join(dir, "node1"),
		Genesis:    genesis,
		Validators: validators,
		BlockTime:  blockTime,
		PrivateKey: &val1,
	})
	require.NoError(t, err)
	defer s1.Stop()

	go s0.Start()
	go s1.Start()

	require.Eventually(t, func() bool {
		return s0.Chain.Height() >= 7 && s1.Chain.Height() >= 7
	}, 8*time.Second, 100*time.Millisecond)

	// Both validators must stay on the exact same canonical chain
	for h := uint32(0); h <= 7; h++ {
		b0, err0 := s0.Chain.GetBlock(h)
		b1, err1 := s1.Chain.GetBlock(h)
		require.NoError(t, err0)
		require.NoError(t, err1)
		assert.Equal(t, b0.HashBlock(core.BlockHasher{}), b1.HashBlock(core.BlockHasher{}), "fork at height %d", h)
	}
}

func TestPeerHandshakeRejectsWrongChainIDAndGenesis(t *testing.T) {
	val0 := crypto.NewPrivateKeyFromSeed("hs-val-0")
	validators := []crypto.PublicKey{val0.PublicKey()}
	genesis := DefaultGenesisBlock()
	addr0 := freeTCPAddr(t)
	addrWrongChain := freeTCPAddr(t)

	s0, err := NewService(ServerOpts{
		ID:         "node-chain-a",
		ChainID:    big.NewInt(13370),
		Logger:     log.NewNopLogger(),
		ListenAddr: addr0,
		Genesis:    genesis,
		Validators: validators,
	})
	require.NoError(t, err)
	defer s0.Stop()

	sWrong, err := NewService(ServerOpts{
		ID:         "node-chain-b",
		ChainID:    big.NewInt(99999),
		Logger:     log.NewNopLogger(),
		ListenAddr: addrWrongChain,
		SeedNodes:  []string{addr0},
		Genesis:    genesis,
		Validators: validators,
	})
	require.NoError(t, err)
	defer sWrong.Stop()

	go s0.Start()
	go sWrong.Start()

	// Wait a short moment for handshake attempt, then verify neither node retains the incompatible peer
	time.Sleep(800 * time.Millisecond)

	s0.mu.RLock()
	peers0 := len(s0.peerMap)
	s0.mu.RUnlock()
	sWrong.mu.RLock()
	peersWrong := len(sWrong.peerMap)
	sWrong.mu.RUnlock()

	assert.Equal(t, 0, peers0)
	assert.Equal(t, 0, peersWrong)
}

func TestIsSyncingClearsWhenHighPeerDisconnects(t *testing.T) {
	val0 := crypto.NewPrivateKeyFromSeed("sync-clear-val-0")
	genesis := DefaultGenesisBlock()
	s, err := NewService(ServerOpts{
		ID:         "sync-clear-node",
		ChainID:    big.NewInt(13370),
		Logger:     log.NewNopLogger(),
		ListenAddr: freeTCPAddr(t),
		Genesis:    genesis,
		Validators: []crypto.PublicKey{val0.PublicKey()},
	})
	require.NoError(t, err)
	defer s.Stop()

	fakeAddr := &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 3000}
	s.mu.Lock()
	s.peerMap[fakeAddr] = &TCPPeer{}
	s.peerHeights[fakeAddr] = 999999
	s.syncTargets[fakeAddr.String()] = 999999
	s.mu.Unlock()

	assert.True(t, s.IsSyncing())

	s.dropPeer(fakeAddr)
	assert.False(t, s.IsSyncing())
}

func TestTxPoolRequeueAndO1SenderIndex(t *testing.T) {
	pool := NewTxPool(100)
	sender := crypto.NewPrivateKeyFromSeed("pool-o1-sender")
	recv := crypto.NewPrivateKeyFromSeed("pool-o1-recv").PublicKey().Address()
	chainID := big.NewInt(13370)

	makeTx := func(nonce uint64) *core.Transaction {
		tx := &core.Transaction{
			ChainID:  chainID,
			Nonce:    nonce,
			GasPrice: big.NewInt(1_000_000_000),
			GasLimit: 21_000,
			To:       &recv,
			Value:    big.NewInt(1),
		}
		require.NoError(t, tx.SignEIP155(chainID, sender))
		return tx
	}

	tx0 := makeTx(0)
	pool.Add(tx0)
	assert.Equal(t, 1, pool.PendingCount())

	// Simulate mining into an orphaned block (removed from pending, still in all)
	pool.RemovePending(tx0.Hash(core.TxHasher{}))
	assert.Equal(t, 0, pool.PendingCount())
	assert.True(t, pool.Contains(tx0.Hash(core.TxHasher{})))

	// Normal Add skips it due to all cache, while Requeue restores it into pending!
	pool.Add(tx0)
	assert.Equal(t, 0, pool.PendingCount())
	pool.Requeue(tx0)
	assert.Equal(t, 1, pool.PendingCount())

	// Verify per-sender cap of 20 pending txs
	for n := uint64(1); n <= 25; n++ {
		pool.Add(makeTx(n))
	}
	assert.Equal(t, 20, pool.PendingCount())

	// Verify PendingNonce walks consecutive nonces (0..19 -> 20) and stops at gaps
	assert.Equal(t, uint64(20), pool.PendingNonce(sender.PublicKey().Address(), 0))
	pool.RemovePending(tx0.Hash(core.TxHasher{}))
	assert.Equal(t, uint64(0), pool.PendingNonce(sender.PublicKey().Address(), 0))
	assert.Equal(t, uint64(20), pool.PendingNonce(sender.PublicKey().Address(), 1))
}
