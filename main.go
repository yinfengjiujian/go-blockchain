// Package main 提供 duanBlock 区块链节点的命令行入口，支持本地 4 节点演示集群（demo）、
// 创世配置与密钥初始化（init）、单节点独立部署（node）以及命令行发送测试交易（send-tx）四种运行模式。
package main

import (
	"bytes"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/network"
	"github.com/yinfengjiujian/blockChain/types"
)

// main 解析命令行参数并根据 --mode 标志分发到 init、send-tx、node 或默认 demo 运行模式。
func main() {
	mode := flag.String("mode", "demo", "run mode: demo, init, node, compact, demo-bot, or send-tx")
	nodeID := flag.String("id", "node0", "node ID")
	listenAddr := flag.String("listen", ":3000", "P2P TCP listen address")
	apiAddr := flag.String("api", ":9991", "HTTP / Ethereum JSON-RPC / Explorer UI listen address")
	seedsFlag := flag.String("seeds", "", "comma-separated seed node addresses")
	dataDir := flag.String("datadir", "./data", "root data directory for bbolt persistence")
	genesisPath := flag.String("genesis", "", "path to genesis.json (optional in demo/node)")
	keyFile := flag.String("keyfile", "", "path to validator keyfile.json")
	faucetKeyFile := flag.String("faucet-key", "", "path to faucet keyfile.json")
	validatorIdx := flag.Int("validator-index", -1, "demo validator index (0, 1, 2) when --keyfile is omitted")
	validatorCount := flag.Int("validators", 3, "number of validator keyfiles to generate in init mode")
	blockTime := flag.Duration("block-time", 2*time.Second, "PoA block interval")
	apiURL := flag.String("api-url", "http://localhost:9991", "target node HTTP API base URL for send-tx mode")
	amount := flag.Float64("amount", 5, "transfer amount in DUAN for send-tx mode")
	minInterval := flag.Duration("min-interval", 2*time.Minute, "minimum interval between demo-bot transactions")
	maxInterval := flag.Duration("max-interval", 5*time.Minute, "maximum interval between demo-bot transactions")
	flag.Parse()

	switch *mode {
	case "init":
		if err := runInit(*dataDir, *validatorCount, *blockTime); err != nil {
			log.Fatal(err)
		}
	case "send-tx":
		senderKey, receiverKey, faucetKey, _ := defaultDemoKeysAndAlloc()
		_ = faucetKey
		if err := runSendTx(strings.TrimRight(*apiURL, "/"), senderKey, receiverKey.PublicKey().Address(), *amount); err != nil {
			log.Fatal(err)
		}
	case "compact":
		if err := runCompact(*dataDir); err != nil {
			log.Fatal(err)
		}
	case "demo-bot":
		if err := runDemoBot(strings.TrimRight(*apiURL, "/"), *dataDir, *minInterval, *maxInterval); err != nil {
			log.Fatal(err)
		}
	case "node":
		runSingleNode(*nodeID, *listenAddr, *apiAddr, *seedsFlag, *dataDir, *genesisPath, *keyFile, *faucetKeyFile, *validatorIdx, *blockTime)
	default:
		runDemo(*dataDir, *blockTime)
	}
}

