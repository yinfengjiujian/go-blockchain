package core

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
	bolt "go.etcd.io/bbolt"
)

var (
	bucketBlocks        = []byte("blocks")
	bucketHeightIndex   = []byte("height_index")
	bucketTxIndex       = []byte("tx_index")
	bucketAddressTxs    = []byte("address_txs")
	bucketLogs          = []byte("logs")
	bucketMeta          = []byte("meta")
	bucketAccounts      = []byte("accounts")
	bucketTokens        = []byte("tokens")
	bucketTokenBalances = []byte("token_balances")
	bucketAllowances    = []byte("allowances")
	bucketCollections   = []byte("collections")
	bucketMints         = []byte("mints")
	bucketContractState = []byte("contract_state")

	metaLatestHeight = []byte("latest_height")
	metaGenesisHash  = []byte("genesis_hash")
)

type EthLog struct {
	Address     types.Address
	Topics      []types.Hash
	Data        []byte
	BlockHeight uint32
	BlockHash   types.Hash
	TxHash      types.Hash
	TxIndex     uint32
	LogIndex    uint32
}

// TxReceipt records the execution outcome and Ethereum-style logs of a transaction.
type TxReceipt struct {
	TxHash          types.Hash
	TxIndex         uint32
	BlockHeight     uint32
	BlockHash       types.Hash
	From            types.Address
	To              *types.Address
	ContractAddress *types.Address
	Value           *big.Int
	GasUsed         uint64
	EffectiveGas    *big.Int
	Success         bool
	Error           string
	Kind            string
	Summary         string
	Logs            []EthLog
}

// StoredCollection binds an NFT collection transaction to its creator public key.
type StoredCollection struct {
	Tx    CollectionTx
	Owner crypto.PublicKey
}

type storedTxRecord struct {
	Tx      *Transaction
	Receipt TxReceipt
}

// StateDelta holds only the state mutations produced by a single block for incremental disk commits.
type StateDelta struct {
	Accounts      map[types.Address]Account
	Tokens        []TokenInfo
	TokenBalances map[TokenBalanceKey]*big.Int
	Allowances    map[TokenAllowanceKey]*big.Int
	Collections   map[types.Hash]*StoredCollection
	Mints         map[types.Hash]*MintTx
	ContractKV    map[string][]byte
	AddressTxs    map[types.Address][]types.Hash
	Logs          []EthLog
}

func NewStateDelta() *StateDelta {
	return &StateDelta{
		Accounts:      make(map[types.Address]Account),
		TokenBalances: make(map[TokenBalanceKey]*big.Int),
		Allowances:    make(map[TokenAllowanceKey]*big.Int),
		Collections:   make(map[types.Hash]*StoredCollection),
		Mints:         make(map[types.Hash]*MintTx),
		ContractKV:    make(map[string][]byte),
		AddressTxs:    make(map[types.Address][]types.Hash),
	}
}

// PersistedChainData holds the full chain and world state loaded from disk.
type PersistedChainData struct {
	HasData       bool
	GenesisHash   types.Hash
	Blocks        []*Block
	Receipts      map[types.Hash]*TxReceipt
	AddressTxs    map[types.Address][]types.Hash
	Logs          []EthLog
	Accounts      map[types.Address]Account
	Tokens        map[types.Address]*TokenInfo
	TokenBalances map[TokenBalanceKey]*big.Int
	Allowances    map[TokenAllowanceKey]*big.Int
	Collections   map[types.Hash]*StoredCollection
	Mints         map[types.Hash]*MintTx
	ContractKV    map[string][]byte
}

// Storage persists blocks, transaction indices, logs, and world state.
type Storage interface {
	Put(b *Block) error
	CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error
	LoadAll() (*PersistedChainData, error)
	Close() error
}

// MemoryStore is a no-op in-memory Storage implementation used for lightweight unit tests.
type MemoryStore struct{}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

func (s *MemoryStore) Put(b *Block) error {
	return nil
}

func (s *MemoryStore) CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error {
	return nil
}

