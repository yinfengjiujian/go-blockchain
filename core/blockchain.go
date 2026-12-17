package core

import (
	"bytes"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/go-kit/log"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/types"
)

const (
	GasTransfer      uint64 = 21_000
	GasERC20Transfer uint64 = 65_000
	GasCreateToken   uint64 = 120_000
	GasContractCall  uint64 = 50_000
)

type BlockChainConfig struct {
	Logger            log.Logger
	Genesis           *Block
	Store             Storage
	Validators        []crypto.PublicKey
	GenesisAllocation map[types.Address]*big.Int
	ChainID           *big.Int
	BlockInterval     time.Duration
	MinGasPrice       *big.Int
	TokenCreateFee    *big.Int
}

type BlockChain struct {
	logger          log.Logger
	chainID         *big.Int
	blockInterval   time.Duration
	minGasPrice     *big.Int
	tokenCreateFee  *big.Int
	headers         []*Header
	blocks          []*Block
	store           Storage
	validator       Validator
	validators      []crypto.PublicKey
	blockStore      map[types.Hash]*Block
	txStore         map[types.Hash]*Transaction
	txReceipts      map[types.Hash]*TxReceipt
	addressTxs      map[types.Address][]types.Hash
	logs            []EthLog
	AccountState    *AccountState
	TokenState      *TokenState
	collectionState map[types.Hash]*StoredCollection
	mintState       map[types.Hash]*MintTx
	mintedNFTs      map[types.Hash]*MintTx
	lock            sync.RWMutex
	stateLock       sync.RWMutex
	contractState   *State
}

func NewBlockChain(logger log.Logger, genesis *Block) (*BlockChain, error) {
	return NewBlockChainWithConfig(BlockChainConfig{
		Logger:  logger,
		Genesis: genesis,
		Store:   NewMemoryStore(),
	})
}

func NewBlockChainWithConfig(cfg BlockChainConfig) (*BlockChain, error) {
	if cfg.Store == nil {
		cfg.Store = NewMemoryStore()
	}
	if cfg.Logger == nil {
		cfg.Logger = log.NewNopLogger()
	}
	chainID := cfg.ChainID
	if chainID == nil || chainID.Sign() <= 0 {
		chainID = big.NewInt(13370)
	}
	blockInterval := cfg.BlockInterval
	if blockInterval <= 0 {
		blockInterval = 2 * time.Second
	}

	minGasPrice := big.NewInt(0)
	if cfg.MinGasPrice != nil && cfg.MinGasPrice.Sign() > 0 {
		minGasPrice = new(big.Int).Set(cfg.MinGasPrice)
	}
	tokenCreateFee := big.NewInt(0)
	if cfg.TokenCreateFee != nil && cfg.TokenCreateFee.Sign() > 0 {
		tokenCreateFee = new(big.Int).Set(cfg.TokenCreateFee)
	}

	accountState := NewAccountState()
	tokenState := NewTokenState()
	bc := &BlockChain{
		chainID:         new(big.Int).Set(chainID),
		blockInterval:   blockInterval,
		minGasPrice:     minGasPrice,
		tokenCreateFee:  tokenCreateFee,
		headers:         []*Header{},
		blocks:          []*Block{},
		store:           cfg.Store,
		logger:          cfg.Logger,
		validators:      cfg.Validators,
		contractState:   NewState(),
		blockStore:      make(map[types.Hash]*Block),
		txStore:         make(map[types.Hash]*Transaction),
		txReceipts:      make(map[types.Hash]*TxReceipt),
		addressTxs:      make(map[types.Address][]types.Hash),
		AccountState:    accountState,
		TokenState:      tokenState,
		collectionState: make(map[types.Hash]*StoredCollection),
		mintState:       make(map[types.Hash]*MintTx),
		mintedNFTs:      make(map[types.Hash]*MintTx),
	}
	bc.validator = NewBlockValidator(bc)

	persisted, err := cfg.Store.LoadAll()
	if err != nil {
		return nil, fmt.Errorf("load persisted chain: %w", err)
	}

	if persisted != nil && persisted.HasData {
		expectedGenesisHash := cfg.Genesis.HashBlock(BlockHasher{})
		if persisted.GenesisHash != expectedGenesisHash {
			return nil, fmt.Errorf("genesis hash mismatch: disk=%s config=%s", persisted.GenesisHash.Hex(), expectedGenesisHash.Hex())
		}
		bc.restoreFromPersisted(persisted)
		bc.logger.Log(
			"msg", "restored blockchain from disk",
			"height", bc.Height(),
			"blocks", len(bc.blocks),
			"txs", len(bc.txStore),
			"tokens", len(bc.TokenState.ListTokens()),
		)
		return bc, nil
	}

	coinbase := crypto.PublicKey{}
	accountState.CreateAccount(coinbase.Address())
	for addr, bal := range cfg.GenesisAllocation {
		accountState.SetBalance(addr, bal)
	}

	if err := bc.addBlockWithoutValidation(cfg.Genesis); err != nil {
		return nil, err
	}

	return bc, nil
}