// runInit 在指定数据目录下批量生成验证者密钥文件（validator-*.json）、水龙头密钥文件（faucet.json）以及 genesis.json 创世配置。
func runInit(dataRoot string, count int, blockTime time.Duration) error {
	if count < 1 {
		count = 1
	}
	keysDir := filepath.Join(dataRoot, "keys")
	valPubs := make([]string, 0, count)
	for i := 0; i < count; i++ {
		kf := filepath.Join(keysDir, fmt.Sprintf("validator-%d.json", i))
		pk, err := crypto.LoadOrCreateKeyFile(kf)
		if err != nil {
			return err
		}
		valPubs = append(valPubs, pk.PublicKey().String())
		fmt.Printf("Validator %d keyfile: %s (address=%s)\n", i, kf, pk.PublicKey().Address().Hex())
	}

	faucetPath := filepath.Join(keysDir, "faucet.json")
	faucetKey, err := crypto.LoadOrCreateKeyFile(faucetPath)
	if err != nil {
		return err
	}
	faucetAlloc := new(big.Int).Mul(big.NewInt(1_000_000), ethDecimals18())

	tokenCreateFee := new(big.Int).Mul(big.NewInt(10), ethDecimals18())
	cfg := &core.GenesisConfig{
		ChainID:        13370,
		ChainName:      "duanBlock Testnet",
		NativeSymbol:   "DUAN",
		BlockTimeMs:    blockTime.Milliseconds(),
		MinGasPriceWei: "1000000000",
		TokenCreateFee: tokenCreateFee.String(),
		Timestamp:      1700000000000000000,
		Validators:     valPubs,
		Alloc: map[string]string{
			faucetKey.PublicKey().Address().Hex(): faucetAlloc.String(),
		},
	}

	genesisFile := filepath.Join(dataRoot, "genesis.json")
	if err := core.SaveGenesisConfig(genesisFile, cfg); err != nil {
		return err
	}
	fmt.Printf("Faucet keyfile   : %s (address=%s, balance=1000000 DUAN)\n", faucetPath, faucetKey.PublicKey().Address().Hex())
	fmt.Printf("Genesis config   : %s\n", genesisFile)
	return nil
}

// runCompact 对指定文件或目录下所有节点子目录的 chain.db 执行离线 bbolt 压缩以回收空闲页。
func runCompact(dataRoot string) error {
	var targets []string
	info, err := os.Stat(dataRoot)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		targets = append(targets, dataRoot)
	} else {
		direct := filepath.Join(dataRoot, "chain.db")
		if _, err := os.Stat(direct); err == nil {
			targets = append(targets, direct)
		}
		entries, err := os.ReadDir(dataRoot)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				p := filepath.Join(dataRoot, e.Name(), "chain.db")
				if _, err := os.Stat(p); err == nil {
					targets = append(targets, p)
				}
			}
		}
	}
	if len(targets) == 0 {
		return fmt.Errorf("no chain.db found under %s", dataRoot)
	}
	for _, dbPath := range targets {
		before, after, err := core.CompactBoltDB(dbPath)
		if err != nil {
			return fmt.Errorf("%s: %w", dbPath, err)
		}
		fmt.Printf("Compacted %s: %.2f MB -> %.2f MB (saved %.2f MB)\n",
			dbPath,
			float64(before)/(1024*1024),
			float64(after)/(1024*1024),
			float64(before-after)/(1024*1024),
		)
	}
	return nil
}

