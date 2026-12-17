# duanBlock 测试网正式运行与团队使用手册

> **公网访问地址（网页钱包 + 区块浏览器 + MetaMask RPC）**：`https://chain.costcalculat.download`  
> **链参数**：`ChainID = 13370` (`0x343a`) ｜ 主币符号：`DUAN` ｜ 出块间隔：`5 秒`

---

## 1. 当前部署架构与各部分作用

所有服务均已按照 macOS `launchd` 生产级守护进程方式部署在这台 Mac mini 上（后台 24 小时常驻，终端关闭不掉线、崩溃自动拉起），并且与生产环境 **`costcalculat-prod` 完全物理/配置隔离**。

### 运行中的 4 个独立服务（`~/Library/LaunchAgents/`）

| 服务名 (`LaunchAgent`) | 作用说明 | 监听端口 / 出口 | 日志路径 |
| :--- | :--- | :--- | :--- |
| `com.duanblock.node0` | PoA 验证者 0、**全网水龙头**、Web 控制台与 JSON-RPC 主入口 | P2P `:3000` · HTTP `:9991` | `testnet/logs/node0.log` |
| `com.duanblock.node1` | PoA 验证者 1（参与轮替出块与多节点共识） | P2P `127.0.0.1:3001` · HTTP `127.0.0.1:9992` | `testnet/logs/node1.log` |
| `com.duanblock.node2` | PoA 验证者 2（任意 1 台验证者离线会自动超时跳过） | P2P `127.0.0.1:3002` · HTTP `127.0.0.1:9993` | `testnet/logs/node2.log` |
| `com.duanblock.cloudflared` | 独立隧道 `duanblock-testnet`，提供公网 HTTPS 访问 | `https://chain.costcalculat.download` -> `127.0.0.1:9991` | `testnet/logs/cloudflared.log` |

### 目录文件用途说明

| 文件 / 目录 | 作用 | 是否可发给组员 |
| :--- | :--- | :--- |
| `bin/duanBlock` | 区块链节点主程序二进制 | 可发（跨平台需交叉编译） |
| `testnet/genesis.json` | 创世配置（ChainID、验证者公钥、5s 出块、最低 Gas、水龙头初始 100 万 DUAN） | **可发**（自建节点同步必用） |
| `testnet/keys/validator-0~2.json` | 3 个出块节点的 secp256k1 私钥 | **绝密，仅留 Mac mini** |
| `testnet/keys/faucet.json` | 水龙头账户私钥（`0x71600ae2d5c359d81caf410687ebe10f59366ab1`） | **绝密，仅留 Mac mini** |
| `testnet/data/node0~2/chain.db` | `bbolt` 落盘数据库（全部区块、账户、代币、交易明细和日志） | 本地持久数据 |
| `testnet/cloudflared/config.yml` | 独立隧道配置（不触碰 `~/.cloudflared/config.yml`） | 仅留 Mac mini |
| `testnet/cloudflared/credentials.json` | `duanblock-testnet` 隧道凭证 | **绝密，仅留 Mac mini** |
| `testnet/start.sh` / `testnet/stop.sh` | 一键启动 / 安全停止测试网全部 4 个服务（**不碰生产隧道**） | 本地运维脚本 |

---

## 2. 你今晚的 1 分钟验收步骤

1. **检查服务进程与隧道状态**：
   ```bash
   launchctl list | grep duanblock
   cloudflared tunnel list
   ```
   确认 `com.duanblock.node0/1/2`、`com.duanblock.cloudflared` 都在运行，且 `costcalculat-prod` 和 `duanblock-testnet` 都有正常连接。
2. **验证外网 HTTPS 与持续出块**（间隔 6 秒执行两次，观察 `height` 自动增长）：
   ```bash
   curl -s https://chain.costcalculat.download/status && echo
   sleep 6
   curl -s https://chain.costcalculat.download/status && echo
   ```
3. **用浏览器自己走一遍体验**：
   - 打开 **`https://chain.costcalculat.download`**；
   - 点右上角 **「1. 添加网络到 MetaMask」** -> **「2. 连接 MetaMask」**；
   - 点 **「领水 +20 DUAN」**，等约 5 秒确认到账；
   - 发一个测试币、转一笔账，点进实时区块列表里的交易哈希，确认交易明细显示正常。

> **小技巧**：如果你今晚自己测试发了很多垃圾测试数据，明天早上给组员正式玩之前想“一键清零重来”，只需执行：
> ```bash
> ./testnet/stop.sh && rm -rf ./testnet/data && ./testnet/start.sh
> ```
> 就会瞬间回到干净的第 `0` 块创世状态（记得自己在 MetaMask 里点「设置 -> 高级 -> 清除活动选项卡数据」刷新 Nonce）。