func (bc *BlockChain) restoreFromPersisted(p *PersistedChainData) {
	bc.AccountState.Restore(p.Accounts)
	bc.TokenState.Load(p.Tokens, p.TokenBalances, p.Allowances)
	bc.contractState.Restore(p.ContractKV)
	bc.collectionState = p.Collections
	if bc.collectionState == nil {
		bc.collectionState = make(map[types.Hash]*StoredCollection)
	}
	bc.mintState = p.Mints
	if bc.mintState == nil {
		bc.mintState = make(map[types.Hash]*MintTx)
	}
	bc.mintedNFTs = make(map[types.Hash]*MintTx, len(bc.mintState))
	for _, mint := range bc.mintState {
		bc.mintedNFTs[mint.NFT] = mint
	}
	bc.txReceipts = p.Receipts
	if bc.txReceipts == nil {
		bc.txReceipts = make(map[types.Hash]*TxReceipt)
	}
	bc.addressTxs = p.AddressTxs
	if bc.addressTxs == nil {
		bc.addressTxs = make(map[types.Address][]types.Hash)
	}
	bc.logs = p.Logs

	for _, b := range p.Blocks {
		bc.headers = append(bc.headers, b.Header)
		bc.blocks = append(bc.blocks, b)
		bc.blockStore[b.HashBlock(BlockHasher{})] = b
		for _, tx := range b.Transactions {
			bc.txStore[tx.Hash(TxHasher{})] = tx
		}
	}
}

func (bc *BlockChain) Close() error {
	if bc.store != nil {
		return bc.store.Close()
	}
	return nil
}

func (bc *BlockChain) ChainID() *big.Int {
	return new(big.Int).Set(bc.chainID)
}

func (bc *BlockChain) BlockInterval() time.Duration {
	return bc.blockInterval
}

func (bc *BlockChain) MinGasPrice() *big.Int {
	return new(big.Int).Set(bc.minGasPrice)
}

func (bc *BlockChain) TokenCreateFee() *big.Int {
	return new(big.Int).Set(bc.tokenCreateFee)
}

func (bc *BlockChain) SetValidator(v Validator) {
	bc.validator = v
}

// ExpectedValidator returns the primary PoA validator key for the given block height.
func (bc *BlockChain) ExpectedValidator(height uint32) (crypto.PublicKey, bool) {
	if len(bc.validators) == 0 {
		return nil, false
	}
	return bc.validators[int(height)%len(bc.validators)], true
}

// ValidatorSlotOffset returns the caller's turn offset (0 = primary, 1..N-1 = backup) or -1 if not a validator.
func (bc *BlockChain) ValidatorSlotOffset(height uint32, pub crypto.PublicKey) int {
	if len(bc.validators) == 0 {
		return 0
	}
	primaryIdx := int(height) % len(bc.validators)
	for offset := 0; offset < len(bc.validators); offset++ {
		if bytes.Equal(bc.validators[(primaryIdx+offset)%len(bc.validators)], pub) {
			return offset
		}
	}
	return -1
}

func (bc *BlockChain) Validators() []crypto.PublicKey {
	return bc.validators
}

func (bc *BlockChain) AddBlock(b *Block) error {
	if err := bc.validator.ValidateBlock(b); err != nil {
		return err
	}
	return bc.addBlockWithoutValidation(b)
}

func (bc *BlockChain) GetBlockByHash(hash types.Hash) (*Block, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	block, ok := bc.blockStore[hash]
	if !ok {
		return nil, fmt.Errorf("block with hash (%s) not found", hash.Hex())
	}
	return block, nil
}

