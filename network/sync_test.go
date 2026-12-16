package network

import (
	"fmt"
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

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func TestPoAClusterBlockProductionSyncAndDiskRestart(t *testing.T) {
	dir := t.TempDir()
	val0 := crypto.NewPrivateKeyFromSeed("sync-test-val-0")
	val1 := crypto.NewPrivateKeyFromSeed("sync-test-val-1")
	validators := []crypto.PublicKey{val0.PublicKey(), val1.PublicKey()}
	genesis := DefaultGenesisBlock()

	sender := crypto.NewPrivateKeyFromSeed("sync-test-sender")
	receiver := crypto.NewPrivateKeyFromSeed("sync-test-receiver")
	alloc := map[types.Address]uint64{
		sender.PublicKey().Address(): 1000,
	}

	addr0 := freeTCPAddr(t)
	addr1 := freeTCPAddr(t)
	addr2 := freeTCPAddr(t)

	s0, err := NewService(ServerOpts{
		ID:                "val0",
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr0,
		SeedNodes:         []string{addr1},
		DataDir:           filepath.Join(dir, "node0"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         200 * time.Millisecond,
		PrivateKey:        &val0,
	})
	require.NoError(t, err)

	s1, err := NewService(ServerOpts{
		ID:                "val1",
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr1,
		SeedNodes:         []string{addr0},
		DataDir:           filepath.Join(dir, "node1"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         200 * time.Millisecond,
		PrivateKey:        &val1,
	})
	require.NoError(t, err)

	go s0.Start()
	go s1.Start()

	// Wait for at least 3 blocks produced via PoA round-robin
	require.Eventually(t, func() bool {
		return s0.Chain.Height() >= 3 && s1.Chain.Height() >= 3
	}, 6*time.Second, 100*time.Millisecond, fmt.Sprintf("heights s0=%d s1=%d", s0.Chain.Height(), s1.Chain.Height()))

	// Submit a transfer tx and wait for confirmation on both validators
	tx := &core.Transaction{
		To:    receiver.PublicKey(),
		Value: 250,
		Nonce: 0,
	}
	require.NoError(t, tx.Sign(sender))
	s0.txChan <- tx

	require.Eventually(t, func() bool {
		b0, err0 := s0.Chain.AccountState.GetBalance(receiver.PublicKey().Address())
		b1, err1 := s1.Chain.AccountState.GetBalance(receiver.PublicKey().Address())
		return err0 == nil && err1 == nil && b0 == 250 && b1 == 250
	}, 5*time.Second, 100*time.Millisecond)

	// Start a late-joining follower node and verify it syncs blocks and state from s0
	s2, err := NewService(ServerOpts{
		ID:                "sync2",
		Logger:            log.NewNopLogger(),
		ListenAddr:        addr2,
		SeedNodes:         []string{addr0},
		DataDir:           filepath.Join(dir, "node2"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        validators,
		BlockTime:         200 * time.Millisecond,
		PrivateKey:        nil,
	})
	require.NoError(t, err)
	go s2.Start()

	require.Eventually(t, func() bool {
		b2, err2 := s2.Chain.AccountState.GetBalance(receiver.PublicKey().Address())
		return err2 == nil && b2 == 250 && s2.Chain.Height() >= 3
	}, 6*time.Second, 100*time.Millisecond)

	// Stop all nodes cleanly and verify s2 restarts from disk with persisted state intact
	savedHeight := s2.Chain.Height()
	s0.Stop()
	s1.Stop()
	s2.Stop()

	s2Restarted, err := NewService(ServerOpts{
		ID:         "sync2",
		Logger:     log.NewNopLogger(),
		ListenAddr: freeTCPAddr(t),
		DataDir:    filepath.Join(dir, "node2"),
		Genesis:    genesis,
		Validators: validators,
	})
	require.NoError(t, err)
	defer s2Restarted.Stop()

	assert.Equal(t, savedHeight, s2Restarted.Chain.Height())
	recvBal, err := s2Restarted.Chain.AccountState.GetBalance(receiver.PublicKey().Address())
	require.NoError(t, err)
	assert.Equal(t, uint64(250), recvBal)
}