// runDemoBot 使用两个独立演示钱包在 [minInterval, maxInterval] 随机间隔内互转极小额 DUAN，
// 保持链上持续有真实签名交易同时将磁盘增量控制在每天几百 KB；收到中断信号时优雅退出。
func runDemoBot(apiBase, botDir string, minInterval, maxInterval time.Duration) error {
	if minInterval < 10*time.Second {
		minInterval = 10 * time.Second
	}
	if maxInterval < minInterval {
		maxInterval = minInterval
	}

	botA, err := crypto.LoadOrCreateKeyFile(filepath.Join(botDir, "bot-a.json"))
	if err != nil {
		return fmt.Errorf("load bot-a key: %w", err)
	}
	botB, err := crypto.LoadOrCreateKeyFile(filepath.Join(botDir, "bot-b.json"))
	if err != nil {
		return fmt.Errorf("load bot-b key: %w", err)
	}
	addrA := botA.PublicKey().Address()
	addrB := botB.PublicKey().Address()
	fmt.Printf("demo-bot started: botA=%s botB=%s api=%s interval=[%s,%s]\n",
		addrA.Hex(), addrB.Hex(), apiBase, minInterval, maxInterval)

	client := &http.Client{Timeout: 10 * time.Second}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	fetchJSON := func(path string, dst any) error {
		resp, err := client.Get(apiBase + path)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return fmt.Errorf("GET %s HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return json.NewDecoder(resp.Body).Decode(dst)
	}

	minRequired := big.NewInt(21_000*1_000_000_000 + 2_000_000_000_000_000) // gas + 0.002 DUAN
	for {
		var wait time.Duration
		if maxInterval > minInterval {
			wait = minInterval + time.Duration(rng.Int63n(int64(maxInterval-minInterval)))
		} else {
			wait = minInterval
		}

		var status struct {
			ChainID uint64 `json:"chainId"`
		}
		var accA, accB struct {
			BalanceWei string `json:"balanceWei"`
			Nonce      uint64 `json:"nonce"`
		}
		if err := fetchJSON("/status", &status); err != nil {
			fmt.Printf("demo-bot status error: %v\n", err)
			wait = 30 * time.Second
		} else if err := fetchJSON("/account/"+addrA.Hex(), &accA); err != nil {
			fmt.Printf("demo-bot accountA error: %v\n", err)
			wait = 30 * time.Second
		} else if err := fetchJSON("/account/"+addrB.Hex(), &accB); err != nil {
			fmt.Printf("demo-bot accountB error: %v\n", err)
			wait = 30 * time.Second
		} else {
			balA, _ := new(big.Int).SetString(accA.BalanceWei, 10)
			balB, _ := new(big.Int).SetString(accB.BalanceWei, 10)
			if balA == nil {
				balA = big.NewInt(0)
			}
			if balB == nil {
				balB = big.NewInt(0)
			}

			var (
				senderKey crypto.PrivateKey
				toAddr    types.Address
				useNonce  uint64
				avail     *big.Int
			)
			if balA.Cmp(balB) >= 0 {
				senderKey, toAddr, useNonce, avail = botA, addrB, accA.Nonce, balA
			} else {
				senderKey, toAddr, useNonce, avail = botB, addrA, accB.Nonce, balB
			}

			if avail.Cmp(minRequired) < 0 {
				fmt.Printf("demo-bot waiting for initial funds on %s or %s\n", addrA.Hex(), addrB.Hex())
				wait = 30 * time.Second
			} else {
				// 0.001 ~ 0.020 DUAN 随机微额互转
				milli := int64(1 + rng.Intn(20))
				amountWei := new(big.Int).Mul(big.NewInt(milli), big.NewInt(1_000_000_000_000_000))
				chainID := new(big.Int).SetUint64(status.ChainID)
				tx := &core.Transaction{
					ChainID:  chainID,
					Nonce:    useNonce,
					GasPrice: big.NewInt(1_000_000_000),
					GasLimit: 21_000,
					To:       &toAddr,
					Value:    amountWei,
				}
				if err := tx.SignEIP155(chainID, senderKey); err != nil {
					fmt.Printf("demo-bot sign error: %v\n", err)
					wait = 30 * time.Second
				} else {
					var buf bytes.Buffer
					if err := gob.NewEncoder(&buf).Encode(tx); err != nil {
						fmt.Printf("demo-bot encode error: %v\n", err)
					} else {
						resp, err := client.Post(apiBase+"/submit/tx", "application/octet-stream", &buf)
						if err != nil {
							fmt.Printf("demo-bot submit error: %v\n", err)
							wait = 30 * time.Second
						} else {
							body, _ := io.ReadAll(resp.Body)
							_ = resp.Body.Close()
							if resp.StatusCode == http.StatusAccepted {
								fmt.Printf("demo-bot sent %.3f DUAN %s -> %s nonce=%d next=%s\n",
									float64(milli)/1000.0, senderKey.PublicKey().Address().Hex()[:10], toAddr.Hex()[:10], useNonce, wait.Round(time.Second))
							} else {
								fmt.Printf("demo-bot submit rejected HTTP %d: %s\n", resp.StatusCode, strings.TrimSpace(string(body)))
								wait = 30 * time.Second
							}
						}
					}
				}
			}
		}

		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-sigCh:
			timer.Stop()
			fmt.Println("demo-bot exiting")
			return nil
		}
	}
}

