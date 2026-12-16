package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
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
	"github.com/yinfengjiujian/blockChain/util"
)

func main() {
	mode := flag.String("mode", "demo", "run mode: demo (4-node cluster), node (single node), or send-tx (submit & track a tx)")
	nodeID := flag.String("id", "node-0", "node ID")
	listenAddr := flag.String("listen", ":3000", "P2P TCP listen address")
	apiAddr := flag.String("api", ":9991", "HTTP API listen address")
	seedsFlag := flag.String("seeds", "", "comma-separated seed node addresses")
	dataDir := flag.String("datadir", "./data", "root data directory for bbolt persistence")
	validatorIdx := flag.Int("validator-index", -1, "PoA validator index (0, 1, 2) or -1 for non-validator")
	blockTime := flag.Duration("block-time", 2*time.Second, "PoA block interval")
	apiURL := flag.String("api-url", "http://localhost:9991", "target node HTTP API base URL for send-tx mode")
	amount := flag.Uint64("amount", 50, "transfer amount for send-tx mode")
	flag.Parse()

	valKeys, valPubs := defaultPoAValidators()
	senderKey, receiverKey, nftOwnerKey, genesisAlloc := defaultDemoAccounts()
	genesis := network.DefaultGenesisBlock()

	if *mode == "send-tx" {
		if err := runSendTx(strings.TrimRight(*apiURL, "/"), senderKey, receiverKey.PublicKey(), *amount); err != nil {
			log.Fatal(err)
		}
		return
	}

	if *mode == "node" {
		var pk *crypto.PrivateKey
		if *validatorIdx >= 0 && *validatorIdx < len(valKeys) {
			k := valKeys[*validatorIdx]
			pk = &k
		}
		var seeds []string
		for _, s := range strings.Split(*seedsFlag, ",") {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				seeds = append(seeds, trimmed)
			}
		}

		srv := makeServer(network.ServerOpts{
			ID:                *nodeID,
			PrivateKey:        pk,
			ListenAddr:        *listenAddr,
			SeedNodes:         seeds,
			APIListenAddr:     *apiAddr,
			DataDir:           filepath.Join(*dataDir, *nodeID),
			Genesis:           genesis,
			GenesisAllocation: genesisAlloc,
			Validators:        valPubs,
			BlockTime:         *blockTime,
		})
		go srv.Start()

		waitForSignal()
		srv.Stop()
		return
	}

	runDemo(valKeys, valPubs, senderKey, receiverKey, nftOwnerKey, genesis, genesisAlloc, *dataDir, *blockTime)
}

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

func defaultDemoAccounts() (sender, receiver, nftOwner crypto.PrivateKey, alloc map[types.Address]uint64) {
	sender = crypto.NewPrivateKeyFromSeed("duanBlock-demo-sender")
	receiver = crypto.NewPrivateKeyFromSeed("duanBlock-demo-receiver")
	nftOwner = crypto.NewPrivateKeyFromSeed("duanBlock-demo-nft-owner")

	alloc = map[types.Address]uint64{
		sender.PublicKey().Address():   10000,
		nftOwner.PublicKey().Address(): 10000,
	}
	return
}