func (bc *BlockChain) GetTxByHash(hash types.Hash) (*Transaction, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	tx, ok := bc.txStore[hash]
	if !ok {
		return nil, fmt.Errorf("transaction with hash (%s) not found", hash.Hex())
	}
	return tx, nil
}

func (bc *BlockChain) GetTxReceipt(hash types.Hash) (*TxReceipt, bool) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	r, ok := bc.txReceipts[hash]
	if !ok {
		return nil, false
	}
	copied := *r
	return &copied, true
}

func (bc *BlockChain) GetAddressTxHashes(addr types.Address) []types.Hash {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	src := bc.addressTxs[addr]
	out := make([]types.Hash, len(src))
	copy(out, src)
	return out
}

func (bc *BlockChain) GetLogs(fromBlock, toBlock uint32, addrFilter *types.Address, topic0Filter *types.Hash) []EthLog {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	out := make([]EthLog, 0)
	for _, lg := range bc.logs {
		if lg.BlockHeight < fromBlock || lg.BlockHeight > toBlock {
			continue
		}
		if addrFilter != nil && lg.Address != *addrFilter {
			continue
		}
		if topic0Filter != nil {
			if len(lg.Topics) == 0 || lg.Topics[0] != *topic0Filter {
				continue
			}
		}
		out = append(out, lg)
	}
	return out
}

func (bc *BlockChain) GetCollection(hash types.Hash) (*StoredCollection, bool) {
	bc.stateLock.RLock()
	defer bc.stateLock.RUnlock()
	col, ok := bc.collectionState[hash]
	return col, ok
}

func (bc *BlockChain) GetMint(hash types.Hash) (*MintTx, bool) {
	bc.stateLock.RLock()
	defer bc.stateLock.RUnlock()
	if m, ok := bc.mintState[hash]; ok {
		return m, true
	}
	if m, ok := bc.mintedNFTs[hash]; ok {
		return m, true
	}
	return nil, false
}

