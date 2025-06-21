package main

import (
	"bytes"
	"fmt"
	"log"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/network"
)

func main() {
	localNetwork := network.NewLocalTransport("LOCAL")

	remoteA := network.NewLocalTransport("REMOTE_A")
	remoteB := network.NewLocalTransport("REMOTE_B")
	remoteC := network.NewLocalTransport("REMOTE_C")

	localNetwork.Connect(remoteA)
	remoteA.Connect(remoteB)
	remoteB.Connect(remoteC)

	remoteA.Connect(localNetwork)

	initRemoteServers([]network.Transport{remoteA, remoteB, remoteC})
	go func() {
		for {
			if err := sendTransaction(remoteA, localNetwork.Addr()); err != nil {
				logrus.Error(err)
			}
			time.Sleep(2 * time.Second)
		}
	}()

	// go func() {
	// 	time.Sleep(7 * time.Second)
	// 	remote_late := network.NewLocalTransport("late_remote")
	// 	remoteC.Connect(remote_late)
	// 	lateServer := makeServer(string(remote_late.Addr()), remote_late, nil)
	// 	go lateServer.Start()
	// }()

	privaKey := crypto.GeneratePrivateKey()
	localServer := makeServer("LOCAL", localNetwork, &privaKey)
	localServer.Start()
}

func initRemoteServers(trs []network.Transport) {
	for i, tr := range trs {
		id := fmt.Sprintf("remote_%d", i)
		s := makeServer(id, tr, nil)
		go s.Start()
	}
}

func makeServer(id string, tr network.Transport, pk *crypto.PrivateKey) *network.Server {
	opt := network.ServerOpts{
		ID:         id,
		PrivateKey: pk,
		Transports: []network.Transport{tr},
	}

	service, err := network.NewService(opt)
	if err != nil {
		log.Fatal(err)
	}
	return service
}

func sendTransaction(tr network.Transport, to network.NetAddr) error {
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
		return err
	}
	msg := network.NewMessage(network.MessageTypeTx, buf.Bytes())

	return tr.SendMessage(to, msg.Bytes())
}

func contract() []byte {
	data := []byte{0x02, 0x0a, 0x03, 0x0a, 0x0b, 0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0x0f}
	pushFOO := []byte{0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0xae}
	data = append(data, pushFOO...)
	return data
}
