package core

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"fmt"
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
	bucketMeta          = []byte("meta")
	bucketAccounts      = []byte("accounts")
	bucketCollections   = []byte("collections")
	bucketMints         = []byte("mints")
	bucketContractState = []byte("contract_state")

	metaLatestHeight = []byte("latest_height")
	metaGenesisHash  = []byte("genesis_hash")
)

// TxReceipt records the execution outcome of a transaction included in a block.
type TxReceipt struct {
	TxHash      types.Hash
	BlockHeight uint32
	BlockHash   types.Hash
	Success     bool
	Error       string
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

// PersistedChainData holds the full chain and world state loaded from disk.
type PersistedChainData struct {
	HasData     bool
	GenesisHash types.Hash
	Blocks      []*Block
	Receipts    map[types.Hash]*TxReceipt
	Accounts    map[types.Address]Account
	Collections map[types.Hash]*StoredCollection
	Mints       map[types.Hash]*MintTx
	ContractKV  map[string][]byte
}

// Storage persists blocks, transaction indices, and world state.
type Storage interface {
	Put(b *Block) error
	CommitBlock(
		b *Block,
		receipts []TxReceipt,
		accounts map[types.Address]Account,
		collections map[types.Hash]*StoredCollection,
		mints map[types.Hash]*MintTx,
		contractKV map[string][]byte,
	) error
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

func (s *MemoryStore) CommitBlock(
	b *Block,
	receipts []TxReceipt,
	accounts map[types.Address]Account,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) error {
	return nil
}

func (s *MemoryStore) LoadAll() (*PersistedChainData, error) {
	return &PersistedChainData{HasData: false}, nil
}

func (s *MemoryStore) Close() error {
	return nil
}

// BoltStore persists all blockchain blocks, indices, and world state into a bbolt database file.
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
			bucketMeta,
			bucketAccounts,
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

// CommitBlock atomically writes a block, its transaction records, and the updated world state to disk.
func (s *BoltStore) CommitBlock(
	b *Block,
	receipts []TxReceipt,
	accounts map[types.Address]Account,
	collections map[types.Hash]*StoredCollection,
	mints map[types.Hash]*MintTx,
	contractKV map[string][]byte,
) error {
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

		// Persist full world-state buckets atomically with the block.
		if err := replaceBucketWithMap(tx, bucketAccounts, func(bkt *bolt.Bucket) error {
			for addr, acc := range accounts {
				encoded, err := gobEncode(acc)
				if err != nil {
					return err
				}
				if err := bkt.Put(addr.ToSlice(), encoded); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}

		if err := replaceBucketWithMap(tx, bucketCollections, func(bkt *bolt.Bucket) error {
			for h, col := range collections {
				encoded, err := gobEncode(col)
				if err != nil {
					return err
				}
				if err := bkt.Put(h.ToSlice(), encoded); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}

		if err := replaceBucketWithMap(tx, bucketMints, func(bkt *bolt.Bucket) error {
			for h, mint := range mints {
				encoded, err := gobEncode(mint)
				if err != nil {
					return err
				}
				if err := bkt.Put(h.ToSlice(), encoded); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}

		if err := replaceBucketWithMap(tx, bucketContractState, func(bkt *bolt.Bucket) error {
			for k, v := range contractKV {
				if err := bkt.Put([]byte(k), v); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}

		return nil
	})
}

func replaceBucketWithMap(tx *bolt.Tx, name []byte, populate func(*bolt.Bucket) error) error {
	if err := tx.DeleteBucket(name); err != nil && err != bolt.ErrBucketNotFound {
		return err
	}
	bkt, err := tx.CreateBucket(name)
	if err != nil {
		return err
	}
	return populate(bkt)
}

func (s *BoltStore) LoadAll() (*PersistedChainData, error) {
	data := &PersistedChainData{
		Receipts:    make(map[types.Hash]*TxReceipt),
		Accounts:    make(map[types.Address]Account),
		Collections: make(map[types.Hash]*StoredCollection),
		Mints:       make(map[types.Hash]*MintTx),
		ContractKV:  make(map[string][]byte),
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
