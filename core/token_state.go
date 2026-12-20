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

// TokenInfo 记录链上已部署 ERC-20 代币合约的基本元信息。
type TokenInfo struct {
	Address     types.Address // 代币合约地址（由创建者地址与 Nonce 确定性派生）
	Creator     types.Address // 代币创建者地址
	Name        string        // 代币全称（1..32 字符）
	Symbol      string        // 代币符号（1..12 非空白字符，不可为保留字 DUAN）
	Decimals    uint8         // 代币小数精度（最大 18）
	TotalSupply *big.Int      // 代币总发行量（最小精度单位）
	CreatedAt   uint32        // 创建该代币所在的区块高度
	TxHash      types.Hash    // 创建该代币的交易哈希
}

// TokenBalanceKey 是代币余额映射表的复合索引键（代币地址 + 持有人地址）。
type TokenBalanceKey struct {
	Token types.Address // 代币合约地址
	Owner types.Address // 持有人地址
}

// TokenAllowanceKey 是代币授权额度映射表的复合索引键（代币地址 + 授权人 + 被授权人）。
type TokenAllowanceKey struct {
	Token   types.Address // 代币合约地址
	Owner   types.Address // 代币拥有者地址
	Spender types.Address // 被授权可代扣的消费方地址
}

// TokenState 管理链上所有 ERC-20 代币的元数据、账户代币余额及授权额度，并支持状态快照与 ABI 调用执行。
type TokenState struct {
	mu         sync.RWMutex                   // 读写锁，保证并发查询与状态更新安全
	tokens     map[types.Address]*TokenInfo   // 合约地址 -> 代币信息
	balances   map[TokenBalanceKey]*big.Int   // (代币, 持有人) -> 余额
	allowances map[TokenAllowanceKey]*big.Int // (代币, 拥有者, 被授权人) -> 授权额度
}

// NewTokenState 创建并返回一个空的 TokenState 实例。
func NewTokenState() *TokenState {
	return &TokenState{
		tokens:     make(map[types.Address]*TokenInfo),
		balances:   make(map[TokenBalanceKey]*big.Int),
		allowances: make(map[TokenAllowanceKey]*big.Int),
	}
}

// cloneTokenInfo 返回 TokenInfo 的深拷贝副本，避免共享 TotalSupply 指针。
func cloneTokenInfo(t TokenInfo) TokenInfo {
	sup := big.NewInt(0)
	if t.TotalSupply != nil {
		sup = new(big.Int).Set(t.TotalSupply)
	}
	t.TotalSupply = sup
	return t
}

// GetToken 根据代币合约地址查询代币元数据副本；若合约不存在则返回 false。
func (ts *TokenState) GetToken(addr types.Address) (TokenInfo, bool) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()

	t, ok := ts.tokens[addr]
	if !ok {
		return TokenInfo{}, false
	}
	return cloneTokenInfo(*t), true
}

// ListTokens 返回链上所有已创建代币列表（按创建区块高度升序、同高度按地址字典序排列）。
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

// IsTokenContract 判断指定地址是否为已注册的 ERC-20 代币合约地址。
func (ts *TokenState) IsTokenContract(addr types.Address) bool {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	_, ok := ts.tokens[addr]
	return ok
}

// BalanceOf 查询指定账户在指定 ERC-20 代币合约中的余额副本。
func (ts *TokenState) BalanceOf(token, owner types.Address) *big.Int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	v, ok := ts.balances[TokenBalanceKey{Token: token, Owner: owner}]
	if !ok || v == nil {
		return big.NewInt(0)
	}
	return new(big.Int).Set(v)
}

// BalancesForOwner 查询某个地址名下所有余额大于 0 的 ERC-20 代币及其余额列表（按 Symbol 排序）。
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

