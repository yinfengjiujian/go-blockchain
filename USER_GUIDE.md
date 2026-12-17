# duanBlock 测试网用户使用指南（MetaMask 版）

欢迎体验 **duanBlock Testnet**！这是一条兼容以太坊钱包（MetaMask 等）的测试链，每 **5 秒**出一个块，支持领测试币、自由发币（ERC-20）、互相转账以及实时查看区块和交易明细。

- **网页控制台与浏览器地址**：`https://chain.costcalculat.download`
- **网络名称**：`duanBlock Testnet`
- **RPC URL**：`https://chain.costcalculat.download`
- **链 ID（ChainID）**：`13370`
- **主币符号**：`DUAN`

---

## 第 1 步：准备钱包（MetaMask）

1. 在 Chrome / Edge 浏览器安装 **MetaMask（小狐狸钱包）** 扩展；
2. 新建一个钱包账号（或使用已有测试钱包）；
3. **小技巧**：如果你想自己一个人测试互相转账，可以点 MetaMask 顶部账户名 -> **「添加账户或硬件钱包」->「添加新账户」**，快速多建几个测试号。

> 注：本链与任意标准 EVM 钱包（MetaMask、OKX Wallet、Rabby、TokenPocket 等）兼容，钱包与链不绑定，只需切换网络即可使用。

---

## 第 2 步：连接测试网

1. 用浏览器打开 **`https://chain.costcalculat.download`**；
2. 点击页面右上角 **「1. 添加网络到 MetaMask」**，在弹出的小狐狸窗口点击 **「批准」** 并 **「切换网络」**；
3. 点击 **「2. 连接 MetaMask」** 授权当前钱包地址（连接成功后右上角会显示你的 `0x...` 地址）。

*(如果遇到浏览器没自动弹出，也可以在 MetaMask 内手动选择「添加自定义网络」，填入本文开头的 RPC URL、`ChainID: 13370` 和符号 `DUAN`。)*

---

## 第 3 步：领取测试主币（DUAN）

所有转账和发币都需要消耗主币 `DUAN` 作为手续费（Gas）。

1. 连接钱包后，点击右上角绿色按钮 **「领水 +20 DUAN」**；
2. 等待约 **5 秒**出一个新块，页面顶部的「当前钱包主币余额」和 MetaMask 就会显示 **`20 DUAN`**。

> **水龙头规则（防脚本刷水）**：
> - 每次领取 **`20 DUAN`**（如果当前余额已 `>= 20 DUAN` 将提示无需再领）；
> - 同一钱包地址冷却 **10 分钟**；同一网络出口 IP 冷却 **60 秒**，每小时最多领 **5 次**。

---

## 第 4 步：发布一个自己的币（ERC-20）

1. 确保当前钱包至少有 `10.1 DUAN`（每次发币消耗 **`10 DUAN` 创建费 + 少量 Gas**）；
2. 在页面右侧 **「通过 MetaMask 发币」** 卡片填写参数：
   - **代币名称 (Name)**：例如 `MyCoin`
   - **代币简称 (Symbol)**：例如 `MYC`（全网唯一，不能与已发币种或 `DUAN` 重复）
   - **精度 (Decimals)**：默认 `18`
   - **总发行量 (Whole Tokens)**：例如 `1000000`（发行 100 万枚）
3. 点击 **「MetaMask 签名发币」** -> 在弹出的 MetaMask 窗口点 **「确认」**；
4. **重要：把新币导入 MetaMask 才能看到余额**：
   - 等待约 **5 秒**出块后，下方 **「链上已发行币种列表」** 会出现你的代币；
   - 点击该行右侧的 **「导入 MetaMask」** 按钮 -> 弹窗点 **「添加代币」**；
   - 之后打开 MetaMask 插件就能看到你发行的全部代币余额了。

---

## 第 5 步：互相转账与批量空投

### 方式 A：在网页上转账
1. 看页面左下方 **「通过 MetaMask 转账（主币或自定义币）」** 卡片；
2. 在 **「选择币种」** 下拉框选 `DUAN (主币)` 或你发行的任意代币；
3. 填入接收方的 `0x...` 地址和转账数量，点击 **「MetaMask 签名转账」** -> 在小狐狸点 **「确认」**；
4. 等约 **5 秒**出块后即可到账。

### 方式 B：直接在 MetaMask 插件里转账
1. 打开浏览器右上角 MetaMask 插件，点击 `DUAN` 或你导入的代币；
2. 点击 **「发送」** -> 填入对方 `0x...` 地址和数量 -> 点「确认」。

> **给收款方的提醒**：别人收到你发的自定义代币后，同样需要在网页币种列表点一下 **「导入 MetaMask」**（或手动导入该代币合约地址）才能在插件里看到；如果他要把收到的自定义币再转给其他人，账户里也需要有一点点 `DUAN` 当 Gas 费（去点一次领水即可）。

### 进阶：用 `ethers.js` 脚本批量空投代币
```js
import { JsonRpcProvider, Wallet, Contract, parseUnits } from "ethers";

const provider = new JsonRpcProvider("https://chain.costcalculat.download");
const sender = new Wallet("0x你的私钥", provider);

const tokenAddress = "0x你发行的代币合约地址";
const token = new Contract(tokenAddress, ["function transfer(address to, uint256 amount) returns (bool)"], sender);

const list = [
  { to: "0x接收地址1", amount: "1000" },
  { to: "0x接收地址2", amount: "2000" }
];

let nonce = await provider.getTransactionCount(sender.address);
for (const item of list) {
  const tx = await token.transfer(item.to, parseUnits(item.amount, 18), {
    nonce: nonce++,
    gasPrice: 1_000_000_000n,
    gasLimit: 90000n
  });
  console.log("已发送:", tx.hash);
}
```

---

## 第 6 步：查看实时区块与交易明细

- **实时出块**：页面底部的 **「最新区块实时列表」** 每 2 秒刷新一次，可看到链上每 5 秒稳定产出的最新区块和交易摘要；
- **查看明细**：
  - 点击任意 **区块高度（如 `#468`）**、**交易哈希**，或在顶部搜索框输入 `高度` / `0x交易哈希` / `0x钱包地址` 回车，即可查看完整交易明细（成功状态、转账摘要、Gas 消耗、区块高度及事件日志）；
  - 查看完后可点击右上角 **「收起详情 ✕」**（或按 **`Esc`** 键）收起，也可以点 **「折叠原始 JSON」** 只看上方摘要。

---

## 常见问题

1. **发币成功了，为什么 MetaMask 插件里没显示？**
   - MetaMask 不会自动扫描自定义链上的新代币，请到网页下方「链上已发行币种列表」点击该币右侧的 **「导入 MetaMask」**；并检查 MetaMask 顶部是否切在发币的那个账号上。
2. **提示 `nonce too low` 或交易一直卡住怎么办？**
   - 在 MetaMask 里点击右上角菜单 -> **「设置」->「高级」->「清除活动选项卡数据（Clear activity tab data）」** 重置本地 Nonce 缓存后重试即可。
3. **没有领水按钮或提示余额不足？**
   - 确认页面右上角已连接钱包；若当前余额已有 `>= 20 DUAN`，水龙头会提示无需重复领取。
