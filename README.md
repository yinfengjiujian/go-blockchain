# duanBlock (go-blockChain)

[English](README.en.md) | [中文](README.md)

[![CI](https://github.com/yinfengjiujian/go-blockchain/actions/workflows/ci.yml/badge.svg)](https://github.com/yinfengjiujian/go-blockchain/actions/workflows/ci.yml)

基于 **Go** 实现的轻量级 **PoA（权威证明）区块链系统**，原生兼容 **以太坊钱包（MetaMask 等）** 与 **ERC-20 标准接口**，内置 `bbolt` 增量持久化存储、P2P TCP 组网与分页同步、水龙头以及 Web 钱包控制台与区块浏览器。

---

## 核心特性

- **以太坊与 MetaMask 原生兼容**
  - 采用 **secp256k1** 椭圆曲线签名、**Keccak-256** `0x` 地址派生与 65 字节 `R/S/V` 可恢复签名（`Ecrecover`）。
  - 支持解码与验证以太坊 **RLP 原始交易**（Legacy / EIP-155、EIP-2930、EIP-1559），账户与代币余额采用 18 位小数 `*big.Int`（Wei）。
  - 提供标准 **Ethereum JSON-RPC 2.0** 接口（`eth_chainId`、`eth_blockNumber`、`eth_getBalance`、`eth_getTransactionCount`、`eth_gasPrice`、`eth_feeHistory`、`eth_estimateGas`、`eth_sendRawTransaction`、`eth_getTransactionByHash`、`eth_getTransactionReceipt`、`eth_call`、`eth_getCode`、`eth_getLogs` 等）。
- **内置系统 ERC-20 发币引擎**
  - 内置 `TokenFactory` 系统合约（`0x0000000000000000000000000000000000001000`），支持通过 MetaMask 一键调用 `createToken(name, symbol, decimals, totalSupply)` 发行新代币。
  - 原生支持 `name()`、`symbol()`、`decimals()`、`totalSupply()`、`balanceOf()`、`allowance()`、`transfer()`、`approve()`、`transferFrom()` 及标准 `Transfer` / `Approval` / `TokenCreated` 事件日志。
- **PoA 轮替共识与高可用同步**
  - 按 `Height % len(validators)` 轮替出块，支持**主验证者离线超时自动补位跳过**与同步期防分叉保护。
  - 基于 4 字节大端长度前缀 + `gob` 的 P2P TCP 通信，支持节点断线重连与按批分页同步。
- **原子状态执行与 `bbolt` 增量落盘**
  - 支持账户转账（递增 `Nonce` 防重放）、ERC-20、原生 NFT（`CollectionTx` / `MintTx`）以及栈式字节码虚拟机（VM），单笔执行失败自动回滚。
  - 通过 `bbolt` 在单个数据库事务内原子增量提交区块、交易索引、回执、日志、账户、代币和合约状态，支持停机重启无缝恢复。
- **测试网防刷与内置 Web 控制台**
  - 链上强制最低 `MinGasPrice`、发币创建费、全网 `Symbol` 唯一性校验、单账户 Mempool 限额、水龙头三层限流以及 HTTP `POST` 限流。
  - 访问节点 `GET /` 即可打开集**连接 MetaMask、水龙头领水、发币、转账、实时出块与交易明细查询**于一体的 Web 页面。

---

## 目录结构

```text
├── api/        # HTTP/RPC 服务封装与内置 Web 钱包/浏览器前端 (web_ui.go)
├── core/       # 区块链核心：区块、RLP 交易、ABI、ERC-20 状态、VM、PoA 验证、genesis 与 bbolt 存储
├── crypto/     # secp256k1 密钥、Keystore 文件管理、Keccak-256 与 Ecrecover
├── handlers/   # Ethereum JSON-RPC 2.0 处理器、Explorer REST API 与水龙头
├── network/    # P2P TCP 传输、节点服务、PoA 出块循环、分页同步与 TxPool
├── routes/     # Echo 路由注册、CORS 与 POST 限流中间件
├── types/      # Address / Hash / List 基础类型
├── util/       # 测试随机数据辅助
├── main.go     # 程序入口：支持 demo / init / node / send-tx 四种运行模式
├── Makefile    # 构建与测试快捷命令
├── USER_GUIDE.md     # 终端用户（MetaMask 玩家）操作手册
├── TESTNET_GUIDE.md  # 多机/单机测试网部署、发币、空投与 API 手册
└── TEAM_PLAYBOOK.md  # 测试网运维与团队演示手册
```

---

## 快速开始

### 1. 环境要求与编译
- Go `1.24+`

```bash
make build
# 生成可执行文件：./bin/duanBlock
```

运行全量竞态检测单元测试：

```bash
go test -count=1 -race ./...
```

### 2. 本地一键启动 4 节点演示集群
```bash
./bin/duanBlock --datadir ./data --block-time 5s
```
启动后浏览器打开 **`http://localhost:9991`** 即可连接 MetaMask 体验领水、发币、转账与实时区块浏览器。

### 3. 正式测试网初始化与独立节点启动
1. 生成 `genesis.json`、验证者私钥与水龙头私钥：
   ```bash
   ./bin/duanBlock --mode init --datadir ./testnet --validators 3 --block-time 5s
   ```
2. 分别启动验证节点（如需关闭水龙头可省略 `--faucet-key`；如需仅同步不出块可省略 `--keyfile`）：
   ```bash
   ./bin/duanBlock \
     --mode node \
     --id node0 \
     --listen :3000 \
     --api :9991 \
     --seeds 127.0.0.1:3001 \
     --genesis ./testnet/genesis.json \
     --keyfile ./testnet/keys/validator-0.json \
     --faucet-key ./testnet/keys/faucet.json \
     --datadir ./testnet/data
   ```

### 4. 命令行快速发送一笔测试交易
```bash
./bin/duanBlock --mode send-tx --amount 5 --api-url http://localhost:9991
```

---

## 核心 HTTP & JSON-RPC 接口

- `GET /`：Web 钱包控制台与实时区块浏览器
- `POST /`（或 `POST /rpc`）：Ethereum JSON-RPC 2.0 端点（兼容 MetaMask / `ethers.js` / `viem`）
- `GET /status`：查询 ChainID、当前区块高度、验证者集合与 `TokenFactory` 地址
- `GET /blocks?limit=20&offset=0`：分页获取最新区块列表
- `GET /block/:hashorid`：按高度或区块哈希查询区块与交易摘要
- `GET /tx/:hash`：按交易哈希查询详情、执行回执与事件日志
- `GET /account/:address`：查询账户主币余额、Nonce 及持有的 ERC-20 代币余额
- `GET /address/:address/txs`：查询指定地址的历史交易列表
- `GET /tokens` / `GET /token/:address`：查询链上已发行的全部代币或单个代币信息
- `POST /faucet`：水龙头领取测试主币（Body: `{"address":"0x..."}`）

---

## 相关文档

- [USER_GUIDE.md](USER_GUIDE.md) — 面向普通用户的 MetaMask 接入、领水、发币、转账与浏览器查询指南
- [TESTNET_GUIDE.md](TESTNET_GUIDE.md) — 测试网部署、自建同步节点加入、空投脚本与 API 参考
- [TEAM_PLAYBOOK.md](TEAM_PLAYBOOK.md) — 团队测试网后台守护运行与日常运维手册