func (bc *BlockChain) GetBlock(height uint32) (*Block, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	if len(bc.blocks) == 0 || height > uint32(len(bc.blocks)-1) {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	return bc.blocks[height], nil
}

func (bc *BlockChain) GetHeader(height uint32) (*Header, error) {
	bc.lock.RLock()
	defer bc.lock.RUnlock()

	if len(bc.headers) == 0 || height > uint32(len(bc.headers)-1) {
		return nil, fmt.Errorf("given height (%d) too high", height)
	}

	return bc.headers[height], nil
}

func (bc *BlockChain) HasBlock(height uint32) bool {
	return height <= bc.Height()
}

func (bc *BlockChain) Height() uint32 {
	bc.lock.RLock()
	defer bc.lock.RUnlock()
	if len(bc.headers) == 0 {
		return 0
	}
	return uint32(len(bc.headers) - 1)
}

func (bc *BlockChain) ValidateTxForPool(tx *Transaction) error {
	if err := tx.Verify(); err != nil {
		return err
	}
	if tx.ChainID != nil && tx.ChainID.Sign() > 0 && tx.ChainID.Cmp(bc.chainID) != 0 {
		return fmt.Errorf("wrong chainID: got %s, want %s", tx.ChainID.String(), bc.chainID.String())
	}
	if len(tx.Data) > 64*1024 {
		return fmt.Errorf("transaction calldata exceeds 64KB limit")
	}
	sender := tx.From()
	expected := bc.AccountState.GetNonce(sender)
	if tx.Nonce < expected {
		return fmt.Errorf("stale transaction nonce %d < account nonce %d", tx.Nonce, expected)
	}

	effGas := tx.EffectiveGasPrice(bc.minGasPrice)
	if bc.minGasPrice.Sign() > 0 && effGas.Cmp(bc.minGasPrice) < 0 {
		return fmt.Errorf("gasPrice %s below minimum %s", effGas.String(), bc.minGasPrice.String())
	}

	requiredGas := GasTransfer
	extraFee := big.NewInt(0)
	if tx.To != nil && *tx.To == TokenFactoryAddress {
		requiredGas = GasCreateToken
		extraFee = bc.tokenCreateFee
	} else if tx.To != nil && bc.TokenState.IsTokenContract(*tx.To) {
		requiredGas = GasERC20Transfer
	}
	if tx.GasLimit > 0 && tx.GasLimit < requiredGas {
		return fmt.Errorf("gas limit %d too low, minimum %d", tx.GasLimit, requiredGas)
	}

	minGasCost := new(big.Int).Mul(new(big.Int).SetUint64(requiredGas), effGas)
	totalMinCost := new(big.Int).Add(tx.ValueBig(), minGasCost)
	totalMinCost.Add(totalMinCost, extraFee)

	acc, _ := bc.AccountState.GetAccountReadOnly(sender)
	if acc.BalanceBig().Cmp(totalMinCost) < 0 {
		return fmt.Errorf("insufficient DUAN balance: have %s, need at least %s",
			formatTokenUnits(acc.BalanceBig(), 18), formatTokenUnits(totalMinCost, 18))
	}
	return nil
}

// FilterExecutableTxs dry-runs candidate transactions against a state snapshot
// and returns executable transactions along with permanently invalid tx hashes to drop.
func (bc *BlockChain) FilterExecutableTxs(candidates []*Transaction, blockHeight uint32, validatorAddr types.Address) (executable []*Transaction, drop []types.Hash) {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	fullSnap := bc.snapshotWorldState()
	defer bc.restoreWorldState(fullSnap)

	executable = make([]*Transaction, 0, len(candidates))
	for _, tx := range candidates {
		txHash := tx.Hash(TxHasher{})
		expectedNonce := bc.AccountState.GetNonce(tx.From())
		if tx.Nonce > expectedNonce {
			continue
		}
		if tx.Nonce < expectedNonce {
			drop = append(drop, txHash)
			continue
		}

		txSnap := bc.snapshotWorldState()
		if _, err := bc.executeTransaction(tx, blockHeight, types.Hash{}, validatorAddr, nil); err != nil {
			bc.restoreWorldState(txSnap)
			drop = append(drop, txHash)
			bc.logger.Log("msg", "dropping invalid/failed tx during block assembly", "hash", txHash.Hex(), "err", err)
			continue
		}
		executable = append(executable, tx)
	}
	return executable, drop
}

type worldStateSnapshot struct {
	accounts    map[types.Address]Account
	tokens      tokenStateSnapshot
	collections map[types.Hash]*StoredCollection
	mints       map[types.Hash]*MintTx
	mintedNFTs  map[types.Hash]*MintTx
	contractKV  map[string][]byte
}

func (bc *BlockChain) snapshotWorldState() worldStateSnapshot {
	cols := make(map[types.Hash]*StoredCollection, len(bc.collectionState))
	for k, v := range bc.collectionState {
		copied := *v
		cols[k] = &copied
	}
	mints := make(map[types.Hash]*MintTx, len(bc.mintState))
	for k, v := range bc.mintState {
		copied := *v
		mints[k] = &copied
	}
	nfts := make(map[types.Hash]*MintTx, len(bc.mintedNFTs))
	for k, v := range bc.mintedNFTs {
		copied := *v
		nfts[k] = &copied
	}
	return worldStateSnapshot{
		accounts:    bc.AccountState.Snapshot(),
		tokens:      bc.TokenState.Snapshot(),
		collections: cols,
		mints:       mints,
		mintedNFTs:  nfts,
		contractKV:  bc.contractState.Snapshot(),
	}
}

func (bc *BlockChain) restoreWorldState(s worldStateSnapshot) {
	bc.AccountState.Restore(s.accounts)
	bc.TokenState.Restore(s.tokens)
	bc.collectionState = s.collections
	bc.mintState = s.mints
	bc.mintedNFTs = s.mintedNFTs
	bc.contractState.Restore(s.contractKV)
}

func (bc *BlockChain) handleNativeNFT(tx *Transaction, delta *StateDelta) error {
	hash := tx.Hash(TxHasher{})
	sender := tx.From()

	switch t := tx.TxInner.(type) {
	case CollectionTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative collection fee %d", t.Fee)
		}
		if _, exists := bc.collectionState[hash]; exists {
			return fmt.Errorf("collection (%s) already exists", hash.Hex())
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(sender, new(big.Int).SetInt64(t.Fee)); err != nil {
				return err
			}
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
					delta.Accounts[sender] = acc
				}
			}
		}
		col := &StoredCollection{Tx: t, Owner: tx.Form}
		bc.collectionState[hash] = col
		if delta != nil {
			delta.Collections[hash] = col
		}
		bc.logger.Log("msg", "created new NFT collection", "hash", hash.Hex(), "owner", sender.Hex())

	case MintTx:
		if t.Fee < 0 {
			return fmt.Errorf("negative mint fee %d", t.Fee)
		}
		col, ok := bc.collectionState[t.Collection]
		if !ok {
			return fmt.Errorf("collection (%s) does not exist on the blockchain", t.Collection.Hex())
		}
		if !bytes.Equal(col.Owner, tx.Form) {
			return fmt.Errorf("sender (%s) is not owner (%s) of collection (%s)",
				sender.Hex(), col.Owner.Address().Hex(), t.Collection.Hex())
		}
		if _, exists := bc.mintedNFTs[t.NFT]; exists {
			return fmt.Errorf("NFT (%s) already minted", t.NFT.Hex())
		}
		if t.Fee > 0 {
			if err := bc.AccountState.Debit(sender, new(big.Int).SetInt64(t.Fee)); err != nil {
				return err
			}
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
					delta.Accounts[sender] = acc
				}
			}
		}
		copied := t
		bc.mintState[hash] = &copied
		bc.mintedNFTs[t.NFT] = &copied
		if delta != nil {
			delta.Mints[hash] = &copied
		}
		bc.logger.Log("msg", "created new NFT mint", "NFT", t.NFT.Hex(), "collection", t.Collection.Hex())

	default:
		return fmt.Errorf("unsupported tx type %v", t)
	}

	return nil
}