func runDemo(
	valKeys []crypto.PrivateKey,
	valPubs []crypto.PublicKey,
	senderKey, receiverKey, nftOwnerKey crypto.PrivateKey,
	genesis *core.Block,
	genesisAlloc map[types.Address]uint64,
	dataRoot string,
	blockTime time.Duration,
) {
	v0, v1, v2 := valKeys[0], valKeys[1], valKeys[2]

	node0 := makeServer(network.ServerOpts{
		ID:                "NODE_0_VALIDATOR",
		PrivateKey:        &v0,
		ListenAddr:        ":3000",
		SeedNodes:         []string{":3001"},
		APIListenAddr:     ":9991",
		DataDir:           filepath.Join(dataRoot, "node0"),
		Genesis:           genesis,
		GenesisAllocation: genesisAlloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
	})
	node1 := makeServer(network.ServerOpts{
		ID:                "NODE_1_VALIDATOR",
		PrivateKey:        &v1,
		ListenAddr:        ":3001",
		SeedNodes:         []string{":3002"},
		APIListenAddr:     ":9992",
		DataDir:           filepath.Join(dataRoot, "node1"),
		Genesis:           genesis,
		GenesisAllocation: genesisAlloc,
		Validators:        valPubs,
		BlockTime:         blockTime,
	})
	node2 := makeServer(network.ServerOpts{
		ID:                "NODE_2_VALIDATOR",
		PrivateKey:        &v2,
		ListenAddr:        ":3002",
		SeedNodes:         []string{":3000"},
		APIListenAddr:     ":9993",
		DataDir:           filepath.Join(dataRoot, "node2"),
		Genesis:           genesis,
		GenesisAllocation: genesisAlloc,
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
		time.Sleep(8 * time.Second)
		fmt.Println("\n[DEMO] Starting late-joining follower NODE_3_SYNC (:3003, API :9994) to demonstrate block sync...")
		srv := makeServer(network.ServerOpts{
			ID:                "NODE_3_SYNC",
			PrivateKey:        nil, // follower node: syncs blocks without producing
			ListenAddr:        ":3003",
			SeedNodes:         []string{":3001"},
			APIListenAddr:     ":9994",
			DataDir:           filepath.Join(dataRoot, "node3"),
			Genesis:           genesis,
			GenesisAllocation: genesisAlloc,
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
	nftOwnerAddr := nftOwnerKey.PublicKey().Address()

	fmt.Println("============================================================")
	fmt.Println("duanBlock PoA + Disk Persistence Demo Running")
	fmt.Printf("  Data dir        : %s\n", dataRoot)
	fmt.Printf("  Sender account  : %s\n", senderAddr)
	fmt.Printf("  Receiver account: %s\n", receiverAddr)
	fmt.Printf("  NFT Owner       : %s\n", nftOwnerAddr)
	fmt.Println("  HTTP APIs:")
	fmt.Println("    Node 0 Status : http://localhost:9991/status")
	fmt.Println("    Node 3 Status : http://localhost:9994/status (after 8s sync)")
	fmt.Printf("    Sender Account: http://localhost:9991/account/%s\n", senderAddr)
	fmt.Println("    Block Query   : http://localhost:9991/block/1")
	fmt.Println("============================================================")

	// Query current persisted nonces so restarts continue seamlessly on top of disk state.
	senderNonce := node0.Chain.AccountState.GetNonce(senderAddr)
	nftNonce := node0.Chain.AccountState.GetNonce(nftOwnerAddr)

	if txHash, err := sendTransferTransaction(senderKey, receiverKey.PublicKey(), 200, int64(senderNonce)); err != nil {
		log.Printf("transfer tx failed: %v", err)
	} else {
		fmt.Printf("[DEMO] Submitted transfer tx: %s (nonce=%d, amount=200)\n", txHash, senderNonce)
	}

	colHash, err := createCollectionTx(nftOwnerKey, int64(nftNonce))
	if err != nil {
		log.Printf("create collection tx failed: %v", err)
	} else {
		fmt.Printf("[DEMO] Submitted NFT collection tx: %s (nonce=%d)\n", colHash, nftNonce)
		nftNonce++

		go func(startNonce uint64) {
			// Wait a block so the collection is committed before minting against it.
			time.Sleep(blockTime + 500*time.Millisecond)
			for i := 0; i < 3; i++ {
				mintHash, err := nftMinter(nftOwnerKey, colHash, int64(startNonce+uint64(i)))
				if err != nil {
					log.Printf("mint tx failed: %v", err)
					continue
				}
				fmt.Printf("[DEMO] Submitted NFT mint tx #%d: %s (nonce=%d)\n", i+1, mintHash, startNonce+uint64(i))
				time.Sleep(blockTime)
			}
		}(nftNonce)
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

func waitForSignal() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
}

func makeServer(opt network.ServerOpts) *network.Server {
	service, err := network.NewService(opt)
	if err != nil {
		log.Fatal(err)
	}
	return service
}

func submitTxToURL(apiURL string, tx *core.Transaction) (types.Hash, error) {
	buf := &bytes.Buffer{}
	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
		return types.Hash{}, err
	}

	resp, err := http.Post(apiURL+"/submit/tx", "application/octet-stream", buf)
	if err != nil {
		return types.Hash{}, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return types.Hash{}, fmt.Errorf("submit tx HTTP %d: %s", resp.StatusCode, string(body))
	}
	return tx.Hash(core.TxHasher{}), nil
}

func submitTxOverHTTP(tx *core.Transaction) (types.Hash, error) {
	return submitTxToURL("http://localhost:9991", tx)
}

func runSendTx(apiURL string, senderKey crypto.PrivateKey, toPub crypto.PublicKey, amount uint64) error {
	senderAddr := senderKey.PublicKey().Address().String()
	resp, err := http.Get(fmt.Sprintf("%s/account/%s", apiURL, senderAddr))
	if err != nil {
		return fmt.Errorf("query sender account: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("query account HTTP %d: %s", resp.StatusCode, string(body))
	}

	var acc struct {
		Address string `json:"address"`
		Balance uint64 `json:"balance"`
		Nonce   uint64 `json:"nonce"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&acc); err != nil {
		return fmt.Errorf("decode account response: %w", err)
	}

	fmt.Printf("Sender: %s (balance=%d, nextNonce=%d)\n", acc.Address, acc.Balance, acc.Nonce)

	tx := core.NewTransaction(nil)
	tx.To = toPub
	tx.Value = amount
	tx.Nonce = int64(acc.Nonce)
	if err := tx.Sign(senderKey); err != nil {
		return err
	}

	txHash, err := submitTxToURL(apiURL, tx)
	if err != nil {
		return err
	}
	fmt.Printf("Submitted tx: %s (amount=%d, to=%s)\n", txHash, amount, toPub.Address())
	fmt.Println("Waiting for block inclusion...")

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		txResp, err := http.Get(fmt.Sprintf("%s/tx/%s", apiURL, txHash))
		if err == nil {
			body, _ := io.ReadAll(txResp.Body)
			txResp.Body.Close()
			if txResp.StatusCode == http.StatusOK {
				var detail struct {
					Hash    string          `json:"hash"`
					Receipt *core.TxReceipt `json:"receipt"`
				}
				if err := json.Unmarshal(body, &detail); err == nil && detail.Receipt != nil {
					fmt.Printf("Confirmed! blockHeight=%d blockHash=%s success=%v\n",
						detail.Receipt.BlockHeight, detail.Receipt.BlockHash, detail.Receipt.Success)
					fmt.Println("\nCheck this block & tx across all nodes:")
					for _, port := range []int{9991, 9992, 9993, 9994, 9995, 9996} {
						fmt.Printf("  curl -s http://localhost:%d/block/%d\n", port, detail.Receipt.BlockHeight)
					}
					fmt.Printf("  curl -s %s/tx/%s\n", apiURL, txHash)
					return nil
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}

	return fmt.Errorf("timed out waiting for tx %s confirmation", txHash)
}

func sendTransferTransaction(privKey crypto.PrivateKey, toPub crypto.PublicKey, value uint64, nonce int64) (types.Hash, error) {
	tx := core.NewTransaction(nil)
	tx.To = toPub
	tx.Value = value
	tx.Nonce = nonce

	if err := tx.Sign(privKey); err != nil {
		return types.Hash{}, err
	}
	return submitTxOverHTTP(tx)
}

func createCollectionTx(privKey crypto.PrivateKey, nonce int64) (types.Hash, error) {
	constraint := contract()
	tx := core.NewTransaction(constraint)
	tx.Type = core.TxTypeCollection
	tx.Nonce = nonce
	tx.TxInner = core.CollectionTx{
		Fee:      200,
		MetaData: []byte("chicken and egg collection!"),
	}
	if err := tx.Sign(privKey); err != nil {
		return types.Hash{}, err
	}
	return submitTxOverHTTP(tx)
}

func nftMinter(privKey crypto.PrivateKey, collection types.Hash, nonce int64) (types.Hash, error) {
	metaData := map[string]any{
		"power":  8,
		"health": 100,
		"color":  "green",
		"rare":   "yes",
	}

	metaBuf := new(bytes.Buffer)
	if err := json.NewEncoder(metaBuf).Encode(metaData); err != nil {
		return types.Hash{}, err
	}

	constraint := contract()
	tx := core.NewTransaction(constraint)
	tx.Type = core.TxTypeMint
	tx.Nonce = nonce
	tx.TxInner = core.MintTx{
		Fee:             200,
		NFT:             util.RandomHash(),
		MetaData:        metaBuf.Bytes(),
		Collection:      collection,
		CollectionOwner: privKey.PublicKey(),
	}
	if err := tx.Sign(privKey); err != nil {
		return types.Hash{}, err
	}
	return submitTxOverHTTP(tx)
}

func contract() []byte {
	data := []byte{0x02, 0x0a, 0x03, 0x0a, 0x0b, 0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0x0f}
	pushFOO := []byte{0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0xae}
	data = append(data, pushFOO...)
	return data
}