// runSingleNode 读取创世文件（或使用默认测试网参数）、验证者/水龙头密钥及种子节点配置，启动单个独立全节点/验证者节点。
func runSingleNode(
	nodeID, listenAddr, apiAddr, seedsFlag, dataRoot, genesisPath, keyFile, faucetKeyFile string,
	validatorIdx int,
	blockTime time.Duration,
) {
	var (
		valPubs        []crypto.PublicKey
		alloc          map[types.Address]*big.Int
		genesis        *core.Block
		chainID        = big.NewInt(13370)
		chainName      = "duanBlock Testnet"
		symbol         = "DUAN"
		minGasPrice    *big.Int
		tokenCreateFee *big.Int
		pk             *crypto.PrivateKey
		faucetPK       *crypto.PrivateKey
	)

	if genesisPath != "" {
		cfg, err := core.LoadGenesisConfig(genesisPath)
		if err != nil {
			log.Fatalf("load genesis %s: %v", genesisPath, err)
		}
		valPubs, err = cfg.ParseValidators()
		if err != nil {
			log.Fatal(err)
		}
		alloc, err = cfg.ParseAlloc()
		if err != nil {
			log.Fatal(err)
		}
		genesis = cfg.BuildGenesisBlock()
		if cfg.ChainID > 0 {
			chainID = new(big.Int).SetUint64(cfg.ChainID)
		}
		if cfg.ChainName != "" {
			chainName = cfg.ChainName
		}
		if cfg.NativeSymbol != "" {
			symbol = cfg.NativeSymbol
		}
		if cfg.BlockTimeMs > 0 {
			blockTime = time.Duration(cfg.BlockTimeMs) * time.Millisecond
		}
		if cfg.MinGasPriceWei != "" {
			if v, ok := new(big.Int).SetString(cfg.MinGasPriceWei, 10); ok {
				minGasPrice = v
			}
		}
		if cfg.TokenCreateFee != "" {
			if v, ok := new(big.Int).SetString(cfg.TokenCreateFee, 10); ok {
				tokenCreateFee = v
			}
		}
	} else {
		valKeys, pubs := defaultPoAValidators()
		valPubs = pubs
		_, _, _, alloc = defaultDemoKeysAndAlloc()
		genesis = network.DefaultGenesisBlock()
		if validatorIdx >= 0 && validatorIdx < len(valKeys) {
			k := valKeys[validatorIdx]
			pk = &k
		}
	}

	if keyFile != "" {
		loaded, err := crypto.LoadOrCreateKeyFile(keyFile)
		if err != nil {
			log.Fatalf("load keyfile %s: %v", keyFile, err)
		}
		pk = &loaded
	}
	if faucetKeyFile != "" {
		loaded, err := crypto.LoadOrCreateKeyFile(faucetKeyFile)
		if err != nil {
			log.Fatalf("load faucet key %s: %v", faucetKeyFile, err)
		}
		faucetPK = &loaded
	}

	var seeds []string
	for _, s := range strings.Split(seedsFlag, ",") {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			seeds = append(seeds, trimmed)
		}
	}

	srv := makeServer(network.ServerOpts{
		ID:                nodeID,
		ChainID:           chainID,
		ChainName:         chainName,
		NativeSymbol:      symbol,
		PrivateKey:        pk,
		FaucetKey:         faucetPK,
		ListenAddr:        listenAddr,
		SeedNodes:         seeds,
		APIListenAddr:     apiAddr,
		DataDir:           filepath.Join(dataRoot, nodeID),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
		MinGasPrice:       minGasPrice,
		TokenCreateFee:    tokenCreateFee,
	})
	go srv.Start()

	waitForSignal()
	srv.Stop()
}