type txExecResult struct {
	Kind            string
	Summary         string
	GasUsed         uint64
	EffectiveGas    *big.Int
	ContractAddress *types.Address
	Logs            []EthLog
	Participants    []types.Address
}

func (bc *BlockChain) executeTransaction(
	tx *Transaction,
	blockHeight uint32,
	blockHash types.Hash,
	validatorAddr types.Address,
	delta *StateDelta,
) (txExecResult, error) {
	sender := tx.From()
	expectedNonce := bc.AccountState.GetNonce(sender)
	if tx.Nonce != expectedNonce {
		return txExecResult{}, fmt.Errorf("invalid nonce for %s: got %d, want %d", sender.Hex(), tx.Nonce, expectedNonce)
	}
	if tx.ChainID != nil && tx.ChainID.Sign() > 0 && tx.ChainID.Cmp(bc.chainID) != 0 {
		return txExecResult{}, fmt.Errorf("wrong chainID: got %s, want %s", tx.ChainID.String(), bc.chainID.String())
	}

	effGas := tx.EffectiveGasPrice(bc.minGasPrice)
	if bc.minGasPrice.Sign() > 0 && effGas.Cmp(bc.minGasPrice) < 0 {
		return txExecResult{}, fmt.Errorf("gasPrice %s below minimum %s", effGas.String(), bc.minGasPrice.String())
	}

	res := txExecResult{
		Kind:         "native_transfer",
		GasUsed:      GasTransfer,
		EffectiveGas: effGas,
		Participants: []types.Address{sender},
	}

	// Determine execution branch:
	// 1) Native NFT internal tx
	// 2) Call to TokenFactoryAddress -> create ERC-20 token
	// 3) Call to an existing ERC-20 token contract -> transfer/approve/transferFrom
	// 4) Native value transfer + optional VM bytecode
	switch {
	case tx.TxInner != nil:
		res.Kind = "nft_action"
		res.GasUsed = GasContractCall
		if err := bc.handleNativeNFT(tx, delta); err != nil {
			return res, err
		}
		if _, ok := tx.TxInner.(CollectionTx); ok {
			res.Kind = "nft_collection"
			res.Summary = "Created NFT Collection"
		} else {
			res.Kind = "nft_mint"
			res.Summary = "Minted NFT"
		}

	case tx.To != nil && *tx.To == TokenFactoryAddress:
		res.Kind = "create_token"
		res.GasUsed = GasCreateToken
		res.Participants = append(res.Participants, TokenFactoryAddress)
		if bc.tokenCreateFee.Sign() > 0 {
			if err := bc.AccountState.Debit(sender, bc.tokenCreateFee); err != nil {
				return res, fmt.Errorf("insufficient balance for %s DUAN token creation fee: %w",
					formatTokenUnits(bc.tokenCreateFee, 18), err)
			}
		}
		tok, logs, err := bc.TokenState.ExecuteFactoryCall(sender, tx.Nonce, blockHeight, tx.Hash(TxHasher{}), tx.Data)
		if err != nil {
			return res, err
		}
		addr := tok.Address
		res.ContractAddress = &addr
		res.Logs = logs
		res.Participants = append(res.Participants, tok.Address)
		res.Summary = fmt.Sprintf("Create Token %s (%s), Supply %s", tok.Name, tok.Symbol, formatTokenUnits(tok.TotalSupply, tok.Decimals))
		if delta != nil {
			delta.Tokens = append(delta.Tokens, tok)
			delta.TokenBalances[TokenBalanceKey{Token: tok.Address, Owner: sender}] = bc.TokenState.BalanceOf(tok.Address, sender)
		}

	case tx.To != nil && bc.TokenState.IsTokenContract(*tx.To):
		res.GasUsed = GasERC20Transfer
		res.Participants = append(res.Participants, *tx.To)
		kind, summary, logs, err := bc.TokenState.ExecuteERC20Call(*tx.To, sender, tx.Data)
		if err != nil {
			return res, err
		}
		res.Kind = kind
		res.Summary = summary
		res.Logs = logs
		if delta != nil {
			// Record dirty token balances/allowances for participants in logs
			for _, lg := range logs {
				if len(lg.Topics) >= 3 {
					a1 := types.AddressFromBytes(lg.Topics[1][12:32])
					a2 := types.AddressFromBytes(lg.Topics[2][12:32])
					delta.TokenBalances[TokenBalanceKey{Token: *tx.To, Owner: a1}] = bc.TokenState.BalanceOf(*tx.To, a1)
					delta.TokenBalances[TokenBalanceKey{Token: *tx.To, Owner: a2}] = bc.TokenState.BalanceOf(*tx.To, a2)
					if lg.Topics[0] == TopicApproval {
						delta.Allowances[TokenAllowanceKey{Token: *tx.To, Owner: a1, Spender: a2}] = bc.TokenState.Allowance(*tx.To, a1, a2)
					}
					if a2 != sender {
						res.Participants = append(res.Participants, a2)
					}
				}
			}
		}

	default:
		if len(tx.Data) > 0 && tx.To == nil {
			res.Kind = "vm_exec"
			res.GasUsed = GasContractCall
			vm := NewVm(tx.Data, bc.contractState)
			if err := vm.Run(); err != nil {
				return res, err
			}
			res.Summary = fmt.Sprintf("Executed VM bytecode (%d bytes)", len(tx.Data))
			if delta != nil {
				for k, v := range bc.contractState.Snapshot() {
					delta.ContractKV[k] = v
				}
			}
		}
		val := tx.ValueBig()
		if val.Sign() > 0 && tx.To != nil {
			res.Participants = append(res.Participants, *tx.To)
			if err := bc.AccountState.Transfer(sender, *tx.To, val); err != nil {
				return res, err
			}
			res.Kind = "native_transfer"
			res.Summary = fmt.Sprintf("Transfer %s DUAN -> %s", formatTokenUnits(val, 18), tx.To.Hex())
		} else if res.Summary == "" && tx.To != nil {
			res.Kind = "contract_call"
			res.Summary = fmt.Sprintf("Call %s", tx.To.Hex())
		}
	}

	// Charge gas fee (when gas price > 0 and sender has funds or GasLimit >= GasUsed)
	if tx.GasLimit > 0 && tx.GasLimit < res.GasUsed {
		return res, fmt.Errorf("out of gas: limit %d < required %d", tx.GasLimit, res.GasUsed)
	}
	if res.EffectiveGas != nil && res.EffectiveGas.Sign() > 0 {
		fee := new(big.Int).Mul(new(big.Int).SetUint64(res.GasUsed), res.EffectiveGas)
		if err := bc.AccountState.Debit(sender, fee); err != nil {
			return res, fmt.Errorf("insufficient balance for gas fee: %w", err)
		}
		if !validatorAddr.IsZero() {
			bc.AccountState.Credit(validatorAddr, fee)
			if delta != nil {
				if acc, ok := bc.AccountState.GetAccountReadOnly(validatorAddr); ok {
					delta.Accounts[validatorAddr] = acc
				}
			}
		}
	}

	bc.AccountState.IncrementNonce(sender)
	if delta != nil {
		if acc, ok := bc.AccountState.GetAccountReadOnly(sender); ok {
			delta.Accounts[sender] = acc
		}
		if tx.To != nil {
			if acc, ok := bc.AccountState.GetAccountReadOnly(*tx.To); ok {
				delta.Accounts[*tx.To] = acc
			}
		}
	}

	return res, nil
}