func (s *MemoryStore) LoadAll() (*PersistedChainData, error) {
	return &PersistedChainData{HasData: false}, nil
}

func (s *MemoryStore) Close() error {
	return nil
}

// BoltStore persists all blockchain blocks, indices, and world state incrementally into a bbolt database.
type BoltStore struct {
	db   *bolt.DB
	path string
}

// NewBoltStore opens or creates a bbolt database at dbPath and ensures all buckets exist.
func NewBoltStore(dbPath string) (*BoltStore, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create db dir %s: %w", dir, err)
	}

	db, err := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open bbolt db %s: %w", dbPath, err)
	}

	err = db.Update(func(tx *bolt.Tx) error {
		buckets := [][]byte{
			bucketBlocks,
			bucketHeightIndex,
			bucketTxIndex,
			bucketAddressTxs,
			bucketLogs,
			bucketMeta,
			bucketAccounts,
			bucketTokens,
			bucketTokenBalances,
			bucketAllowances,
			bucketCollections,
			bucketMints,
			bucketContractState,
		}
		for _, name := range buckets {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	return &BoltStore{db: db, path: dbPath}, nil
}

func (s *BoltStore) Path() string {
	return s.path
}

func (s *BoltStore) Put(b *Block) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return s.putBlockInTx(tx, b)
	})
}

func (s *BoltStore) putBlockInTx(tx *bolt.Tx, b *Block) error {
	blockHash := b.HashBlock(BlockHasher{})
	buf := &bytes.Buffer{}
	if err := b.Encode(NewGobBlockEncoder(buf)); err != nil {
		return fmt.Errorf("encode block %d: %w", b.Height, err)
	}

	if err := tx.Bucket(bucketBlocks).Put(blockHash.ToSlice(), buf.Bytes()); err != nil {
		return err
	}

	var heightKey [4]byte
	binary.BigEndian.PutUint32(heightKey[:], b.Height)
	if err := tx.Bucket(bucketHeightIndex).Put(heightKey[:], blockHash.ToSlice()); err != nil {
		return err
	}

	meta := tx.Bucket(bucketMeta)
	if err := meta.Put(metaLatestHeight, heightKey[:]); err != nil {
		return err
	}
	if b.Height == 0 {
		if err := meta.Put(metaGenesisHash, blockHash.ToSlice()); err != nil {
			return err
		}
	}
	return nil
}