// defaultPoAValidators 基于固定种子确定性派生 3 个默认演示 PoA 验证者私钥与公钥集合。
func defaultPoAValidators() ([]crypto.PrivateKey, []crypto.PublicKey) {
	keys := []crypto.PrivateKey{
		crypto.NewPrivateKeyFromSeed("duanBlock-poa-validator-0"),
		crypto.NewPrivateKeyFromSeed("duanBlock-poa-validator-1"),
		crypto.NewPrivateKeyFromSeed("duanBlock-poa-validator-2"),
	}
	pubs := make([]crypto.PublicKey, len(keys))
	for i, k := range keys {
		pubs[i] = k.PublicKey()
	}
	return keys, pubs
}

// ethDecimals18 返回 10^18（即 1 个主币 DUAN 对应的最小精度 Wei 数量）。
func ethDecimals18() *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
}

// defaultDemoKeysAndAlloc 生成本地演示集群使用的发送方、接收方与水龙头密钥，以及创世初始余额分配表。
func defaultDemoKeysAndAlloc() (sender, receiver, faucet crypto.PrivateKey, alloc map[types.Address]*big.Int) {
	sender = crypto.NewPrivateKeyFromSeed("duanBlock-demo-sender")
	receiver = crypto.NewPrivateKeyFromSeed("duanBlock-demo-receiver")
	faucet = crypto.NewPrivateKeyFromSeed("duanBlock-demo-faucet")

	oneCoin := ethDecimals18()
	alloc = map[types.Address]*big.Int{
		sender.PublicKey().Address(): new(big.Int).Mul(big.NewInt(10_000), oneCoin),
		faucet.PublicKey().Address(): new(big.Int).Mul(big.NewInt(1_000_000), oneCoin),
	}
	return
}

