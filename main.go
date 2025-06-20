package main

import (
	"bytes"
	"fmt"
	"log"
	"math/rand"
	"strconv"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/yinfengjiujian/blockChain/core"
	"github.com/yinfengjiujian/blockChain/crypto"
	"github.com/yinfengjiujian/blockChain/network"
)

func main() {
	fmt.Println("hello world!")

	localNetwork := network.NewLocalTransport("LOCAL")

	remoteNetwork := network.NewLocalTransport("REMOTE")

	localNetwork.Connect(remoteNetwork)
	remoteNetwork.Connect(localNetwork)

	go func() {
		for {
			if err := sendTransaction(remoteNetwork, localNetwork.Addr()); err != nil {
				logrus.Error(err)
			}
			time.Sleep(1 * time.Second)
		}
	}()

	privaKey := crypto.GeneratePrivateKey()
	opt := network.ServerOpts{
		ID:         "LOCAL",
		PrivateKey: &privaKey,
		Transports: []network.Transport{localNetwork},
	}

	service, err := network.NewService(opt)
	if err != nil {
		log.Fatal(err)
	}

	service.Start()

}

func sendTransaction(tr network.Transport, to network.NetAddr) error {
	// 创建一个私钥
	privaKey := crypto.GeneratePrivateKey()
	// 随意生成字节的数据data
	data := []byte(strconv.FormatInt(int64(rand.Intn(1000000000)), 10))
	// 创建一个事务
	tx := core.NewTransaction(data)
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
