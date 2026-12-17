# duanBlock 测试网部署、发币、空投与钱包使用指南

本链是一个**原生兼容以太坊钱包（MetaMask 等）与标准 ERC-20 接口**的 PoA（权威证明）区块链。  
节点自带 **Ethereum JSON-RPC 2.0 服务**、**水龙头（Faucet）** 以及 **Web 钱包控制台与区块浏览器**。

---

## 目录
1. [环境准备与编译](#1-环境准备与编译)
2. [部署启动（本地演示 & 多机测试网）](#2-部署启动本地演示--多机测试网)
3. [关于钱包：如何创建？是否任何钱包都能接入？](#3-关于钱包如何创建是否任何钱包都能接入)
4. [如何连接测试网并领取主币（DUAN）](#4-如何连接测试网并领取主币duan)
5. [如何自己发布一个币（ERC-20）](#5-如何自己发布一个币erc-20)
6. [如何给其他钱包空投（主币 & 自定义币）](#6-如何给其他钱包空投主币--自定义币)
7. [钱包之间互相转账 & 查看交易明细](#7-钱包之间互相转账--查看交易明细)
8. [常用接口速查与常见问题](#8-常用接口速查与常见问题)

---

## 1. 环境准备与编译

- Go 版本：1.24+
- 在项目根目录执行编译：

```bash
make build
# 生成可执行文件: ./bin/duanBlock
```

如需运行单元测试（含竞态检测）：

```bash
go test -count=1 -race ./...
```

---

## 2. 部署启动（本地演示 & 多机测试网）

> 如果你之前运行过旧版本，建议先清理旧数据目录再启动：
> ```bash
> rm -rf ./data
> ```

### 方式 A：本地一键体验（4 节点集群）

适合你自己在本地先体验完整功能（自动启动 3 个 PoA 出块节点 + 1 个同步节点，并在首块后自动发一笔示例转账和示例代币 `DemoCoin / DMC`）：

```bash
./bin/duanBlock --datadir ./data --block-time 5s
```

启动后，用浏览器打开：**`http://localhost:9991`**

各节点端口说明：
| 节点 | 角色 | P2P TCP 端口 | HTTP / JSON-RPC / Web 页面端口 |
| :--- | :--- | :--- | :--- |
| `node0` | PoA 验证者 0 + 水龙头 | `:3000` | `:9991` |
| `node1` | PoA 验证者 1 | `:3001` | `:9992` |
| `node2` | PoA 验证者 2 | `:3002` | `:9993` |
| `node3` | 延迟接入的同步节点 | `:3003` | `:9994` |

---

### 方式 B：用一台 Mac mini 部署所有核心节点（推荐团队内网实战）

在一台 Mac mini 上同时运行 3 个 PoA 出块节点组成主链，其他组员既可以**直接打开网页/连 MetaMask 玩**，也可以在**自己电脑上启动一个节点加入你的 P2P 网络**。

#### 第 1 步：在 Mac mini 上初始化创世配置与密钥
```bash
./bin/duanBlock --mode init --datadir ./testnet --validators 3 --block-time 5s
```
执行后会在 `./testnet` 生成：
- `./testnet/genesis.json`：全网统一的创世配置（含 `chainId=13370`、`blockTimeMs=5000`、3 个验证者公钥、水龙头初始余额 `1,000,000 DUAN`）
- `./testnet/keys/validator-0.json`、`validator-1.json`、`validator-2.json`：3 个验证者节点私钥（**仅保留在 Mac mini，不要发给别人**）
- `./testnet/keys/faucet.json`：水龙头账户私钥（**仅保留在 Mac mini**）

> 提示：如果希望创世时直接给组员地址预分配主币，可在启动前修改 `./testnet/genesis.json` 的 `"alloc"`（单位 Wei，`1 DUAN = 1000000000000000000`）。

#### 第 2 步：查 Mac mini 局域网 IP 并防止机器休眠
```bash
# 查看 Mac mini 的局域网 IP（例如 192.168.1.88）
ipconfig getifaddr en0

# 启动前可保持系统不休眠（避免锁屏/节能导致出块中断），或在系统设置里关闭自动睡眠
caffeinate -s &
```

#### 第 3 步：在 Mac mini 后台启动全部 3 个验证节点
- `node0` 的 P2P 端口 `:3000` 和 Web/RPC 端口 `:9991` 对外（局域网）监听，方便组员连接和节点同步；
- `node1`、`node2` 的 HTTP API 仅绑定 `127.0.0.1` 避免多余端口暴露。

```bash
mkdir -p ./testnet/logs

# 节点 0：对外提供 Web 浏览器 + MetaMask RPC + 水龙头(:9991) + P2P 入口(:3000)
nohup ./bin/duanBlock --mode node --id node0 \
  --listen :3000 --api :9991 --seeds 127.0.0.1:3001 \
  --genesis ./testnet/genesis.json \
  --keyfile ./testnet/keys/validator-0.json \
  --faucet-key ./testnet/keys/faucet.json \
  --datadir ./testnet/data > ./testnet/logs/node0.log 2>&1 &

# 节点 1：验证者 1
nohup ./bin/duanBlock --mode node --id node1 \
  --listen 127.0.0.1:3001 --api 127.0.0.1:9992 --seeds 127.0.0.1:3002 \
  --genesis ./testnet/genesis.json \
  --keyfile ./testnet/keys/validator-1.json \
  --datadir ./testnet/data > ./testnet/logs/node1.log 2>&1 &

# 节点 2：验证者 2
nohup ./bin/duanBlock --mode node --id node2 \
  --listen 127.0.0.1:3002 --api 127.0.0.1:9993 --seeds 127.0.0.1:3000 \
  --genesis ./testnet/genesis.json \
  --keyfile ./testnet/keys/validator-2.json \
  --datadir ./testnet/data > ./testnet/logs/node2.log 2>&1 &
```

验证 Mac mini 节点是否运行正常：
```bash
curl -s http://127.0.0.1:9991/status | python3 -m json.tool
tail -f ./testnet/logs/node0.log
```
*(若需停机重启，执行 `pkill -INT duanBlock` 让数据库安全刷盘后关闭；下次重新执行上述启动命令即可从 `./testnet/data` 恢复高度继续出块。)*

#### 第 4 步：Mac mini 跑起来后，组员怎么玩？

**玩法 1（最省事，不自己起节点）：直接连 Mac mini**
- 如果组员用 `curl` / `ethers.js` 脚本，直接连 `http://<Mac_mini_IP>:9991` 即可；
- 如果组员用浏览器 **MetaMask**：因为现代浏览器在非 `localhost` 的纯 HTTP（如 `http://192.168.1.88:9991`）下可能会限制钱包插件注入，推荐以下任一种解决方式：
  - **推荐 A（零配置）**：组员按下面「方式 C」在自己电脑本地起一个同步节点，然后访问自己本机的 `http://localhost:9995`；
  - **推荐 B（SSH 端口转发）**：组员执行 `ssh -L 9991:127.0.0.1:9991 <用户名>@<Mac_mini_IP>` 后，在本地浏览器打开 `http://localhost:9991`；
  - **推荐 C（公网/内网 HTTPS 反代）**：在 Mac mini 上用 Nginx / Caddy 将 `:9991` 反代为 HTTPS 域名。

---

### 方式 C：组员自己在电脑上启动一个节点加入你的链

组员如果想在自己的电脑（Mac / Windows / Linux）独立跑一个同步全节点连进 Mac mini，按以下 4 步操作即可：

#### 1. 获取两个文件（由 Mac mini 管理员发给组员）
- **`genesis.json`**：把 Mac mini 上的 `./testnet/genesis.json` 发给组员（**全网必须完全一致**，切勿把 `keys/` 私钥发给组员）；
- **对应系统的 `duanBlock` 可执行文件**：如果组员电脑和 Mac mini 系统/芯片不同，可在 Mac mini 上提前交叉编译后发给他们：
  ```bash
  # Apple Silicon Mac (M1/M2/M3/M4)
  GOOS=darwin GOARCH=arm64 go build -o ./dist/duanBlock-mac-arm64 .
  # Intel Mac
  GOOS=darwin GOARCH=amd64 go build -o ./dist/duanBlock-mac-amd64 .
  # Linux (x86_64)
  GOOS=linux GOARCH=amd64 go build -o ./dist/duanBlock-linux-amd64 .
  # Windows (x86_64)
  GOOS=windows GOARCH=amd64 go build -o ./dist/duanBlock-win.exe .
  ```

#### 2. 组员在本机启动节点连入 Mac mini
组员把拿到的 `duanBlock` 和 `genesis.json` 放在同一个目录，执行（**不要传 `--keyfile`**，表示以同步跟随节点加入）：

```bash
# 把 192.168.1.88 换成 Mac mini 的实际局域网 IP；--id 可改成自己名字
./duanBlock \
  --mode node \
  --id alice-node \
  --listen :3004 \
  --api :9995 \
  --seeds 192.168.1.88:3000 \
  --genesis ./genesis.json \
  --datadir ./my-chain-data
```
*(如果是 Windows CMD/PowerShell，把 `./duanBlock` 换成 `.\duanBlock-win.exe`。)*

#### 3. 观察自动同步过程
启动后，组员终端会依次打印：
1. `peer connected outgoing=true addr=192.168.1.88:3000`
2. `requesting blocks batch fromHeight=1 toHeight=20 ...`（从 0 块开始每批 20 块把历史全部拉下来并落盘到 `./my-chain-data/alice-node/chain.db`）
3. `block sync caught up` -> 之后每 5 秒同步收到 Mac mini 新出的区块并打印 `new block committed`。

*(提示：如果组员电脑开了系统防火墙，或者 Mac mini 开了 macOS 防火墙，记得放行 Mac mini 的 `3000` 和 `9991` 端口。)*

#### 4. 组员怎么用自己的本地节点连接 MetaMask 与发交易
1. 组员直接在自己电脑浏览器打开 **`http://localhost:9995`**（因为是 `localhost`，MetaMask 100% 原生支持，无需 HTTPS）；
2. 点 **「1. 添加网络到 MetaMask」** -> **「2. 连接 MetaMask」**，此时 MetaMask 连的是他自己本地运行的 `alice-node`；
3. **领水**：水龙头私钥部署在 Mac mini 的 `node0`（`:9991`）上，组员可以在自己电脑命令行执行一次领水请求向 Mac mini 领 20 DUAN：
   ```bash
   curl -X POST http://192.168.1.88:9991/faucet \
     -H "Content-Type: application/json" \
     -d '{"address":"0x组员自己的MetaMask地址"}'
   ```
   大约 5 秒后，这笔领水交易被 Mac mini 出块打包并广播回 `alice-node`，组员在自己 `http://localhost:9995` 页面和 MetaMask 里就会立刻看到 `20 DUAN` 到账！
4. 之后组员在 `localhost:9995` 或 MetaMask 里发的每一笔**发币、转账**，都会先提交给他的 `alice-node`，再自动广播到 Mac mini 验证者打包上链，全网同步一致。

---

## 3. 关于钱包：如何创建？是否任何钱包都能接入？

### Q1：钱包和我们的链是绑定的吗？任何钱包都能接入吗？
**不是绑定的，任何兼容以太坊（EVM）标准的钱包都可以直接接入！**

原因如下：
- 我们的链已经对齐以太坊底层密码学与交易标准：
  - **secp256k1 曲线 + Keccak-256 `0x...` 地址**
  - **EIP-155 / EIP-1559 原始交易签名**
  - **Ethereum JSON-RPC 2.0 协议**
- **这意味着**：
  - 同一个钱包（同一组助记词/私钥）在以太坊主网、Sepolia、BSC 和我们的 `duanBlock Testnet` 上生成的 `0x...` 地址**完全一样**；
  - 唯一需要切换的是**网络配置**（RPC URL + `ChainID: 13370`），各条链上的余额和交易互相独立、互不影响。
- **支持接入的钱包与工具**：
  - 浏览器/手机钱包：**MetaMask（小狐狸）**、OKX Wallet、Rabby、TokenPocket 等任何支持“添加自定义 EVM 网络”的钱包；
  - 开发 SDK：`ethers.js`、`viem`、`web3.js`。

### Q2：我自己怎么创建钱包？
- **普通用户/组员（最简单）**：
  1. 在浏览器安装 **MetaMask（小狐狸）** 扩展；
  2. 新建钱包（保存助记词），或点击 MetaMask 顶部账户下拉 -> **「添加账户或硬件钱包」->「添加新账户」**，几秒钟就能创建任意多个 `0x...` 钱包地址。
- **脚本批量生成测试钱包**（比如做空投测试用 `ethers.js`）：
  ```js
  import { Wallet } from "ethers";
  const w = Wallet.createRandom();
  console.log("地址:", w.address);
  console.log("私钥:", w.privateKey);
  ```

---

## 4. 如何连接测试网并领取主币（DUAN）

### 连接测试网（两种方式任选）
1. **网页一键添加（推荐）**：
   - 组员用浏览器打开你部署的页面（例如 `http://localhost:9991` 或 `https://chain.your-domain.com`）；
   - 点击右上角 **「1. 添加网络到 MetaMask」** -> MetaMask 弹窗点「批准」并「切换网络」；
   - 点击 **「2. 连接 MetaMask」** 授权当前地址。
2. **手动在 MetaMask 添加自定义网络**：
   - 网络名称：`duanBlock Testnet`
   - RPC URL：`http://<节点IP>:9991`（或你的 HTTPS 域名）
   - 链 ID（Chain ID）：`13370`
   - 货币符号：`DUAN`

### 领取主币（DUAN）与防刷规则
新创建的钱包主币余额为 `0`，**需要主币来支付转账 Gas 费和发币费用**：
- 点击页面右上角绿色按钮 **「领水 +20 DUAN」**；
- 或通过命令行请求水龙头接口：
  ```bash
  curl -X POST http://localhost:9991/faucet \
    -H "Content-Type: application/json" \
    -d '{"address":"0x你的钱包地址"}'
  ```
- 等待约 5 秒出一个新块后，MetaMask 里就会直接显示余额 `20 DUAN`。
- **水龙头防刷控制**（防止脚本批量生成地址恶意撸水）：
  - 每次领取 **`20 DUAN`**（如果钱包余额已经 `>= 20 DUAN` 将拒绝再次领取）；
  - 同一地址冷却 **10 分钟**；
  - 同一 IP 冷却 **60 秒**，且每小时最多领取 **5 次**；
  - HTTP `POST` 接口限制同一 IP 每 10 秒最多 **40 次**请求；
  - 链上强制最低 GasPrice **`1 Gwei`**，禁止 `0 Gas` 交易入池，且单账户在交易池最多排队 `20` 笔。

---

## 5. 如何自己发布一个币（ERC-20）

本链在地址 `0x0000000000000000000000000000000000001000` 内置了 `TokenFactory` 发币系统合约。

### 操作步骤（通过 Web 页面 + MetaMask）
1. 确保钱包已连接且持有至少 **`10.1 DUAN`**（每次发币需扣除 **`10 DUAN` 创建费 + Gas**，且代币简称 `Symbol` 全网唯一不可与已发币种或 `DUAN` 重复）；
2. 在页面 **「通过 MetaMask 发币」** 卡片填写参数：
   - **代币名称 (Name)**：例如 `GroupToken`
   - **代币简称 (Symbol)**：例如 `GTK`
   - **精度 (Decimals)**：默认 `18`
   - **总发行量 (Whole Tokens)**：例如 `1000000`（发行 100 万枚）
3. 点击 **「MetaMask 签名发币」**，在 MetaMask 弹窗中确认签名；
4. 等待约 5 秒打包出块后：
   - 下方 **「链上已发行币种列表」** 会出现你刚创建的 `GTK` 及其专属合约地址（`0x...`）；
   - 点击该币种右侧的 **「导入 MetaMask」** 按钮（或复制它的合约地址到 MetaMask 里点「导入代币」），MetaMask 中就会立刻显示你的 `1,000,000 GTK` 余额！

---

## 6. 如何给其他钱包空投（主币 & 自定义币）

### 场景 A：空投主币（DUAN）
1. **自助领水**：让组员各自打开页面点 **「领水 +100 DUAN」** 即可（最省事）。
2. **创世预分配**：部署前在 `genesis.json` 的 `"alloc"` 中直接填入组员的 `0x...` 地址和初始余额。
3. **脚本批量发主币**（使用 `faucet.json` 或任意有钱账户私钥，通过 `ethers.js` 批量空投）：
   ```js
   import { JsonRpcProvider, Wallet, parseEther } from "ethers";

   const provider = new JsonRpcProvider("http://localhost:9991");
   const sender = new Wallet("0x你的有钱账户私钥", provider);

   const targets = [
     "0x组员地址1",
     "0x组员地址2",
     "0x组员地址3"
   ];

   let nonce = await provider.getTransactionCount(sender.address);
   for (const to of targets) {
     const tx = await sender.sendTransaction({
       to,
       value: parseEther("50"), // 每人空投 50 DUAN
       nonce: nonce++,
       gasPrice: 1_000_000_000n,
       gasLimit: 21000n
     });
     console.log(`已空投给 ${to}, txHash: ${tx.hash}`);
   }
   ```

### 场景 B：空投你刚发布的自定义币（例如 GTK）
发币完成后，总发行量都在**发币者自己钱包**里。

1. **少量几个钱包**：直接在网页转账区或 MetaMask 插件里选中 `GTK`，逐个转给组员地址即可。
2. **批量空投多个钱包**（使用 `ethers.js` 调标准 ERC-20 `transfer`）：
   ```js
   import { JsonRpcProvider, Wallet, Contract, parseUnits } from "ethers";

   const provider = new JsonRpcProvider("http://localhost:9991");
   const creator = new Wallet("0x发币者私钥", provider);

   const tokenAddress = "0x你发出来的代币合约地址";
   const erc20Abi = ["function transfer(address to, uint256 amount) returns (bool)"];
   const token = new Contract(tokenAddress, erc20Abi, creator);

   const airdrops = [
     { to: "0x组员地址1", amount: "1000" },
     { to: "0x组员地址2", amount: "2000" },
     { to: "0x组员地址3", amount: "500" }
   ];

   let nonce = await provider.getTransactionCount(creator.address);
   for (const item of airdrops) {
     const tx = await token.transfer(item.to, parseUnits(item.amount, 18), {
       nonce: nonce++,
       gasPrice: 1_000_000_000n,
       gasLimit: 90000n
     });
     console.log(`空投 ${item.amount} 代币 -> ${item.to}, txHash: ${tx.hash}`);
   }
   ```

> **组员提示**：收到空投的自定义币后，组员在 MetaMask 点击「导入代币」填入该代币合约地址就能看到余额；如果组员想把收到的代币**继续转给别人**，他的钱包里还需要有少量 `DUAN` 作为 Gas 费（先点一次页面上的「领水」即可）。

---

## 7. 钱包之间互相转账 & 查看交易明细

### 如何互相转账
- **方法 1：直接在 MetaMask 插件内转账（推荐，体验最原生）**
  1. 打开浏览器右上角 MetaMask 插件；
  2. 选中要转出的资产（主币 `DUAN` 或已导入的 `DMC`/`GTK` 等代币）；
  3. 点击 **「发送」**，粘贴对方的 `0x...` 钱包地址，输入数量，点「确认」。
- **方法 2：在 Web 控制台页面转账**
  - 在页面 **「通过 MetaMask 转账（主币或自定义币）」** 卡片下拉选择币种，填入接收方 `0x...` 地址和数量，点击 **「MetaMask 签名转账」** 并在 MetaMask 弹窗确认。

### 如何查看区块持续出块与具体交易明细
1. **在 Web 区块浏览器查看**：
   - 页面底部 **「最新区块实时列表」** 每 2 秒自动刷新一次（链上每 5 秒出一个新块），能直观看到区块高度不断递增、出块验证者轮替以及每块的交易摘要；
   - 点击任意 **区块高度（如 `#12`）** 可展开该区块内的所有交易列表；
   - 点击任意 **交易哈希** 可查看完整明细（交易类型 `native_transfer` / `create_token` / `token_transfer`、发送方、接收方、可读摘要、金额、Gas 消耗、所在区块高度、成功/失败状态、以及 ERC-20 `Transfer` / `TokenCreated` 事件日志）；
   - 在页面上方 **搜索框** 输入 `区块高度`、`0x交易哈希` 或 `0x钱包地址`，可随时检索任意历史记录或某个地址名下的所有币种与历史交易。
2. **用命令行快速测试与查询**：
   ```bash
   # 查看节点与链状态
   curl -s http://localhost:9991/status | python3 -m json.tool

   # 查看链上所有已发行代币
   curl -s http://localhost:9991/tokens | python3 -m json.tool

   # 查看指定区块
   curl -s http://localhost:9991/block/2 | python3 -m json.tool

   # 查看具体交易明细
   curl -s http://localhost:9991/tx/0x你的交易哈希 | python3 -m json.tool

   # 查看某个钱包的 DUAN 余额、Nonce 与所有代币余额
   curl -s http://localhost:9991/account/0x钱包地址 | python3 -m json.tool
   ```

---

## 8. 常用接口速查与常见问题

### 接口速查
- `GET /`：Web 钱包控制台与区块浏览器页面
- `POST /`（或 `POST /rpc`）：Ethereum JSON-RPC 2.0（供 MetaMask / ethers.js 调用）
- `GET /status`：链 ID、当前高度、验证者列表、TokenFactory 地址
- `GET /blocks?limit=20&offset=0`：最新区块列表
- `GET /block/:hashorid`：按高度或哈希查区块
- `GET /tx/:hash`：按哈希查交易明细与回执日志
- `GET /account/:address`：查账户主币、Nonce 与名下所有代币余额
- `GET /address/:address/txs`：查指定地址的历史交易列表
- `GET /tokens`：查链上已发行全部代币
- `POST /faucet`：水龙头领取测试主币（Body: `{"address":"0x..."}`）

### 常见问题
1. **重启节点后之前发的币和转账还在吗？**
   - 在的。所有区块、账户余额、Nonce、发行的代币与交易记录都原子写入各节点目录的 `chain.db`（`bbolt` 数据库），只要不删除 `--datadir` 数据目录，重启会自动恢复并接着原高度继续出块。
2. **MetaMask 提示 `nonce too low` 或交易卡住怎么处理？**
   - 通常是因为重开了全新链（清理了 `./data`）而 MetaMask 还缓存着旧链的 Nonce；在 MetaMask 进入 **「设置 -> 高级 -> 清除活动选项卡数据（Clear activity tab data）」** 即可重置本地 Nonce 缓存。
3. **其中一台验证节点关机了，链会停吗？**
   - 不会。PoA 验证者支持掉线超时补位跳过：当某位验证者离线超过其出块时间窗口后，下一顺位验证者会自动接管并继续出块。