// runDemo 启动本地 4 节点演示集群（3 个 PoA 验证者节点 + 1 个延迟 6 秒加入的同步节点），
// 并在首次启动时自动提交示例原生转账与 ERC-20 发币交易，直至收到系统中断信号优雅退出。
func runDemo(dataRoot string, blockTime time.Duration) {
	valKeys, valPubs := defaultPoAValidators()
	senderKey, receiverKey, faucetKey, alloc := defaultDemoKeysAndAlloc()
	genesis := network.DefaultGenesisBlock()
	chainID := big.NewInt(13370)

	v0, v1, v2 := valKeys[0], valKeys[1], valKeys[2]

	node0 := makeServer(network.ServerOpts{
		ID:                "NODE_0_VALIDATOR",
		ChainID:           chainID,
		ChainName:         "duanBlock Testnet",
		NativeSymbol:      "DUAN",
		PrivateKey:        &v0,
		FaucetKey:         &faucetKey,
		ListenAddr:        ":3000",
		SeedNodes:         []string{":3001"},
		APIListenAddr:     ":9991",
		DataDir:           filepath.Join(dataRoot, "node0"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
	})
	node1 := makeServer(network.ServerOpts{
		ID:                "NODE_1_VALIDATOR",
		ChainID:           chainID,
		ChainName:         "duanBlock Testnet",
		NativeSymbol:      "DUAN",
		PrivateKey:        &v1,
		FaucetKey:         &faucetKey,
		ListenAddr:        ":3001",
		SeedNodes:         []string{":3002"},
		APIListenAddr:     ":9992",
		DataDir:           filepath.Join(dataRoot, "node1"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
	})
	node2 := makeServer(network.ServerOpts{
		ID:                "NODE_2_VALIDATOR",
		ChainID:           chainID,
		ChainName:         "duanBlock Testnet",
		NativeSymbol:      "DUAN",
		PrivateKey:        &v2,
		FaucetKey:         &faucetKey,
		ListenAddr:        ":3002",
		SeedNodes:         []string{":3000"},
		APIListenAddr:     ":9993",
		DataDir:           filepath.Join(dataRoot, "node2"),
		Genesis:           genesis,
		GenesisAllocation: alloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
	})

	go node0.Start()
	go node1.Start()
	go node2.Start()

	var (
		node3Mu sync.Mutex
		node3   *network.Server
	)
	go func() {
		time.Sleep(6 * time.Second)
		srv := makeServer(network.ServerOpts{
			ID:                "NODE_3_SYNC",
			ChainID:           chainID,
			ChainName:         "duanBlock Testnet",
			NativeSymbol:      "DUAN",
			PrivateKey:        nil,
			FaucetKey:         &faucetKey,
			ListenAddr:        ":3003",
			SeedNodes:         []string{":3001"},
			APIListenAddr:     ":9994",
			DataDir:           filepath.Join(dataRoot, "node3"),
			Genesis:           genesis,
			GenesisAllocation: alloc,
			Validators:        valPubs,
			BlockTime:         blockTime,
		})
		node3Mu.Lock()
		node3 = srv
		node3Mu.Unlock()
		go srv.Start()
	}()

	time.Sleep(1500 * time.Millisecond)

	senderAddr := senderKey.PublicKey().Address()
	receiverAddr := receiverKey.PublicKey().Address()

	fmt.Println("============================================================")
	fmt.Println("duanBlock Testnet (MetaMask Compatible + ERC-20 + Explorer)")
	fmt.Printf("  ChainID         : %s (0x%x)\n", chainID.String(), chainID.Uint64())
	fmt.Printf("  Web UI & RPC    : http://localhost:9991\n")
	fmt.Printf("  TokenFactory    : %s\n", core.TokenFactoryAddress.Hex())
	fmt.Printf("  Faucet Address  : %s\n", faucetKey.PublicKey().Address().Hex())
	fmt.Printf("  Demo Sender     : %s\n", senderAddr.Hex())
	fmt.Printf("  Demo Receiver   : %s\n", receiverAddr.Hex())
	fmt.Println("============================================================")

	// Seed initial demo transactions once when demo sender hasn't transacted yet.
	if node0.Chain.AccountState.GetNonce(senderAddr) == 0 {
		nonce := uint64(0)
		// 1. Native DUAN transfer (5 DUAN)
		val5 := new(big.Int).Mul(big.NewInt(5), ethDecimals18())
		tx1 := &core.Transaction{
			ChainID:  chainID,
			Nonce:    nonce,
			GasPrice: big.NewInt(1_000_000_000),
			GasLimit: 21_000,
			To:       &receiverAddr,
			Value:    val5,
		}
		if err := tx1.SignEIP155(chainID, senderKey); err == nil {
			if h, err := submitRawEthTx("http://localhost:9991", tx1.RawBytes); err == nil {
				fmt.Printf("[DEMO] Submitted initial DUAN transfer: %s\n", h)
			}
		}

		// 2. Create a sample ERC-20 token (DemoCoin / DMC)
		supply := new(big.Int).Mul(big.NewInt(1_000_000), ethDecimals18())
		factoryAddr := core.TokenFactoryAddress
		tx2 := &core.Transaction{
			ChainID:  chainID,
			Nonce:    nonce + 1,
			GasPrice: big.NewInt(1_000_000_000),
			GasLimit: 150_000,
			To:       &factoryAddr,
			Value:    big.NewInt(0),
			Data:     core.EncodeCreateTokenCalldata("DemoCoin", "DMC", 18, supply),
		}
		if err := tx2.SignEIP155(chainID, senderKey); err == nil {
			if h, err := submitRawEthTx("http://localhost:9991", tx2.RawBytes); err == nil {
				tokAddr := core.ComputeContractAddress(senderAddr, nonce+1)
				fmt.Printf("[DEMO] Submitted initial CreateToken (DMC @ %s): %s\n", tokAddr.Hex(), h)
			}
		}
	}

	waitForSignal()
	fmt.Println("\n[DEMO] Shutting down nodes and flushing bbolt databases...")
	node0.Stop()
	node1.Stop()
	node2.Stop()
	node3Mu.Lock()
	n3 := node3
	node3Mu.Unlock()
	if n3 != nil {
		n3.Stop()
	}
}

// waitForSignal 阻塞等待 SIGINT 或 SIGTERM 系统信号，用于触发节点优雅停机。
func waitForSignal() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
}

// makeServer 封装 network.NewService，初始化失败时直接记录致命日志并退出程序。
func makeServer(opt network.ServerOpts) *network.Server {
	service, err := network.NewService(opt)
	if err != nil {
		log.Fatal(err)
	}
	return service
}

// submitRawEthTx 通过 HTTP POST 调用目标节点的 eth_sendRawTransaction JSON-RPC 接口提交已签名原始以太坊交易。
func submitRawEthTx(apiURL string, rawBytes []byte) (string, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_sendRawTransaction",
		"params":  []string{"0x" + hex.EncodeToString(rawBytes)},
	})
	resp, err := http.Post(apiURL+"/", "application/json", strings.NewReader(string(reqBody)))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var rpcResp struct {
		Result string `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return "", err
	}
	if rpcResp.Error != nil {
		return "", fmt.Errorf("rpc error: %s", rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

// runSendTx 查询发送方当前 Nonce 后构造并签名一笔 EIP-155 原生转账交易，提交到目标节点并轮询等待打包确认。
func runSendTx(apiURL string, senderKey crypto.PrivateKey, toAddr types.Address, amountDUAN float64) error {
	senderAddr := senderKey.PublicKey().Address()
	resp, err := http.Get(fmt.Sprintf("%s/account/%s", apiURL, senderAddr.Hex()))
	if err != nil {
		return fmt.Errorf("query sender account: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("query account HTTP %d: %s", resp.StatusCode, string(body))
	}

	var acc struct {
		Address          string `json:"address"`
		BalanceFormatted string `json:"balanceFormatted"`
		Nonce            uint64 `json:"nonce"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&acc); err != nil {
		return err
	}

	weiFloat := new(big.Float).Mul(big.NewFloat(amountDUAN), new(big.Float).SetInt(ethDecimals18()))
	weiVal, _ := weiFloat.Int(nil)

	statusResp, err := http.Get(fmt.Sprintf("%s/status", apiURL))
	if err != nil {
		return fmt.Errorf("query node status: %w", err)
	}
	defer statusResp.Body.Close()
	if statusResp.StatusCode >= 300 {
		body, _ := io.ReadAll(statusResp.Body)
		return fmt.Errorf("query status HTTP %d: %s", statusResp.StatusCode, string(body))
	}
	var status struct {
		ChainID uint64 `json:"chainId"`
	}
	if err := json.NewDecoder(statusResp.Body).Decode(&status); err != nil {
		return fmt.Errorf("decode status: %w", err)
	}
	if status.ChainID == 0 {
		return fmt.Errorf("node returned invalid chainId=0")
	}

	chainID := new(big.Int).SetUint64(status.ChainID)
	tx := &core.Transaction{
		ChainID:  chainID,
		Nonce:    acc.Nonce,
		GasPrice: big.NewInt(1_000_000_000),
		GasLimit: 21_000,
		To:       &toAddr,
		Value:    weiVal,
	}
	if err := tx.SignEIP155(chainID, senderKey); err != nil {
		return err
	}

	txHash, err := submitRawEthTx(apiURL, tx.RawBytes)
	if err != nil {
		return err
	}
	fmt.Printf("Submitted EIP-155 tx: %s (amount=%g DUAN, nonce=%d)\n", txHash, amountDUAN, acc.Nonce)

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		txResp, err := http.Get(fmt.Sprintf("%s/tx/%s", apiURL, txHash))
		if err == nil {
			body, _ := io.ReadAll(txResp.Body)
			txResp.Body.Close()
			if txResp.StatusCode == http.StatusOK {
				var detail struct {
					BlockHeight uint32 `json:"blockHeight"`
					BlockHash   string `json:"blockHash"`
					Success     bool   `json:"success"`
					Summary     string `json:"summary"`
				}
				if err := json.Unmarshal(body, &detail); err == nil && detail.BlockHash != "" {
					fmt.Printf("Confirmed! blockHeight=%d success=%v summary=%s\n", detail.BlockHeight, detail.Success, detail.Summary)
					return nil
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for tx %s confirmation", txHash)
}
