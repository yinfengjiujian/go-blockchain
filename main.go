package main

import (
	"bytes"
	"log"
	"net/http"
	"time"

	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/network"
)

func main() {
	privaKey := crypto.GeneratePrivateKey()
	localNde := makeServer("LOCAL_XXXX_NODE", &privaKey, ":3000", []string{":3001"}, ":9991")
	go localNde.Start()

	privaKeyOne := crypto.GeneratePrivateKey()
	remoteOne := makeServer("REMOTE_ONE_NODE", &privaKeyOne, ":3001", []string{":3002"}, ":9992")
	go remoteOne.Start()

	privaKeyTwo := crypto.GeneratePrivateKey()
	remoteTwo := makeServer("REMOTE_TWO_NODE", &privaKeyTwo, ":3002", nil, ":9993")
	go remoteTwo.Start()

	go func() {
		time.Sleep(20 * time.Second)
		privaKeyThree := crypto.GeneratePrivateKey()
		remoteThree := makeServer("LATE_THREE_NODE", &privaKeyThree, ":3003", []string{":3001"}, ":9994")
		go remoteThree.Start()

	}()

	time.Sleep(1 * time.Second)

	txSendTicker := time.NewTicker(1 * time.Second)
	go func() {
		for {
			postTxSendBlock()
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

func postTxSendBlock() {
	// 创建一个私钥
	privaKey := crypto.GeneratePrivateKey()
	// 随意生成字节的数据data
	// data := []byte(strconv.FormatInt(int64(rand.Intn(1000000000)), 10))
	contract := contract()
	// 创建一个事务
	tx := core.NewTransaction(contract)
	// 利用私钥对事务进行签名
	tx.Sign(privaKey)
	// 再把事务进行编码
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

// func txSender(addr string) {
// 	conn, err := net.Dial("tcp", addr)
// 	if err != nil {
// 		panic(err)
// 	}

// 	// 创建一个私钥
// 	privaKey := crypto.GeneratePrivateKey()
// 	// 随意生成字节的数据data
// 	// data := []byte(strconv.FormatInt(int64(rand.Intn(1000000000)), 10))
// 	contract := contract()
// 	// 创建一个事务
// 	tx := core.NewTransaction(contract)
// 	// 利用私钥对事务进行签名
// 	tx.Sign(privaKey)
// 	// 再把事务进行编码
// 	buf := &bytes.Buffer{}
// 	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
// 		panic(err)
// 	}
// 	msg := network.NewMessage(network.MessageTypeTx, buf.Bytes())
// 	_, err = conn.Write(msg.Bytes())
// 	if err != nil {
// 		panic(err)
// 	}
// }

// initRemoteServers(transports)
// localNode := transports[0]
// remoteNodeA := transports[1]
// remoteNodeC := transports[3]

// go func() {
// 	for {
// 		if err := sendTransaction(remoteNodeA, localNode.Addr()); err != nil {
// 			logrus.Error(err)
// 		}
// 		time.Sleep(2 * time.Second)
// 	}
// }()

// go func() {
// 	time.Sleep(10 * time.Second)
// 	remote_late := network.NewLocalTransport("late_remote")
// 	remoteNodeC.Connect(remote_late)
// 	lateServer := makeServer(string(remote_late.Addr()), remote_late, nil)
// 	go lateServer.Start()
// }()

// privaKey := crypto.GeneratePrivateKey()
// localServer := makeServer("LOCAL", transports[0], &privaKey)
// localServer.Start()

// func sendGetStatusMessage(tr network.Transport, to network.NetAddr) error {
// 	var (
// 		getStatusMsg = new(network.GetStatusMessage)
// 		buf          = new(bytes.Buffer)
// 	)
// 	if err := gob.NewEncoder(buf).Encode(getStatusMsg); err != nil {
// 		return err
// 	}
// 	msg := network.NewMessage(network.MessageTypeGetStatus, buf.Bytes())
// 	return tr.SendMessage(to, msg.Bytes())
// }

// func sendTransaction(tr network.Transport, to network.NetAddr) error {
// 	// 创建一个私钥
// 	privaKey := crypto.GeneratePrivateKey()
// 	// 随意生成字节的数据data
// 	// data := []byte(strconv.FormatInt(int64(rand.Intn(1000000000)), 10))
// 	contract := contract()
// 	// 创建一个事务
// 	tx := core.NewTransaction(contract)
// 	// 利用私钥对事务进行签名
// 	tx.Sign(privaKey)
// 	// 再把事务进行编码
// 	buf := &bytes.Buffer{}
// 	if err := tx.Encode(core.NewGobTxEncoder(buf)); err != nil {
// 		return err
// 	}
// 	msg := network.NewMessage(network.MessageTypeTx, buf.Bytes())

// 	return tr.SendMessage(to, msg.Bytes())
// }

func contract() []byte {
	data := []byte{0x02, 0x0a, 0x03, 0x0a, 0x0b, 0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0x0f}
	pushFOO := []byte{0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0xae}
	data = append(data, pushFOO...)
	return data
}
