package core

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"

	"github.com/yinfengjiujian/blockChain/types"
)

type TokenInfo struct {
	Address     types.Address
	Creator     types.Address
	Name        string
	Symbol      string
	Decimals    uint8
	TotalSupply *big.Int
	CreatedAt   uint32
	TxHash      types.Hash
}

type TokenBalanceKey struct {
	Token types.Address
	Owner types.Address
}

type TokenAllowanceKey struct {
	Token   types.Address
	Owner   types.Address
	Spender types.Address
}

type TokenState struct {
	mu         sync.RWMutex
	tokens     map[types.Address]*TokenInfo
	balances   map[TokenBalanceKey]*big.Int
	allowances map[TokenAllowanceKey]*big.Int
}

func NewTokenState() *TokenState {
	return &TokenState{
		tokens:     make(map[types.Address]*TokenInfo),
		balances:   make(map[TokenBalanceKey]*big.Int),
		allowances: make(map[TokenAllowanceKey]*big.Int),
	}
}

func cloneTokenInfo(t TokenInfo) TokenInfo {
	sup := big.NewInt(0)
	if t.TotalSupply != nil {
		sup = new(big.Int).Set(t.TotalSupply)
	}
	t.TotalSupply = sup
	return t
}

func (ts *TokenState) GetToken(addr types.Address) (TokenInfo, bool) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	t, ok := ts.tokens[addr]
	if !ok {
		return TokenInfo{}, false
	}
	return cloneTokenInfo(*t), true
}

func (ts *TokenState) ListTokens() []TokenInfo {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	out := make([]TokenInfo, 0, len(ts.tokens))
	for _, t := range ts.tokens {
		out = append(out, cloneTokenInfo(*t))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].Address.String() < out[j].Address.String()
	})
	return out
}

func (ts *TokenState) IsTokenContract(addr types.Address) bool {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	_, ok := ts.tokens[addr]
	return ok
}

func (ts *TokenState) BalanceOf(token, owner types.Address) *big.Int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	v, ok := ts.balances[TokenBalanceKey{Token: token, Owner: owner}]
	if !ok || v == nil {
		return big.NewInt(0)
	}
	return new(big.Int).Set(v)
}