---

## 3. 明天发给组员的“5 分钟上手说明”

你可以直接把下面这段操作发给组里同学：

1. **准备工作**：浏览器安装 **MetaMask（小狐狸）** 插件，创建好自己的钱包账号。
2. **一键接入网络**：
   - 用浏览器打开：**`https://chain.costcalculat.download`**
   - 点击右上角 **「1. 添加网络到 MetaMask」**（弹窗点批准并切换网络）；
   - 点击 **「2. 连接 MetaMask」** 授权当前钱包地址。
3. **领取测试主币（DUAN，用来付 Gas 费和发币费）**：
   - 点击右上角 **「领水 +20 DUAN」**，等待约 **5 秒**出块后即可到账。
   - *防刷限制：每次固定领 `20 DUAN`，余额已 `>= 20 DUAN` 时不可重复领；同地址冷却 10 分钟；同出口 IP 冷却 60 秒且每小时最多 5 次。*
4. **自己发一个币（ERC-20）**：
   - 在页面 **「通过 MetaMask 发币」** 填写代币名称（如 `AliceCoin`）、简称（如 `ALC`，全网唯一且不可叫 `DUAN`）、精度 `18`、总发行量（如 `1000000`）；
   - 点击 **「MetaMask 签名发币」** 确认（消耗 **`10 DUAN` 创建费 + Gas**）；
   - 约 5 秒出块后，在下方 **「链上已发行币种列表」** 找到你的币，点右侧 **「导入 MetaMask」** 即可在插件里看到资产。
5. **互相转账 & 空投**：
   - **方法 A**：直接在 **MetaMask 插件**里选中 `DUAN` 或导入的代币，点 **「发送」** 填入同事的 `0x...` 地址转出；
   - **方法 B**：在网页左下方转账卡片选择币种、填入对方 `0x...` 地址和金额，点 **「MetaMask 签名转账」**。
   - *(如果要批量给全组空投代币，也可以直接用 `ethers.js` 连接 RPC `https://chain.costcalculat.download` 批量调用 ERC-20 `transfer`。)*
6. **查看区块与交易明细**：
   - 页面底部 **「最新区块实时列表」** 每 2 秒刷新一次（链上每 5 秒出一个块）；
   - 点击任意区块号 `#高度` 或交易哈希，或者在顶部搜索框输入 `区块高度` / `0x交易哈希` / `0x钱包地址`，都能看到完整的交易类型、摘要、发起/接收方、Gas 消耗、成功状态与事件日志。

---

## 4. 进阶：如果有组员想在自己电脑起个节点加入（同局域网）

仅局域网同事（Mac mini 同内网 IP `192.168.2.127`）可按以下方式加入一个同步全节点：

1. **你发给他两个文件**：
   - `./testnet/genesis.json`（**不要发 `testnet/keys/`**）
   - 对应他电脑系统的二进制文件（可在 Mac mini 交叉编译到 `./dist/`）：
     ```bash
     mkdir -p ./dist
     GOOS=darwin GOARCH=arm64 go build -o ./dist/duanBlock-mac-arm64 .
     GOOS=darwin GOARCH=amd64 go build -o ./dist/duanBlock-mac-intel .
     GOOS=linux GOARCH=amd64 go build -o ./dist/duanBlock-linux-amd64 .
     GOOS=windows GOARCH=amd64 go build -o ./dist/duanBlock-win.exe .
     ```
2. **组员在他电脑运行**（以同步节点加入，不传 `--keyfile`）：
   ```bash
   ./duanBlock \
     --mode node \
     --id alice-node \
     --listen :3004 \
     --api :9995 \
     --seeds 192.168.2.127:3000 \
     --genesis ./genesis.json \
     --datadir ./my-chain-data
   ```
3. 追平后，组员也可打开他自己本机的 `http://localhost:9995` 连接 MetaMask，交易会通过 P2P 自动广播回 Mac mini 出块。

---

## 5. 日常运维命令速查

```bash
# 启动测试网（3 个验证节点 + 独立 Cloudflare 隧道）
./testnet/start.sh

# 安全停止测试网（安全刷盘并退出，绝对不影响生产 costcalculat-prod）
./testnet/stop.sh

# 实时查看日志
tail -f ./testnet/logs/node0.log
tail -f ./testnet/logs/cloudflared.log

# 彻底卸载这 4 个开机自启项（如果以后完全不玩了）
./testnet/stop.sh
rm -f ~/Library/LaunchAgents/com.duanblock.*.plist
```
