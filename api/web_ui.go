package api

import (
	"encoding/hex"
	"strings"

	"github.com/yinfengjiujian/blockChain/core"
)

// explorerWebHTML 缓存初始化完成的区块浏览器与 MetaMask 钱包前端页面 HTML 字符串。
var explorerWebHTML = buildExplorerWebHTML()

// buildExplorerWebHTML 动态生成并注入 TokenFactory 与 ERC-20 transfer 4 字节函数选择器的单页应用 HTML 模板。
func buildExplorerWebHTML() string {
	selCreateToken := "0x" + hex.EncodeToString(core.SelCreateToken[:])
	selTransfer := "0x" + hex.EncodeToString(core.SelTransfer[:])

	tpl := `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>duanBlock Testnet — MetaMask 钱包与区块浏览器</title>
  <style>
    :root {
      --bg: #0b1020;
      --panel: #131a2e;
      --panel-2: #1a2340;
      --border: #263257;
      --text: #e6ecff;
      --muted: #93a3c8;
      --accent: #4f8cff;
      --green: #2dd4bf;
      --red: #fb7185;
      --amber: #fbbf24;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: var(--bg);
      color: var(--text);
      line-height: 1.5;
    }
    header {
      background: var(--panel);
      border-bottom: 1px solid var(--border);
      padding: 14px 24px;
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
    }
    .brand { font-size: 18px; font-weight: 700; display: flex; align-items: center; gap: 10px; }
    .badge {
      font-size: 12px;
      padding: 2px 8px;
      border-radius: 999px;
      background: rgba(79,140,255,0.18);
      color: #8bb4ff;
      border: 1px solid rgba(79,140,255,0.35);
    }
    .nav-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
    button {
      cursor: pointer;
      border: 1px solid var(--border);
      background: var(--panel-2);
      color: var(--text);
      padding: 8px 14px;
      border-radius: 8px;
      font-size: 13px;
      font-weight: 600;
      transition: all 0.15s;
    }
    button:hover { border-color: var(--accent); }
    button.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
    button.primary:hover { opacity: 0.9; }
    button.success { background: rgba(45,212,191,0.15); border-color: var(--green); color: var(--green); }
    .container { max-width: 1240px; margin: 20px auto; padding: 0 20px 40px; }
    .stats {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
      gap: 12px;
      margin-bottom: 18px;
    }
    .stat-card {
      background: var(--panel);
      border: 1px solid var(--border);
      border-radius: 10px;
      padding: 14px 16px;
    }
    .stat-label { font-size: 12px; color: var(--muted); }
    .stat-value { font-size: 20px; font-weight: 700; margin-top: 4px; word-break: break-all; }
    .mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
    .grid-2 {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 16px;
      margin-bottom: 16px;
    }
    @media (max-width: 900px) { .grid-2 { grid-template-columns: 1fr; } }
    .card {
      background: var(--panel);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 18px;
      margin-bottom: 16px;
    }
    .card h2 { margin: 0 0 12px; font-size: 16px; display: flex; align-items: center; justify-content: space-between; }
    label { display: block; font-size: 12px; color: var(--muted); margin: 10px 0 4px; }
    input, select {
      width: 100%;
      padding: 9px 11px;
      border-radius: 8px;
      border: 1px solid var(--border);
      background: var(--bg);
      color: var(--text);
      font-size: 13px;
    }
    .row { display: flex; gap: 10px; }
    .row > * { flex: 1; }
    .msg {
      margin-top: 10px;
      padding: 10px 12px;
      border-radius: 8px;
      font-size: 12px;
      background: var(--panel-2);
      border: 1px solid var(--border);
      word-break: break-all;
      display: none;
    }
    .msg.show { display: block; }
    .msg.ok { border-color: var(--green); color: var(--green); }
    .msg.err { border-color: var(--red); color: var(--red); }
    table { width: 100%; border-collapse: collapse; font-size: 13px; }
    th, td { text-align: left; padding: 9px 8px; border-bottom: 1px solid var(--border); vertical-align: top; }
    th { color: var(--muted); font-weight: 600; font-size: 12px; }
    a.link { color: #7db0ff; cursor: pointer; text-decoration: none; }
    a.link:hover { text-decoration: underline; }
    .pill {
      display: inline-block;
      padding: 2px 7px;
      border-radius: 6px;
      font-size: 11px;
      font-weight: 600;
      background: var(--panel-2);
      border: 1px solid var(--border);
    }
    .pill.ok { color: var(--green); border-color: rgba(45,212,191,0.4); }
    .pill.fail { color: var(--red); border-color: rgba(251,113,133,0.4); }
    pre {
      background: var(--bg);
      border: 1px solid var(--border);
      border-radius: 8px;
      padding: 12px;
      overflow-x: auto;
      font-size: 12px;
      margin: 8px 0 0;
    }
  </style>
</head>
<body>
  <header>
    <div class="brand">
      <span>duanBlock Testnet</span>
      <span class="badge" id="chainBadge">ChainID: ...</span>
      <span class="badge" id="rpcBadge">RPC: ...</span>
    </div>
    <div class="nav-actions">
      <button id="btnAddChain">1. 添加网络到 MetaMask</button>
      <button class="primary" id="btnConnect">2. 连接 MetaMask</button>
      <button class="success" id="btnFaucet" style="display:none;">领水 +20 DUAN</button>
      <span id="walletStatus" class="mono" style="color:var(--muted);">未连接钱包</span>
    </div>
  </header>

  <div class="container">
    <div id="walletBanner" class="msg" style="margin-bottom:14px;display:none;line-height:1.6;"></div>
    <div class="stats">
      <div class="stat-card">
        <div class="stat-label">最新区块高度 (持续出块)</div>
        <div class="stat-value" id="statHeight">-</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">当前钱包主币余额</div>
        <div class="stat-value" id="statBalance">-</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">链上已发行币种数量</div>
        <div class="stat-value" id="statTokens">0</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">朋友钱包 / 领水次数</div>
        <div class="stat-value" id="statUsers">-</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">当前连接节点</div>
        <div class="stat-value mono" id="statNode" style="font-size:13px;">-</div>
      </div>
    </div>

    <div class="card">
      <h2>搜索区块 / 交易 / 钱包地址</h2>
      <div class="row">
        <input id="searchInput" placeholder="输入区块高度 (如 5)、0x 交易哈希、或 0x 钱包地址..." />
        <button class="primary" style="flex:0 0 120px;" onclick="runSearch()">查询明细</button>
      </div>
      <div id="detailBox" style="margin-top:12px;"></div>
    </div>

    <div class="grid-2">
      <div class="card">
        <h2>通过 MetaMask 转账（主币或自定义币）</h2>
        <label>选择币种</label>
        <select id="txAsset">
          <option value="NATIVE">DUAN (主币)</option>
        </select>
        <label>接收方地址 (0x...)</label>
        <input id="txTo" placeholder="0x..." />
        <label>转账数量</label>
        <input id="txAmount" placeholder="例如 10" value="10" />
        <div style="margin-top:12px;">
          <button class="primary" onclick="sendTransfer()">MetaMask 签名转账</button>
        </div>
        <div id="txMsg" class="msg"></div>
      </div>

      <div class="card">
        <h2>通过 MetaMask 发币 <span class="badge">费用: 10 DUAN + Gas · Symbol 唯一</span></h2>
        <div class="row">
          <div>
            <label>代币名称 (Name)</label>
            <input id="tokName" placeholder="例如 TeamCoin" value="TeamCoin" />
          </div>
          <div>
            <label>代币简称 (Symbol)</label>
            <input id="tokSymbol" placeholder="例如 TMC" value="TMC" />
          </div>
        </div>
        <div class="row">
          <div>
            <label>精度 (Decimals)</label>
            <input id="tokDecimals" type="number" value="18" min="0" max="18" />
          </div>
          <div>
            <label>总发行量 (Whole Tokens)</label>
            <input id="tokSupply" value="1000000" />
          </div>
        </div>
        <div style="margin-top:12px;">
          <button class="primary" onclick="createToken()">MetaMask 签名发币</button>
        </div>
        <div id="tokMsg" class="msg"></div>
      </div>
    </div>

    <div class="grid-2">
      <div class="card">
        <h2>我的资产与交易记录</h2>
        <div id="myAssets" class="mono" style="color:var(--muted);">连接 MetaMask 后显示当前地址持有币种与最近交易</div>
      </div>

      <div class="card">
        <h2>链上已发行币种列表</h2>
        <table>
          <thead><tr><th>币种</th><th>合约地址</th><th>总量</th><th>操作</th></tr></thead>
          <tbody id="tokenTable"></tbody>
        </table>
      </div>
    </div>

    <div class="card">
      <h2>最新链上交易 <span class="mono" style="color:var(--muted);font-weight:400;">最多显示 3 笔最新 DEMO，其余优先保留真实交易</span></h2>
      <table>
        <thead><tr><th>区块</th><th>时间</th><th>发送方 → 接收方</th><th>摘要</th><th>状态</th></tr></thead>
        <tbody id="recentTxTable"><tr><td colspan="5" style="color:var(--muted);">加载中...</td></tr></tbody>
      </table>
    </div>

    <div class="card">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap;">
        <h2 style="margin:0;">最新区块实时列表 <span class="mono" style="color:var(--muted);font-weight:400;">每 2 秒自动刷新</span></h2>
        <label style="display:flex;align-items:center;gap:6px;margin:0;cursor:pointer;font-size:13px;color:var(--muted);">
          <input type="checkbox" id="chkNonEmpty" style="width:auto;margin:0;" /> 仅看有交易区块
        </label>
      </div>
      <table style="margin-top:10px;">
        <thead><tr><th>高度</th><th>区块哈希</th><th>验证者</th><th>交易数</th><th>摘要</th></tr></thead>
        <tbody id="blockTable"></tbody>
      </table>
    </div>
  </div>

  <script>
    const SEL_CREATE_TOKEN = "__SEL_CREATE_TOKEN__";
    const SEL_TRANSFER = "__SEL_TRANSFER__";
    let statusCache = null;
    let currentAccount = null;
    let lastUsersFetch = 0;
    let lastRecentTxs = [];

    document.getElementById('rpcBadge').textContent = 'RPC: ' + window.location.origin;

    function pad32Hex(hexNoPrefix) {
      return hexNoPrefix.padStart(64, '0');
    }

    function encodeUint256Hex(bigIntVal) {
      return pad32Hex(bigIntVal.toString(16));
    }

    function encodeAddressHex(addr) {
      const clean = addr.toLowerCase().replace(/^0x/, '');
      if (clean.length !== 40) throw new Error('地址格式错误，需要 40 位 hex');
      return pad32Hex(clean);
    }

    function encodeUtf8Words(str) {
      const bytes = new TextEncoder().encode(str);
      let hex = '';
      for (const b of bytes) hex += b.toString(16).padStart(2, '0');
      const paddedLen = Math.max(64, Math.ceil(hex.length / 64) * 64);
      return {
        lenWord: encodeUint256Hex(BigInt(bytes.length)),
        dataWords: hex.padEnd(paddedLen, '0')
      };
    }

    function encodeCreateTokenData(name, symbol, decimals, totalSupplyWei) {
      const n = encodeUtf8Words(name);
      const s = encodeUtf8Words(symbol);
      const nameOffset = 128n;
      const symOffset = 128n + 32n + BigInt(n.dataWords.length / 2);
      return SEL_CREATE_TOKEN +
        encodeUint256Hex(nameOffset) +
        encodeUint256Hex(symOffset) +
        encodeUint256Hex(BigInt(decimals)) +
        encodeUint256Hex(totalSupplyWei) +
        n.lenWord + n.dataWords +
        s.lenWord + s.dataWords;
    }

    function encodeERC20TransferData(to, amountWei) {
      return SEL_TRANSFER + encodeAddressHex(to) + encodeUint256Hex(amountWei);
    }

    function parseUnits(amountStr, decimals) {
      const s = String(amountStr).trim();
      if (!/^\d+(\.\d+)?$/.test(s)) throw new Error('数量格式不正确');
      const [whole, frac = ''] = s.split('.');
      if (frac.length > decimals) throw new Error('小数位超过精度 ' + decimals);
      const paddedFrac = frac.padEnd(decimals, '0');
      return BigInt(whole + paddedFrac);
    }

    function showMsg(elId, text, isErr) {
      const el = document.getElementById(elId);
      el.className = 'msg show ' + (isErr ? 'err' : 'ok');
      el.textContent = text;
    }

    const eip6963Providers = [];
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('eip6963:announceProvider', (event) => {
        if (event && event.detail && event.detail.provider) {
          const exists = eip6963Providers.some(p => p.info && event.detail.info && p.info.uuid === event.detail.info.uuid);
          if (!exists) eip6963Providers.push(event.detail);
        }
      });
      try { window.dispatchEvent(new Event('eip6963:requestProvider')); } catch (_) {}
    }

    function getMetaMaskProvider() {
      // 优先通过 EIP-6963 精确匹配真正的 MetaMask（rdns: io.metamask），避免多钱包扩展抢占 window.ethereum
      const exact = eip6963Providers.find(p => p.info && p.info.rdns && p.info.rdns.toLowerCase().includes('metamask'));
      if (exact && exact.provider) return exact.provider;
      if (!window.ethereum) return null;
      if (Array.isArray(window.ethereum.providers) && window.ethereum.providers.length > 0) {
        return window.ethereum.providers.find(p => p.isMetaMask) || window.ethereum.providers[0];
      }
      return window.ethereum;
    }

    function showWalletBanner(html, isErr) {
      const el = document.getElementById('walletBanner');
      if (!el) return;
      el.style.display = 'block';
      el.className = 'msg show ' + (isErr ? 'err' : 'ok');
      el.innerHTML = html + ' <a class="link" style="margin-left:10px;font-size:12px;" onclick="document.getElementById(\'walletBanner\').style.display=\'none\'">关闭</a>';
    }

    function hideWalletBanner() {
      const el = document.getElementById('walletBanner');
      if (el) el.style.display = 'none';
    }

    function withTimeout(promise, ms, errCode) {
      return Promise.race([
        promise,
        new Promise((_, reject) => setTimeout(() => {
          const err = new Error('WALLET_TIMEOUT');
          err.code = errCode || 'WALLET_TIMEOUT';
          reject(err);
        }, ms))
      ]);
    }

    function manualNetworkHint() {
      const cid = statusCache ? statusCache.chainId : 13370;
      const sym = statusCache ? statusCache.nativeSymbol : 'DUAN';
      const cname = statusCache ? statusCache.chainName : 'duanBlock Testnet';
      return '<br/><span class="mono" style="font-size:12px;">手动添加参数：名称 ' + cname + ' · RPC ' + window.location.origin + ' · ChainID ' + cid + ' · 符号 ' + sym + '</span>';
    }

    async function ensureChainOnMetaMask(eth) {
      if (!statusCache) {
        const stRes = await fetch('/status');
        statusCache = await stRes.json();
      }
      const chainHex = '0x' + statusCache.chainId.toString(16);
      try {
        const curChain = await withTimeout(eth.request({ method: 'eth_chainId' }), 4000);
        if (curChain && curChain.toLowerCase() === chainHex.toLowerCase()) return;
      } catch (_) {}
      try {
        await withTimeout(eth.request({
          method: 'wallet_switchEthereumChain',
          params: [{ chainId: chainHex }]
        }), 10000);
      } catch (swErr) {
        if (swErr && (swErr.code === 4902 || swErr.code === -32603 || /unrecognized chain/i.test(swErr.message || ''))) {
          await withTimeout(eth.request({
            method: 'wallet_addEthereumChain',
            params: [{
              chainId: chainHex,
              chainName: statusCache.chainName,
              rpcUrls: [window.location.origin],
              nativeCurrency: { name: statusCache.nativeSymbol, symbol: statusCache.nativeSymbol, decimals: 18 }
            }]
          }), 10000);
        } else {
          throw swErr;
        }
      }
    }

    async function addNetworkToMetaMask() {
      const eth = getMetaMaskProvider();
      if (!eth) {
        showWalletBanner('未检测到 MetaMask 扩展。请先安装 MetaMask（<a class="link" href="https://metamask.io/download/" target="_blank">metamask.io/download</a>）后再刷新页面。', true);
        return;
      }
      showWalletBanner('正在唤醒 MetaMask 添加/切换测试网… 若 3 秒内未弹出，请点击浏览器右上角狐狸图标（或拼图图标 → MetaMask）确认。' + manualNetworkHint(), false);
      try {
        await ensureChainOnMetaMask(eth);
        showWalletBanner('网络已就绪（ChainID 13370）。', false);
      } catch (e) {
        if (e && e.code === 'WALLET_TIMEOUT') {
          showWalletBanner('MetaMask 超过 10 秒没有响应，请手动打开右上角狐狸图标查看是否锁着或有旧弹窗；若无弹窗，请在 chrome://extensions 中关闭再开启一次 MetaMask 后刷新页面。' + manualNetworkHint(), true);
        } else {
          showWalletBanner('添加/切换网络失败：' + ((e && e.message) || e) + manualNetworkHint(), true);
        }
      }
    }

    async function connectMetaMask() {
      const eth = getMetaMaskProvider();
      if (!eth) {
        showWalletBanner('未检测到 MetaMask 扩展。桌面端请先安装 Chrome/Edge 版 MetaMask（<a class="link" href="https://metamask.io/download/" target="_blank">metamask.io/download</a>）；手机端请在 MetaMask App 内置浏览器中打开本页。', true);
        return;
      }
      const statusEl = document.getElementById('walletStatus');
      const btn = document.getElementById('btnConnect');

      // 若钱包已授权连接，不重复阻塞弹窗，直接检查网络并给出清晰提示
      if (currentAccount) {
        const short = currentAccount.slice(0, 6) + '...' + currentAccount.slice(-4);
        btn.disabled = true;
        btn.textContent = '检查网络中...';
        showWalletBanner('已连接钱包 <b>' + short + '</b>，正在检查当前网络是否为 ChainID 13370… 如需切换账户，请点右上角 MetaMask 狐狸图标操作。', false);
        try {
          await ensureChainOnMetaMask(eth);
          showWalletBanner('钱包 <b>' + short + '</b> 已连接且网络已就绪（ChainID 13370），可以直接领水、转账或发币！如需换号请在右上角 MetaMask 中切换。', false);
        } catch (netErr) {
          showWalletBanner('钱包 <b>' + short + '</b> 已连接，但自动切换网络未完成（' + ((netErr && netErr.message) || netErr) + '）。' + manualNetworkHint(), true);
        } finally {
          btn.disabled = false;
          setConnectedAccount(currentAccount);
        }
        return;
      }

      btn.disabled = true;
      btn.textContent = '等待钱包授权...';
      statusEl.textContent = '请在右上角 MetaMask 弹窗中确认';
      showWalletBanner('已向钱包发送连接请求，请在弹出的 MetaMask 窗口中输密码或点击连接。<b>如果没有自动弹出</b>：① 点右上角狐狸图标；② 检查是否被当前窗口遮挡；③ 如仍无反应，在 chrome://extensions 把 MetaMask 开关一次再刷新本页。', false);
      try {
        // 先请求账户授权，并设置 8 秒超时兜底，避免扩展假死时按钮永久无响应
        const accounts = await withTimeout(eth.request({ method: 'eth_requestAccounts' }), 8000);
        if (!accounts || accounts.length === 0) {
          throw new Error('未获取到钱包账户，请在 MetaMask 中解锁后重试');
        }
        setConnectedAccount(accounts[0]);
        btn.textContent = '检查网络中...';
        showWalletBanner('钱包已连接（' + accounts[0].slice(0, 6) + '...' + accounts[0].slice(-4) + '），正在检查/切换到 ChainID 13370…', false);
        try {
          await ensureChainOnMetaMask(eth);
          hideWalletBanner();
        } catch (netErr) {
          showWalletBanner('钱包已连接，但自动切换网络未完成。请点击「1. 添加网络到 MetaMask」或在钱包内手动添加：' + manualNetworkHint(), true);
          console.warn('switch/add chain failed:', netErr);
        }
        await refreshAccountPanel();
      } catch (e) {
        statusEl.textContent = '未连接钱包';
        if (e && e.code === 'WALLET_TIMEOUT') {
          showWalletBanner('<b>MetaMask 8 秒内未响应</b>，最常见原因：① 钱包锁着或有旧授权弹窗挂在右上角狐狸图标里；② 扩展后台假死（去 <b>chrome://extensions</b> 把 MetaMask 关一下再开，再按 Cmd+Shift+R 刷新页面）；③ 多钱包扩展冲突。也可以先手动点右上角狐狸图标解锁后再重试。' + manualNetworkHint(), true);
        } else if (e && e.code === -32002) {
          showWalletBanner('<b>MetaMask 已有待处理的请求</b>，请直接点击浏览器右上角的狐狸图标完成授权或取消旧弹窗后重试。', true);
        } else if (e && e.code === 4001) {
          showWalletBanner('你已取消本次连接请求。', true);
        } else {
          showWalletBanner('连接失败：' + ((e && e.message) || e) + manualNetworkHint(), true);
        }
      } finally {
        btn.disabled = false;
        setConnectedAccount(currentAccount);
      }
    }

    async function requestFaucet() {
      if (!currentAccount) return alert('请先连接 MetaMask');
      const res = await fetch('/faucet', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ address: currentAccount })
      });
      const data = await res.json();
      if (!res.ok) return alert(data.error || '领水失败');
      showMsg('txMsg', '水龙头已提交交易: ' + data.txHash + '（等待出块到账 ' + data.amount + '）', false);
      pollTxUntilMined(data.txHash, 'txMsg', '水龙头已到账！');
    }

    async function pollTxUntilMined(txHash, msgElId, donePrefix) {
      for (let i = 0; i < 10; i++) {
        await new Promise(r => setTimeout(r, 1500));
        try {
          const res = await fetch('/tx/' + txHash);
          if (res.ok) {
            const detail = await res.json();
            await refreshAll();
            if (msgElId) {
              showMsg(msgElId, donePrefix + ' 区块 #' + detail.blockHeight + ' · ' + (detail.summary || txHash), !detail.success);
            }
            return;
          }
        } catch (_) {}
      }
    }

    async function sendTransfer() {
      if (!currentAccount) return showMsg('txMsg', '请先连接 MetaMask', true);
      try {
        const asset = document.getElementById('txAsset').value;
        const to = document.getElementById('txTo').value.trim();
        const amountStr = document.getElementById('txAmount').value.trim();
        encodeAddressHex(to);

        let txParams;
        if (asset === 'NATIVE') {
          const val = parseUnits(amountStr, 18);
          txParams = {
            from: currentAccount,
            to,
            value: '0x' + val.toString(16),
            gas: '0x5208'
          };
        } else {
          const [tokenAddr, decimalsStr] = asset.split(':');
          const val = parseUnits(amountStr, parseInt(decimalsStr, 10));
          txParams = {
            from: currentAccount,
            to: tokenAddr,
            value: '0x0',
            data: encodeERC20TransferData(to, val),
            gas: '0x15f90'
          };
        }

        const txHash = await getMetaMaskProvider().request({
          method: 'eth_sendTransaction',
          params: [txParams]
        });
        showMsg('txMsg', '交易已发送！Hash: ' + txHash + '（等待约 5 秒出块确认...）', false);
        pollTxUntilMined(txHash, 'txMsg', '交易已上链确认！');
      } catch (e) {
        showMsg('txMsg', '发送失败: ' + (e.message || e), true);
      }
    }

    async function createToken() {
      if (!currentAccount) return showMsg('tokMsg', '请先连接 MetaMask', true);
      try {
        const name = document.getElementById('tokName').value.trim();
        const symbol = document.getElementById('tokSymbol').value.trim();
        const decimals = parseInt(document.getElementById('tokDecimals').value, 10);
        const supplyStr = document.getElementById('tokSupply').value.trim();
        const supplyWei = parseUnits(supplyStr, decimals);
        const data = encodeCreateTokenData(name, symbol, decimals, supplyWei);

        const txHash = await getMetaMaskProvider().request({
          method: 'eth_sendTransaction',
          params: [{
            from: currentAccount,
            to: statusCache.tokenFactory,
            value: '0x0',
            data,
            gas: '0x249f0'
          }]
        });
        showMsg('tokMsg', '发币交易已提交！Hash: ' + txHash + '（等待约 5 秒打包确认...）', false);
        pollTxUntilMined(txHash, 'tokMsg', '发币成功！');
      } catch (e) {
        showMsg('tokMsg', '发币失败: ' + (e.message || e), true);
      }
    }

    async function watchToken(addr, symbol, decimals) {
      const eth = getMetaMaskProvider();
      if (!eth) return;
      try {
        await eth.request({
          method: 'wallet_watchAsset',
          params: {
            type: 'ERC20',
            options: { address: addr, symbol: symbol, decimals: decimals }
          }
        });
      } catch (e) {
        alert('添加代币失败: ' + (e.message || e));
      }
    }

    async function inspectBlock(idOrHash) {
      const res = await fetch('/block/' + idOrHash);
      const data = await res.json();
      renderDetail('区块 #' + data.Height + ' 详情', data);
    }

    async function inspectTx(hash) {
      const res = await fetch('/tx/' + hash);
      const data = await res.json();
      renderDetail('交易明细 ' + hash, data);
    }

    async function inspectAddress(addr) {
      const [accRes, txsRes] = await Promise.all([
        fetch('/account/' + addr),
        fetch('/address/' + addr + '/txs')
      ]);
      const acc = await accRes.json();
      const txs = await txsRes.json();
      renderDetail('地址资产与历史 ' + addr, { account: acc, recentTxs: txs });
    }

    function closeDetail() {
      const box = document.getElementById('detailBox');
      box.innerHTML = '';
    }

    function toggleRawJSON() {
      const pre = document.getElementById('detailRawPre');
      const btn = document.getElementById('btnToggleRaw');
      if (!pre || !btn) return;
      const hidden = pre.style.display === 'none';
      pre.style.display = hidden ? 'block' : 'none';
      btn.textContent = hidden ? '折叠原始 JSON' : '展开原始 JSON';
    }

    function renderDetail(title, obj) {
      const box = document.getElementById('detailBox');
      let txLinks = '';
      if (obj && Array.isArray(obj.transactions) && obj.transactions.length > 0) {
        txLinks = '<div style="margin:8px 0;">包含交易：' + obj.transactions.map(t =>
          '<a class="link mono" onclick="inspectTx(\'' + t.hash + '\')">' + t.hash.slice(0, 14) + '... (' + (t.summary || t.kind) + ')</a>'
        ).join(' | ') + '</div>';
      }
      let summaryBar = '';
      if (obj && obj.kind && obj.from !== undefined) {
        summaryBar = '<div style="margin:8px 0;padding:10px 12px;border-radius:8px;background:var(--panel-2);border:1px solid var(--border);font-size:13px;">' +
          '<span class="pill ' + (obj.success ? 'ok' : 'fail') + '" style="margin-right:8px;">' + (obj.success ? '成功' : '失败') + '</span>' +
          '<b>' + (obj.summary || obj.kind) + '</b>' +
          '<div class="mono" style="margin-top:6px;color:var(--muted);">区块: #' + obj.blockHeight + ' | 发送方: ' + obj.from + (obj.to ? ' | 接收方/合约: ' + obj.to : '') + ' | GasUsed: ' + obj.gasUsed + '</div>' +
        '</div>';
      }
      box.innerHTML =
        '<div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">' +
          '<strong class="mono" style="font-size:13px;">' + title + '</strong>' +
          '<div style="display:flex;gap:8px;">' +
            '<button id="btnToggleRaw" onclick="toggleRawJSON()">折叠原始 JSON</button>' +
            '<button onclick="closeDetail()">收起详情 ✕</button>' +
          '</div>' +
        '</div>' +
        summaryBar +
        txLinks +
        '<pre id="detailRawPre">' + JSON.stringify(obj, null, 2) + '</pre>';
    }

    async function runSearch() {
      const q = document.getElementById('searchInput').value.trim();
      if (!q) return;
      if (/^\d+$/.test(q)) return inspectBlock(q);
      if (/^(0x)?[0-9a-fA-F]{40}$/.test(q)) return inspectAddress(q.startsWith('0x') ? q : '0x' + q);
      if (/^(0x)?[0-9a-fA-F]{64}$/.test(q)) {
        const res = await fetch('/tx/' + q);
        if (res.ok) return renderDetail('交易明细 ' + q, await res.json());
        return inspectBlock(q);
      }
      alert('请输入有效的区块高度、64位交易/区块哈希或40位钱包地址');
    }

    async function refreshAccountPanel() {
      if (!currentAccount) return;
      const [accRes, txsRes] = await Promise.all([
        fetch('/account/' + currentAccount),
        fetch('/address/' + currentAccount + '/txs')
      ]);
      const acc = await accRes.json();
      const txs = await txsRes.json();
      document.getElementById('statBalance').textContent = acc.balanceFormatted + ' ' + (statusCache ? statusCache.nativeSymbol : 'DUAN');

      let html = '<div>Nonce: <b>' + acc.nonce + '</b> | 主币: <b>' + acc.balanceFormatted + '</b></div>';
      if (acc.tokens && acc.tokens.length > 0) {
        html += '<div style="margin-top:8px;"><b>持有代币：</b>' + acc.tokens.map(t =>
          '<span class="pill ok" style="margin-right:6px;">' + t.balanceFormatted + ' ' + t.symbol + '</span>'
        ).join('') + '</div>';
      }
      if (txs && txs.length > 0) {
        html += '<div style="margin-top:10px;"><b>最近交易：</b><br/>' + txs.slice(0, 6).map(t =>
          '<div style="margin-top:4px;"><span class="pill ' + (t.success ? 'ok' : 'fail') + '">' + (t.success ? '成功' : '失败') + '</span> ' +
          '<a class="link" onclick="inspectTx(\'' + t.hash + '\')">' + t.hash.slice(0, 14) + '...</a> ' +
          '<span style="color:var(--text);">' + (t.summary || t.kind) + '</span> (块 #' + t.blockHeight + ')</div>'
        ).join('') + '</div>';
      }
      document.getElementById('myAssets').innerHTML = html;
    }

    function formatShortTime(tsNs) {
      if (!tsNs) return '-';
      const d = new Date(tsNs / 1e6);
      const pad = n => String(n).padStart(2, '0');
      return pad(d.getMonth() + 1) + '-' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
    }

    function renderBlocksTable(blocks) {
      const onlyNonEmpty = document.getElementById('chkNonEmpty').checked;
      let rows = blocks;
      if (onlyNonEmpty) {
        const grouped = new Map();
        for (const tx of lastRecentTxs) {
          if (!grouped.has(tx.blockHeight)) {
            grouped.set(tx.blockHeight, {
              Height: tx.blockHeight,
              Hash: tx.blockHash || '',
              Validator: '',
              TxResponse: { TxCount: 0 },
              transactions: []
            });
          }
          const g = grouped.get(tx.blockHeight);
          g.TxResponse.TxCount++;
          g.transactions.push({ hash: tx.hash, summary: tx.summary, isDemo: tx.isDemo });
        }
        rows = [...grouped.values()].sort((a, b) => b.Height - a.Height).slice(0, 12);
      }
      document.getElementById('blockTable').innerHTML = rows.length === 0
        ? '<tr><td colspan="5" style="color:var(--muted);">暂无含交易区块</td></tr>'
        : rows.map(b => {
            const summary = (b.transactions && b.transactions.length > 0)
              ? b.transactions.map(tx => '<a class="link mono" onclick="inspectTx(\'' + tx.hash + '\')">' + (tx.summary || tx.hash.slice(0, 12)) + '</a>' + (tx.isDemo ? ' <span class="badge" style="font-size:10px;padding:1px 5px;">DEMO</span>' : '')).join('<br/>')
              : '<span style="color:var(--muted);">空块</span>';
            const hashCell = b.Hash ? (b.Hash.slice(0, 16) + '...') : '-';
            const valCell = b.Validator ? (b.Validator.slice(0, 12) + '...') : '-';
            return '<tr>' +
              '<td><a class="link" onclick="inspectBlock(' + b.Height + ')">#' + b.Height + '</a></td>' +
              '<td class="mono">' + hashCell + '</td>' +
              '<td class="mono">' + valCell + '</td>' +
              '<td>' + b.TxResponse.TxCount + '</td>' +
              '<td>' + summary + '</td>' +
            '</tr>';
          }).join('');
    }

    async function refreshAll() {
      try {
        const [stRes, blksRes, tokRes, txRes] = await Promise.all([
          fetch('/status'),
          fetch('/blocks?limit=12'),
          fetch('/tokens'),
          fetch('/txs/recent?limit=15&maxDemo=3')
        ]);
        statusCache = await stRes.json();
        const blocks = await blksRes.json();
        const tokens = await tokRes.json();
        const txData = txRes.ok ? await txRes.json() : [];
        lastRecentTxs = Array.isArray(txData) ? txData : [];

        if (Date.now() - lastUsersFetch > 10000) {
          lastUsersFetch = Date.now();
          fetch('/stats/users').then(r => r.ok ? r.json() : null).then(u => {
            if (u) document.getElementById('statUsers').textContent = u.totalUsers + ' / ' + u.totalFaucetClaims;
          }).catch(() => {});
        }

        document.getElementById('chainBadge').textContent = 'ChainID: ' + statusCache.chainId;
        document.getElementById('statHeight').textContent = '#' + statusCache.height;
        document.getElementById('statTokens').textContent = tokens.length;
        document.getElementById('statNode').textContent = statusCache.nodeId + ' (' + statusCache.validators.length + ' validators)';

        document.getElementById('recentTxTable').innerHTML = lastRecentTxs.length === 0
          ? '<tr><td colspan="5" style="color:var(--muted);">暂无链上交易</td></tr>'
          : lastRecentTxs.map(tx => {
              const fromShort = tx.from ? (tx.from.slice(0, 8) + '...' + tx.from.slice(-4)) : '-';
              const toShort = tx.to ? (tx.to.slice(0, 8) + '...' + tx.to.slice(-4)) : '-';
              const demoBadge = tx.isDemo ? ' <span class="badge" style="font-size:10px;padding:1px 5px;">DEMO</span>' : '';
              return '<tr>' +
                '<td><a class="link" onclick="inspectBlock(' + tx.blockHeight + ')">#' + tx.blockHeight + '</a></td>' +
                '<td class="mono" style="color:var(--muted);">' + formatShortTime(tx.timestamp) + '</td>' +
                '<td class="mono"><a class="link" onclick="inspectAddress(\'' + tx.from + '\')">' + fromShort + '</a> → <a class="link" onclick="inspectAddress(\'' + tx.to + '\')">' + toShort + '</a></td>' +
                '<td><a class="link mono" onclick="inspectTx(\'' + tx.hash + '\')">' + (tx.summary || tx.kind) + '</a>' + demoBadge + '</td>' +
                '<td>' + (tx.success ? '<span style="color:#34d399;">成功</span>' : '<span style="color:#f87171;">失败</span>') + '</td>' +
              '</tr>';
            }).join('');

        const sel = document.getElementById('txAsset');
        const prevVal = sel.value;
        sel.innerHTML = '<option value="NATIVE">' + statusCache.nativeSymbol + ' (主币)</option>' +
          tokens.map(t => '<option value="' + t.address + ':' + t.decimals + '">' + t.symbol + ' — ' + t.name + ' (' + t.address.slice(0, 10) + '...)</option>').join('');
        if ([...sel.options].some(o => o.value === prevVal)) sel.value = prevVal;

        document.getElementById('tokenTable').innerHTML = tokens.length === 0
          ? '<tr><td colspan="4" style="color:var(--muted);">暂无自定义币种，可在上方用 MetaMask 一键发币</td></tr>'
          : tokens.map(t => '<tr>' +
              '<td><b>' + t.symbol + '</b><br/><span class="mono" style="color:var(--muted);">' + t.name + '</span></td>' +
              '<td class="mono"><a class="link" onclick="inspectAddress(\'' + t.address + '\')">' + t.address.slice(0, 12) + '...</a></td>' +
              '<td class="mono">' + t.totalSupplyFormatted + '</td>' +
              '<td><button onclick="watchToken(\'' + t.address + '\',\'' + t.symbol + '\',' + t.decimals + ')">导入 MetaMask</button></td>' +
            '</tr>').join('');

        window.__lastBlocks = blocks;
        renderBlocksTable(blocks);

        await refreshAccountPanel();
      } catch (e) {
        console.error(e);
      }
    }

    document.getElementById('chkNonEmpty').addEventListener('change', () => {
      renderBlocksTable(window.__lastBlocks || []);
    });

    document.getElementById('btnAddChain').onclick = addNetworkToMetaMask;
    document.getElementById('btnConnect').onclick = connectMetaMask;
    document.getElementById('btnFaucet').onclick = requestFaucet;
    document.getElementById('searchInput').addEventListener('keydown', (e) => {
      if (e.key === 'Enter') runSearch();
      if (e.key === 'Escape') closeDetail();
    });

    function setConnectedAccount(addr) {
      currentAccount = addr || null;
      const statusEl = document.getElementById('walletStatus');
      const btn = document.getElementById('btnConnect');
      if (currentAccount) {
        statusEl.textContent = currentAccount.slice(0, 6) + '...' + currentAccount.slice(-4);
        statusEl.title = currentAccount;
        btn.textContent = '已连接 ✓';
        btn.className = 'success';
      } else {
        statusEl.textContent = '未连接钱包';
        statusEl.title = '';
        btn.textContent = '2. 连接 MetaMask';
        btn.className = 'primary';
      }
      document.getElementById('btnFaucet').style.display = currentAccount ? 'inline-block' : 'none';
      if (currentAccount) refreshAccountPanel();
    }

    const mmProvider = getMetaMaskProvider();
    if (mmProvider) {
      mmProvider.request({ method: 'eth_accounts' }).then((accs) => {
        if (accs && accs.length > 0) setConnectedAccount(accs[0]);
      }).catch(() => {});
      mmProvider.on('accountsChanged', (accs) => {
        setConnectedAccount(accs[0]);
      });
    }

    refreshAll();
    setInterval(refreshAll, 2000);
  </script>
</body>
</html>`

	out := strings.ReplaceAll(tpl, "__SEL_CREATE_TOKEN__", selCreateToken)
	out = strings.ReplaceAll(out, "__SEL_TRANSFER__", selTransfer)
	return out
}