func (bc *BlockChain) addBlockWithoutValidation(b *Block) error {
	bc.stateLock.Lock()
	defer bc.stateLock.Unlock()

	blockSnap := bc.snapshotWorldState()
	blockHash := b.HashBlock(BlockHasher{})
	validatorAddr := b.Validator.Address()
	receipts := make([]TxReceipt, 0, len(b.Transactions))
	delta := NewStateDelta()
	var logIdx uint32

	// On genesis block, record initial account allocations in delta so bbolt persists them.
	if b.Height == 0 {
		for addr, acc := range bc.AccountState.Snapshot() {
			delta.Accounts[addr] = acc
		}
	}

	for i := 0; i < len(b.Transactions); i++ {
		tx := b.Transactions[i]
		txHash := tx.Hash(TxHasher{})
		txSnap := bc.snapshotWorldState()

		res, err := bc.executeTransaction(tx, b.Height, blockHash, validatorAddr, delta)
		if err != nil {
			bc.restoreWorldState(txSnap)
			bc.logger.Log("msg", "transaction execution failed and rolled back", "tx", txHash.Hex(), "err", err.Error())
			rec := TxReceipt{
				TxHash:       txHash,
				TxIndex:      uint32(i),
				BlockHeight:  b.Height,
				BlockHash:    blockHash,
				From:         tx.From(),
				To:           tx.To,
				Value:        new(big.Int).Set(tx.ValueBig()),
				GasUsed:      res.GasUsed,
				EffectiveGas: res.EffectiveGas,
				Success:      false,
				Error:        err.Error(),
				Kind:         res.Kind,
				Summary:      "Failed: " + err.Error(),
			}
			receipts = append(receipts, rec)
			delta.AddressTxs[tx.From()] = append(delta.AddressTxs[tx.From()], txHash)
			continue
		}

		for j := range res.Logs {
			res.Logs[j].BlockHeight = b.Height
			res.Logs[j].BlockHash = blockHash
			res.Logs[j].TxHash = txHash
			res.Logs[j].TxIndex = uint32(i)
			res.Logs[j].LogIndex = logIdx
			logIdx++
			delta.Logs = append(delta.Logs, res.Logs[j])
		}

		seenAddr := make(map[types.Address]bool)
		for _, p := range res.Participants {
			if p.IsZero() || seenAddr[p] {
				continue
			}
			seenAddr[p] = true
			delta.AddressTxs[p] = append(delta.AddressTxs[p], txHash)
		}

		rec := TxReceipt{
			TxHash:          txHash,
			TxIndex:         uint32(i),
			BlockHeight:     b.Height,
			BlockHash:       blockHash,
			From:            tx.From(),
			To:              tx.To,
			ContractAddress: res.ContractAddress,
			Value:           new(big.Int).Set(tx.ValueBig()),
			GasUsed:         res.GasUsed,
			EffectiveGas:    res.EffectiveGas,
			Success:         true,
			Kind:            res.Kind,
			Summary:         res.Summary,
			Logs:            res.Logs,
		}
		receipts = append(receipts, rec)
	}

	if err := bc.store.CommitBlock(b, receipts, delta); err != nil {
		bc.restoreWorldState(blockSnap)
		return fmt.Errorf("commit block %d to storage: %w", b.Height, err)
	}

	bc.lock.Lock()
	bc.headers = append(bc.headers, b.Header)
	bc.blocks = append(bc.blocks, b)
	bc.blockStore[blockHash] = b

	for i, tx := range b.Transactions {
		txHash := tx.Hash(TxHasher{})
		bc.txStore[txHash] = tx
		r := receipts[i]
		bc.txReceipts[txHash] = &r
	}
	for addr, hashes := range delta.AddressTxs {
		bc.addressTxs[addr] = append(bc.addressTxs[addr], hashes...)
	}
	bc.logs = append(bc.logs, delta.Logs...)
	bc.lock.Unlock()

	bc.logger.Log(
		"msg", "new block committed",
		"height", b.Height,
		"hash", blockHash.Hex(),
		"validator", validatorAddr.Hex(),
		"txs", len(b.Transactions),
	)

	return nil
}