func (ts *TokenState) BalancesForOwner(owner types.Address) []struct {
	Token   TokenInfo
	Balance *big.Int
} {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	var out []struct {
		Token   TokenInfo
		Balance *big.Int
	}
	for _, t := range ts.tokens {
		bal := ts.balances[TokenBalanceKey{Token: t.Address, Owner: owner}]
		if bal != nil && bal.Sign() > 0 {
			out = append(out, struct {
				Token   TokenInfo
				Balance *big.Int
			}{
				Token:   cloneTokenInfo(*t),
				Balance: new(big.Int).Set(bal),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Token.Symbol < out[j].Token.Symbol
	})
	return out
}

func (ts *TokenState) Allowance(token, owner, spender types.Address) *big.Int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	v, ok := ts.allowances[TokenAllowanceKey{Token: token, Owner: owner, Spender: spender}]
	if !ok || v == nil {
		return big.NewInt(0)
	}
	return new(big.Int).Set(v)
}

func (ts *TokenState) CreateToken(info TokenInfo) error {
	info.Name = strings.TrimSpace(info.Name)
	info.Symbol = strings.TrimSpace(info.Symbol)
	if len(info.Name) == 0 || len(info.Name) > 32 {
		return errors.New("token name must be 1..32 characters")
	}
	if len(info.Symbol) == 0 || len(info.Symbol) > 12 || strings.ContainsAny(info.Symbol, " \t\n\r") {
		return errors.New("token symbol must be 1..12 non-whitespace characters")
	}
	if strings.EqualFold(info.Symbol, "DUAN") {
		return errors.New("token symbol DUAN is reserved for native coin")
	}
	if info.Decimals > 18 {
		return errors.New("token decimals cannot exceed 18")
	}
	if info.TotalSupply == nil || info.TotalSupply.Sign() <= 0 {
		return errors.New("token totalSupply must be positive")
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()

	if _, exists := ts.tokens[info.Address]; exists {
		return fmt.Errorf("token %s already exists", info.Address.Hex())
	}
	for _, existing := range ts.tokens {
		if strings.EqualFold(existing.Symbol, info.Symbol) {
			return fmt.Errorf("token symbol %q already exists", info.Symbol)
		}
	}
	copied := cloneTokenInfo(info)
	ts.tokens[info.Address] = &copied
	ts.balances[TokenBalanceKey{Token: info.Address, Owner: info.Creator}] = new(big.Int).Set(info.TotalSupply)
	return nil
}

func (ts *TokenState) Transfer(token, from, to types.Address, amount *big.Int) error {
	if amount == nil || amount.Sign() < 0 {
		return errors.New("negative token transfer amount")
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if _, ok := ts.tokens[token]; !ok {
		return fmt.Errorf("token %s not found", token.Hex())
	}
	fromKey := TokenBalanceKey{Token: token, Owner: from}
	fromBal := ts.balances[fromKey]
	if fromBal == nil {
		fromBal = big.NewInt(0)
	}
	if fromBal.Cmp(amount) < 0 {
		return fmt.Errorf("insufficient %s balance", ts.tokens[token].Symbol)
	}

	ts.balances[fromKey] = new(big.Int).Sub(fromBal, amount)
	toKey := TokenBalanceKey{Token: token, Owner: to}
	toBal := ts.balances[toKey]
	if toBal == nil {
		toBal = big.NewInt(0)
	}
	ts.balances[toKey] = new(big.Int).Add(toBal, amount)
	return nil
}

func (ts *TokenState) Approve(token, owner, spender types.Address, amount *big.Int) error {
	if amount == nil || amount.Sign() < 0 {
		return errors.New("negative approval amount")
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if _, ok := ts.tokens[token]; !ok {
		return fmt.Errorf("token %s not found", token.Hex())
	}
	ts.allowances[TokenAllowanceKey{Token: token, Owner: owner, Spender: spender}] = new(big.Int).Set(amount)
	return nil
}

func (ts *TokenState) TransferFrom(token, spender, from, to types.Address, amount *big.Int) error {
	if amount == nil || amount.Sign() < 0 {
		return errors.New("negative token transfer amount")
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if _, ok := ts.tokens[token]; !ok {
		return fmt.Errorf("token %s not found", token.Hex())
	}

	allowKey := TokenAllowanceKey{Token: token, Owner: from, Spender: spender}
	allow := ts.allowances[allowKey]
	if allow == nil {
		allow = big.NewInt(0)
	}
	if allow.Cmp(amount) < 0 {
		return errors.New("insufficient token allowance")
	}

	fromKey := TokenBalanceKey{Token: token, Owner: from}
	fromBal := ts.balances[fromKey]
	if fromBal == nil {
		fromBal = big.NewInt(0)
	}
	if fromBal.Cmp(amount) < 0 {
		return fmt.Errorf("insufficient %s balance", ts.tokens[token].Symbol)
	}

	ts.allowances[allowKey] = new(big.Int).Sub(allow, amount)
	ts.balances[fromKey] = new(big.Int).Sub(fromBal, amount)

	toKey := TokenBalanceKey{Token: token, Owner: to}
	toBal := ts.balances[toKey]
	if toBal == nil {
		toBal = big.NewInt(0)
	}
	ts.balances[toKey] = new(big.Int).Add(toBal, amount)
	return nil
}

type tokenStateSnapshot struct {
	tokens     map[types.Address]*TokenInfo
	balances   map[TokenBalanceKey]*big.Int
	allowances map[TokenAllowanceKey]*big.Int
}

func (ts *TokenState) Snapshot() tokenStateSnapshot {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	tokens := make(map[types.Address]*TokenInfo, len(ts.tokens))
	for k, v := range ts.tokens {
		c := cloneTokenInfo(*v)
		tokens[k] = &c
	}
	balances := make(map[TokenBalanceKey]*big.Int, len(ts.balances))
	for k, v := range ts.balances {
		balances[k] = new(big.Int).Set(v)
	}
	allowances := make(map[TokenAllowanceKey]*big.Int, len(ts.allowances))
	for k, v := range ts.allowances {
		allowances[k] = new(big.Int).Set(v)
	}
	return tokenStateSnapshot{
		tokens:     tokens,
		balances:   balances,
		allowances: allowances,
	}
}

func (ts *TokenState) Restore(s tokenStateSnapshot) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	ts.tokens = s.tokens
	ts.balances = s.balances
	ts.allowances = s.allowances
}

func (ts *TokenState) Load(tokens map[types.Address]*TokenInfo, balances map[TokenBalanceKey]*big.Int, allowances map[TokenAllowanceKey]*big.Int) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if tokens != nil {
		ts.tokens = tokens
	} else {
		ts.tokens = make(map[types.Address]*TokenInfo)
	}
	if balances != nil {
		ts.balances = balances
	} else {
		ts.balances = make(map[TokenBalanceKey]*big.Int)
	}
	if allowances != nil {
		ts.allowances = allowances
	} else {
		ts.allowances = make(map[TokenAllowanceKey]*big.Int)
	}
}

// SimulateEthCall serves read-only ERC-20 ABI queries from MetaMask and web clients.
func (ts *TokenState) SimulateEthCall(to types.Address, data []byte) ([]byte, error) {
	if len(data) < 4 {
		return nil, nil
	}
	token, ok := ts.GetToken(to)
	if !ok {
		return nil, fmt.Errorf("contract %s not found", to.Hex())
	}

	var sel [4]byte
	copy(sel[:], data[:4])
	args := data[4:]

	switch {
	case bytes.Equal(sel[:], SelName[:]):
		return ABIEncodeString(token.Name), nil
	case bytes.Equal(sel[:], SelSymbol[:]):
		return ABIEncodeString(token.Symbol), nil
	case bytes.Equal(sel[:], SelDecimals[:]):
		return ABIEncodeUint256(new(big.Int).SetUint64(uint64(token.Decimals))), nil
	case bytes.Equal(sel[:], SelTotalSupply[:]):
		return ABIEncodeUint256(token.TotalSupply), nil
	case bytes.Equal(sel[:], SelBalanceOf[:]):
		owner, err := ABIDecodeAddress(args)
		if err != nil {
			return nil, err
		}
		return ABIEncodeUint256(ts.BalanceOf(to, owner)), nil
	case bytes.Equal(sel[:], SelAllowance[:]):
		if len(args) < 64 {
			return nil, errors.New("allowance arguments too short")
		}
		owner, err := ABIDecodeAddress(args[0:32])
		if err != nil {
			return nil, err
		}
		spender, err := ABIDecodeAddress(args[32:64])
		if err != nil {
			return nil, err
		}
		return ABIEncodeUint256(ts.Allowance(to, owner, spender)), nil
	default:
		return nil, fmt.Errorf("unsupported eth_call selector 0x%x", sel)
	}
}

// ExecuteFactoryCall handles createToken(name, symbol, decimals, totalSupply) sent to TokenFactoryAddress.
func (ts *TokenState) ExecuteFactoryCall(
	sender types.Address,
	nonce uint64,
	blockHeight uint32,
	txHash types.Hash,
	data []byte,
) (TokenInfo, []EthLog, error) {
	if len(data) < 4 {
		return TokenInfo{}, nil, errors.New("missing function selector for TokenFactory")
	}
	var sel [4]byte
	copy(sel[:], data[:4])
	if !bytes.Equal(sel[:], SelCreateToken[:]) {
		return TokenInfo{}, nil, fmt.Errorf("unsupported TokenFactory selector 0x%x", sel)
	}

	name, symbol, decimals, supply, err := DecodeCreateTokenCalldata(data[4:])
	if err != nil {
		return TokenInfo{}, nil, err
	}

	tokenAddr := ComputeContractAddress(sender, nonce)
	info := TokenInfo{
		Address:     tokenAddr,
		Creator:     sender,
		Name:        name,
		Symbol:      symbol,
		Decimals:    decimals,
		TotalSupply: supply,
		CreatedAt:   blockHeight,
		TxHash:      txHash,
	}
	if err := ts.CreateToken(info); err != nil {
		return TokenInfo{}, nil, err
	}

	zeroHash := types.Hash{}
	logs := []EthLog{
		{
			Address: tokenAddr,
			Topics: []types.Hash{
				TopicTransfer,
				zeroHash,
				addressToTopic(sender),
			},
			Data: ABIEncodeUint256(supply),
		},
		{
			Address: TokenFactoryAddress,
			Topics: []types.Hash{
				TopicTokenCreated,
				addressToTopic(tokenAddr),
				addressToTopic(sender),
			},
			Data: EncodeTokenCreatedLogData(name, symbol, decimals, supply),
		},
	}
	return info, logs, nil
}

// ExecuteERC20Call handles state-changing ERC-20 transactions sent to a token contract address.
func (ts *TokenState) ExecuteERC20Call(
	tokenAddr, sender types.Address,
	data []byte,
) (kind string, summary string, logs []EthLog, err error) {
	if len(data) < 4 {
		return "", "", nil, errors.New("missing ERC-20 function selector")
	}
	token, ok := ts.GetToken(tokenAddr)
	if !ok {
		return "", "", nil, fmt.Errorf("token %s does not exist", tokenAddr.Hex())
	}

	var sel [4]byte
	copy(sel[:], data[:4])
	args := data[4:]

	switch {
	case bytes.Equal(sel[:], SelTransfer[:]):
		if len(args) < 64 {
			return "", "", nil, errors.New("transfer arguments too short")
		}
		to, err := ABIDecodeAddress(args[0:32])
		if err != nil {
			return "", "", nil, err
		}
		amount, err := ABIDecodeUint256(args[32:64])
		if err != nil {
			return "", "", nil, err
		}
		if err := ts.Transfer(tokenAddr, sender, to, amount); err != nil {
			return "", "", nil, err
		}
		logs = []EthLog{
			{
				Address: tokenAddr,
				Topics:  []types.Hash{TopicTransfer, addressToTopic(sender), addressToTopic(to)},
				Data:    ABIEncodeUint256(amount),
			},
		}
		summary = fmt.Sprintf("Transfer %s %s (%s) -> %s", formatTokenUnits(amount, token.Decimals), token.Symbol, token.Name, to.Hex())
		return "token_transfer", summary, logs, nil

	case bytes.Equal(sel[:], SelApprove[:]):
		if len(args) < 64 {
			return "", "", nil, errors.New("approve arguments too short")
		}
		spender, err := ABIDecodeAddress(args[0:32])
		if err != nil {
			return "", "", nil, err
		}
		amount, err := ABIDecodeUint256(args[32:64])
		if err != nil {
			return "", "", nil, err
		}
		if err := ts.Approve(tokenAddr, sender, spender, amount); err != nil {
			return "", "", nil, err
		}
		logs = []EthLog{
			{
				Address: tokenAddr,
				Topics:  []types.Hash{TopicApproval, addressToTopic(sender), addressToTopic(spender)},
				Data:    ABIEncodeUint256(amount),
			},
		}
		summary = fmt.Sprintf("Approve %s %s for %s", formatTokenUnits(amount, token.Decimals), token.Symbol, spender.Hex())
		return "token_approve", summary, logs, nil

	case bytes.Equal(sel[:], SelTransferFrom[:]):
		if len(args) < 96 {
			return "", "", nil, errors.New("transferFrom arguments too short")
		}
		from, err := ABIDecodeAddress(args[0:32])
		if err != nil {
			return "", "", nil, err
		}
		to, err := ABIDecodeAddress(args[32:64])
		if err != nil {
			return "", "", nil, err
		}
		amount, err := ABIDecodeUint256(args[64:96])
		if err != nil {
			return "", "", nil, err
		}
		if err := ts.TransferFrom(tokenAddr, sender, from, to, amount); err != nil {
			return "", "", nil, err
		}
		logs = []EthLog{
			{
				Address: tokenAddr,
				Topics:  []types.Hash{TopicTransfer, addressToTopic(from), addressToTopic(to)},
				Data:    ABIEncodeUint256(amount),
			},
		}
		summary = fmt.Sprintf("TransferFrom %s %s: %s -> %s", formatTokenUnits(amount, token.Decimals), token.Symbol, from.Hex(), to.Hex())
		return "token_transfer", summary, logs, nil

	default:
		return "", "", nil, fmt.Errorf("unsupported ERC-20 function 0x%x", sel)
	}
}

func addressToTopic(a types.Address) types.Hash {
	var h types.Hash
	copy(h[12:], a[:])
	return h
}

func formatTokenUnits(amount *big.Int, decimals uint8) string {
	if amount == nil {
		return "0"
	}
	if decimals == 0 {
		return amount.String()
	}
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	whole, rem := new(big.Int).QuoRem(amount, denom, new(big.Int))
	if rem.Sign() == 0 {
		return whole.String()
	}
	frac := fmt.Sprintf("%0*s", int(decimals), rem.String())
	for len(frac) > 0 && frac[len(frac)-1] == '0' {
		frac = frac[:len(frac)-1]
	}
	return whole.String() + "." + frac
}
