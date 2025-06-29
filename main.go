package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/network"
	"github.com/yinfengjiujian/blockChain/types"
	"github.com/yinfengjiujian/blockChain/util"
)

func main() {
	privaKey := crypto.GeneratePrivateKey()
	localNde := makeServer("LOCAL_XXXX_NODE", &privaKey, ":3000", []string{":3001"}, ":9991")
	// 创建账户，并且赋值一定的金额
	fromAcc, _ := localNde.Chain.AccountState.GetAccount(privaKey.PublicKey().Address())
	fromAcc.Balance = uint64(2000)
	go localNde.Start()

	privaKeyOne := crypto.GeneratePrivateKey()
	remoteOne := makeServer("REMOTE_ONE_NODE", &privaKeyOne, ":3001", []string{":3002"}, "")
	// 创建账户，并且赋值一定的金额
	remote_A_Acc, _ := remoteOne.Chain.AccountState.GetAccount(privaKey.PublicKey().Address())
	remote_A_Acc.Balance = uint64(2000)
	go remoteOne.Start()

	privaKeyTwo := crypto.GeneratePrivateKey()
	remoteTwo := makeServer("REMOTE_TWO_NODE", &privaKeyTwo, ":3002", nil, "")
	// 创建账户，并且赋值一定的金额
	remote_B_Acc, _ := remoteTwo.Chain.AccountState.GetAccount(privaKey.PublicKey().Address())
	remote_B_Acc.Balance = uint64(2000)
	go remoteTwo.Start()

	go func() {
		time.Sleep(20 * time.Second)
		privaKeyThree := crypto.GeneratePrivateKey()
		remoteThree := makeServer("LATE_THREE_NODE", &privaKeyThree, ":3003", []string{":3001"}, "")
		// 创建账户，并且赋值一定的金额
		remote_C_Acc, _ := remoteThree.Chain.AccountState.GetAccount(privaKey.PublicKey().Address())
		remote_C_Acc.Balance = uint64(2000)
		go remoteThree.Start()

	}()

	time.Sleep(1 * time.Second)

	// 发送链上转账金额 事务交易
	if err := sendTransferTransaction(privaKey); err != nil {
		panic(err)
	}

	// 模拟链上创建NFT交易事务
	collectionOwnerPrivKey := crypto.GeneratePrivateKey()
	collectionHash := createCollectionTx(collectionOwnerPrivKey)
	txSendTicker := time.NewTicker(1 * time.Second)
	go func() {
		for i := 0; i < 20; i++ {
			nftMinter(collectionOwnerPrivKey, collectionHash)

			<-txSendTicker.C
		}
	}()

	select {}
}

func makeServer(id string, pk *crypto.PrivateKey, addr string, seedNodes []string, apiListenAddr string) *network.Server {
	opt := network.ServerOpts{
		APIListenAddr: apiListenAddr,
		ID:            id,
		PrivateKey:    pk,
		ListenAddr:    addr,
		SeedNodes:     seedNodes,
	}

	service, err := network.NewService(opt)
	if err != nil {
		log.Fatal(err)
	}
	return service
}

func sendTransferTransaction(privKey crypto.PrivateKey) error {
	toPrivKey := crypto.GeneratePrivateKey()
	tx := core.NewTransaction(nil)
	tx.To = toPrivKey.PublicKey()
	tx.Value = 200

	if err := tx.Sign(privKey); err != nil {
		return err
	}

	buf := &bytes.Buffer{}
	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
		panic(err)
	}

	req, err := http.NewRequest("POST", "http://localhost:9991/submit/tx", buf)
	if err != nil {
		panic(err)
	}

	client := http.Client{}
	_, err = client.Do(req)

	return err
}

func createCollectionTx(privKey crypto.PrivateKey) types.Hash {
	constraint := contract()
	tx := core.NewTransaction(constraint)
	tx.TxInner = core.CollectionTx{
		Fee:      200,
		MetaData: []byte("chicken and egg collection!"),
	}
	tx.Sign(privKey)

	buf := &bytes.Buffer{}
	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
		panic(err)
	}

	req, err := http.NewRequest("POST", "http://localhost:9991/submit/tx", buf)
	if err != nil {
		panic(err)
	}

	client := http.Client{}
	_, err = client.Do(req)
	if err != nil {
		panic(err)
	}

	return tx.Hash(core.TxHasher{})
}

func nftMinter(privKey crypto.PrivateKey, collection types.Hash) {
	metaData := map[string]any{
		"power":  8,
		"health": 100,
		"color":  "green",
		"rare":   "yes",
	}

	metaBuf := new(bytes.Buffer)
	if err := json.NewEncoder(metaBuf).Encode(metaData); err != nil {
		panic(err)
	}

	constraint := contract()
	tx := core.NewTransaction(constraint)
	tx.TxInner = core.MintTx{
		Fee:             200,
		NFT:             util.RandomHash(),
		MetaData:        metaBuf.Bytes(),
		Collection:      collection,
		CollectionOwner: privKey.PublicKey(),
	}
	tx.Sign(privKey)

	buf := &bytes.Buffer{}
	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
		panic(err)
	}

	req, err := http.NewRequest("POST", "http://localhost:9991/submit/tx", buf)
	if err != nil {
		panic(err)
	}

	client := http.Client{}
	_, err = client.Do(req)
	if err != nil {
		panic(err)
	}
}

func contract() []byte {
	data := []byte{0x02, 0x0a, 0x03, 0x0a, 0x0b, 0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0x0f}
	pushFOO := []byte{0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0xae}
	data = append(data, pushFOO...)
	return data
}