// CommitBlock atomically and incrementally writes a block, its tx receipts/logs, and only dirty state entries.
func (s *BoltStore) CommitBlock(b *Block, receipts []TxReceipt, delta *StateDelta) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if err := s.putBlockInTx(tx, b); err != nil {
			return err
		}

		txBucket := tx.Bucket(bucketTxIndex)
		receiptByHash := make(map[types.Hash]TxReceipt, len(receipts))
		for _, r := range receipts {
			receiptByHash[r.TxHash] = r
		}
		for _, tr := range b.Transactions {
			txHash := tr.Hash(TxHasher{})
			rec := storedTxRecord{
				Tx:      tr,
				Receipt: receiptByHash[txHash],
			}
			encoded, err := gobEncode(rec)
			if err != nil {
				return err
			}
			if err := txBucket.Put(txHash.ToSlice(), encoded); err != nil {
				return err
			}
		}

		if delta == nil {
			return nil
		}

		// Incrementally persist address -> tx history index
		addrTxBkt := tx.Bucket(bucketAddressTxs)
		for addr, hashes := range delta.AddressTxs {
			var existing []types.Hash
			if raw := addrTxBkt.Get(addr.ToSlice()); len(raw) > 0 {
				if err := gobDecode(raw, &existing); err != nil {
					return err
				}
			}
			existing = append(existing, hashes...)
			encoded, err := gobEncode(existing)
			if err != nil {
				return err
			}
			if err := addrTxBkt.Put(addr.ToSlice(), encoded); err != nil {
				return err
			}
		}

		// Persist emitted logs keyed by blockHeight(4B) || logIndex(4B)
		logsBkt := tx.Bucket(bucketLogs)
		for _, lg := range delta.Logs {
			var logKey [8]byte
			binary.BigEndian.PutUint32(logKey[0:4], lg.BlockHeight)
			binary.BigEndian.PutUint32(logKey[4:8], lg.LogIndex)
			encoded, err := gobEncode(lg)
			if err != nil {
				return err
			}
			if err := logsBkt.Put(logKey[:], encoded); err != nil {
				return err
			}
		}

		accBkt := tx.Bucket(bucketAccounts)
		for addr, acc := range delta.Accounts {
			encoded, err := gobEncode(acc)
			if err != nil {
				return err
			}
			if err := accBkt.Put(addr.ToSlice(), encoded); err != nil {
				return err
			}
		}

		tokBkt := tx.Bucket(bucketTokens)
		for _, tok := range delta.Tokens {
			encoded, err := gobEncode(tok)
			if err != nil {
				return err
			}
			if err := tokBkt.Put(tok.Address.ToSlice(), encoded); err != nil {
				return err
			}
		}

		tokBalBkt := tx.Bucket(bucketTokenBalances)
		for key, bal := range delta.TokenBalances {
			var k [40]byte
			copy(k[0:20], key.Token[:])
			copy(k[20:40], key.Owner[:])
			if err := tokBalBkt.Put(k[:], bal.Bytes()); err != nil {
				return err
			}
		}

		allowBkt := tx.Bucket(bucketAllowances)
		for key, amt := range delta.Allowances {
			var k [60]byte
			copy(k[0:20], key.Token[:])
			copy(k[20:40], key.Owner[:])
			copy(k[40:60], key.Spender[:])
			if err := allowBkt.Put(k[:], amt.Bytes()); err != nil {
				return err
			}
		}

		colBkt := tx.Bucket(bucketCollections)
		for h, col := range delta.Collections {
			encoded, err := gobEncode(col)
			if err != nil {
				return err
			}
			if err := colBkt.Put(h.ToSlice(), encoded); err != nil {
				return err
			}
		}

		mintBkt := tx.Bucket(bucketMints)
		for h, mint := range delta.Mints {
			encoded, err := gobEncode(mint)
			if err != nil {
				return err
			}
			if err := mintBkt.Put(h.ToSlice(), encoded); err != nil {
				return err
			}
		}

		csBkt := tx.Bucket(bucketContractState)
		for k, v := range delta.ContractKV {
			if err := csBkt.Put([]byte(k), v); err != nil {
				return err
			}
		}

		return nil
	})
}