// Allowance 查询 owner 授予 spender 的可支配代币额度副本。
func (ts *TokenState) Allowance(token, owner, spender types.Address) *big.Int {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	v, ok := ts.allowances[TokenAllowanceKey{Token: token, Owner: owner, Spender: spender}]
	if !ok || v == nil {
		return big.NewInt(0)
	}
	return new(big.Int).Set(v)
}

// CreateToken 校验代币参数（名称、符号唯一性、非保留字 DUAN、小数位与正总发行量），
// 注册新代币并将全部初始供应量分配给创建者 Creator。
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

// Transfer 执行 ERC-20 代币直接转账（from -> to），扣减发送方余额并增加接收方余额。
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

// Approve 设置 owner 允许 spender 消费的指定代币最大额度。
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

// TransferFrom 执行 ERC-20 代理转账：校验并扣减 spender 对 from 的授权额度及 from 的代币余额，并转入 to。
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

// tokenStateSnapshot 保存 TokenState 的完整深拷贝快照，用于交易回滚。
type tokenStateSnapshot struct {
	tokens     map[types.Address]*TokenInfo   // 代币元数据快照
	balances   map[TokenBalanceKey]*big.Int   // 代币余额快照
	allowances map[TokenAllowanceKey]*big.Int // 代币授权额度快照
}

// Snapshot 生成当前代币状态的深拷贝快照。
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

// Restore 从先前保存的快照完整恢复代币状态。
func (ts *TokenState) Restore(s tokenStateSnapshot) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	ts.tokens = s.tokens
	ts.balances = s.balances
	ts.allowances = s.allowances
}

// ExportState 导出当前代币元数据、余额和授权额度的深拷贝映射，供链重组与全量持久化使用。
func (ts *TokenState) ExportState() (map[types.Address]*TokenInfo, map[TokenBalanceKey]*big.Int, map[TokenAllowanceKey]*big.Int) {
	s := ts.Snapshot()
	return s.tokens, s.balances, s.allowances
}

// WithReadLock 在持有只读锁期间将底层代币状态映射传递给回调 fn（用于零拷贝状态根计算，回调内严禁修改映射）。
func (ts *TokenState) WithReadLock(fn func(tokens map[types.Address]*TokenInfo, balances map[TokenBalanceKey]*big.Int, allowances map[TokenAllowanceKey]*big.Int)) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	fn(ts.tokens, ts.balances, ts.allowances)
}

// AllOwners 返回所有持有任意正数 ERC-20 代币余额的唯一钱包地址列表。
func (ts *TokenState) AllOwners() []types.Address {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	seen := make(map[types.Address]struct{})
	out := make([]types.Address, 0)
	for k, bal := range ts.balances {
		if bal == nil || bal.Sign() <= 0 || k.Owner.IsZero() {
			continue
		}
		if _, exists := seen[k.Owner]; exists {
			continue
		}
		seen[k.Owner] = struct{}{}
		out = append(out, k.Owner)
	}
	return out
}

// Load 从磁盘加载的映射表直接初始化代币状态（通常在节点启动恢复阶段调用）。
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

// SimulateEthCall 处理来自 MetaMask 与 Web 客户端的只读 eth_call ERC-20 ABI 查询
// （支持 name、symbol、decimals、totalSupply、balanceOf、allowance）。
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

// ExecuteFactoryCall 处理发往系统代币工厂合约 TokenFactoryAddress 的 createToken 调用，
// 确定性派生新代币地址、创建代币并返回标准 Transfer(0 -> creator) 与 TokenCreated 事件日志。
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

// ExecuteERC20Call 处理发往已存在 ERC-20 代币合约的状态修改调用
// （transfer、approve、transferFrom），返回操作类型、人类可读摘要与对应以太坊日志。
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

// addressToTopic 将 20 字节地址左补 12 字节零填充为 32 字节以太坊日志索引 Topic。
func addressToTopic(a types.Address) types.Hash {
	var h types.Hash
	copy(h[12:], a[:])
	return h
}

// formatTokenUnits 将带精度放大的整数代币数量格式化为人类可读的小数字符串（去除末尾多余零）。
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