func (s *BoltStore) LoadAll() (*PersistedChainData, error) {
	data := &PersistedChainData{
		Receipts:      make(map[types.Hash]*TxReceipt),
		AddressTxs:    make(map[types.Address][]types.Hash),
		Accounts:      make(map[types.Address]Account),
		Tokens:        make(map[types.Address]*TokenInfo),
		TokenBalances: make(map[TokenBalanceKey]*big.Int),
		Allowances:    make(map[TokenAllowanceKey]*big.Int),
		Collections:   make(map[types.Hash]*StoredCollection),
		Mints:         make(map[types.Hash]*MintTx),
		ContractKV:    make(map[string][]byte),
	}

	err := s.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(bucketMeta)
		latestBytes := meta.Get(metaLatestHeight)
		if len(latestBytes) != 4 {
			return nil
		}
		latestHeight := binary.BigEndian.Uint32(latestBytes)

		genesisBytes := meta.Get(metaGenesisHash)
		if len(genesisBytes) == 32 {
			gHash, err := types.HashFromBytes(genesisBytes)
			if err != nil {
				return err
			}
			data.GenesisHash = gHash
		}

		data.HasData = true
		heightIdx := tx.Bucket(bucketHeightIndex)
		blocksBkt := tx.Bucket(bucketBlocks)

		data.Blocks = make([]*Block, 0, latestHeight+1)
		for h := uint32(0); h <= latestHeight; h++ {
			var hKey [4]byte
			binary.BigEndian.PutUint32(hKey[:], h)
			hashBytes := heightIdx.Get(hKey[:])
			if len(hashBytes) != 32 {
				return fmt.Errorf("missing height index for height %d", h)
			}
			rawBlock := blocksBkt.Get(hashBytes)
			if len(rawBlock) == 0 {
				return fmt.Errorf("missing block data at height %d", h)
			}
			b := new(Block)
			if err := b.Decode(NewGobBlockDecoder(bytes.NewReader(rawBlock))); err != nil {
				return fmt.Errorf("decode block at height %d: %w", h, err)
			}
			data.Blocks = append(data.Blocks, b)
		}

		if err := tx.Bucket(bucketTxIndex).ForEach(func(k, v []byte) error {
			txHash, err := types.HashFromBytes(k)
			if err != nil {
				return err
			}
			var rec storedTxRecord
			if err := gobDecode(v, &rec); err != nil {
				return err
			}
			r := rec.Receipt
			data.Receipts[txHash] = &r
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketAddressTxs).ForEach(func(k, v []byte) error {
			if len(k) != 20 {
				return nil
			}
			addr := types.AddressFromBytes(k)
			var hashes []types.Hash
			if err := gobDecode(v, &hashes); err != nil {
				return err
			}
			data.AddressTxs[addr] = hashes
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketLogs).ForEach(func(k, v []byte) error {
			var lg EthLog
			if err := gobDecode(v, &lg); err != nil {
				return err
			}
			data.Logs = append(data.Logs, lg)
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketAccounts).ForEach(func(k, v []byte) error {
			if len(k) != 20 {
				return fmt.Errorf("invalid account key length %d", len(k))
			}
			addr := types.AddressFromBytes(k)
			var acc Account
			if err := gobDecode(v, &acc); err != nil {
				return err
			}
			data.Accounts[addr] = acc
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketTokens).ForEach(func(k, v []byte) error {
			if len(k) != 20 {
				return nil
			}
			addr := types.AddressFromBytes(k)
			var tok TokenInfo
			if err := gobDecode(v, &tok); err != nil {
				return err
			}
			data.Tokens[addr] = &tok
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketTokenBalances).ForEach(func(k, v []byte) error {
			if len(k) != 40 {
				return nil
			}
			key := TokenBalanceKey{
				Token: types.AddressFromBytes(k[0:20]),
				Owner: types.AddressFromBytes(k[20:40]),
			}
			data.TokenBalances[key] = new(big.Int).SetBytes(v)
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketAllowances).ForEach(func(k, v []byte) error {
			if len(k) != 60 {
				return nil
			}
			key := TokenAllowanceKey{
				Token:   types.AddressFromBytes(k[0:20]),
				Owner:   types.AddressFromBytes(k[20:40]),
				Spender: types.AddressFromBytes(k[40:60]),
			}
			data.Allowances[key] = new(big.Int).SetBytes(v)
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketCollections).ForEach(func(k, v []byte) error {
			h, err := types.HashFromBytes(k)
			if err != nil {
				return err
			}
			var col StoredCollection
			if err := gobDecode(v, &col); err != nil {
				return err
			}
			data.Collections[h] = &col
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketMints).ForEach(func(k, v []byte) error {
			h, err := types.HashFromBytes(k)
			if err != nil {
				return err
			}
			var mint MintTx
			if err := gobDecode(v, &mint); err != nil {
				return err
			}
			data.Mints[h] = &mint
			return nil
		}); err != nil {
			return err
		}

		if err := tx.Bucket(bucketContractState).ForEach(func(k, v []byte) error {
			valCopy := make([]byte, len(v))
			copy(valCopy, v)
			data.ContractKV[string(k)] = valCopy
			return nil
		}); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return data, nil
}

func (s *BoltStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func gobEncode(v any) ([]byte, error) {
	buf := &bytes.Buffer{}
	if err := gob.NewEncoder(buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gobDecode(data []byte, dst any) error {
	return gob.NewDecoder(bytes.NewReader(data)).Decode(dst)
}
