# duanBlock (go-blockChain)

[English](README.en.md) | [中文](README.md)

[![CI](https://github.com/yinfengjiujian/go-blockchain/actions/workflows/ci.yml/badge.svg)](https://github.com/yinfengjiujian/go-blockchain/actions/workflows/ci.yml)

A lightweight **PoA (Proof-of-Authority) blockchain implemented in Go**, natively compatible with **Ethereum wallets (MetaMask, `ethers.js`, `viem`)** and **ERC-20 standards**, featuring atomic `bbolt` storage with checkpoints, P2P TCP sync, fork reorganization, a built-in token factory, faucet, and web block explorer.

---

## Architecture

```mermaid
flowchart LR
    Wallet["MetaMask / ethers.js / Web UI"] -->|JSON-RPC 2.0 / REST| Routes["routes (Echo + CORS + Rate Limit)"]
    Routes --> Handlers["handlers (eth_rpc / Explorer / Faucet)"]
    Handlers --> Node["network.Server (PoA Loop + TxPool + Sync)"]
    Node <-->|TCP 4-byte Len + Gob| Peers["Peer Nodes"]
    Node --> Core["core.BlockChain (Validator / VM / ERC-20 / Reorg)"]
    Core --> State["StateRoot & ReceiptsRoot (Header v2)"]
    Core --> Store["bbolt Storage (Hot Cache 256 + Checkpoints)"]
```

---

## Key Features

- **Ethereum & MetaMask Compatibility**
  - `secp256k1` signing, `Keccak-256` `0x` address derivation, and 65-byte recoverable signatures (`Ecrecover`).
  - RLP transaction decoding & verification for **Legacy / EIP-155, EIP-2930, and EIP-1559** with 18-decimal `*big.Int` (Wei) balances.
  - Standard **Ethereum JSON-RPC 2.0** endpoint (`eth_chainId`, `eth_blockNumber`, `eth_getBalance`, `eth_getTransactionCount`, `eth_gasPrice`, `eth_feeHistory`, `eth_estimateGas`, `eth_sendRawTransaction`, `eth_getTransactionByHash`, `eth_getTransactionReceipt`, `eth_call`, `eth_getCode`, `eth_getLogs`, etc.), including batch requests.
- **Built-in ERC-20 Token Factory**
  - System contract `TokenFactory` at `0x0000000000000000000000000000000000001000` supporting one-click `createToken(name, symbol, decimals, totalSupply)` calls from MetaMask.
  - Native ERC-20 support (`name`, `symbol`, `decimals`, `totalSupply`, `balanceOf`, `allowance`, `transfer`, `approve`, `transferFrom`) and standard `Transfer` / `Approval` / `TokenCreated` logs.
- **PoA Consensus, Sync & Atomic Reorg**
  - Round-robin block production (`Height % len(validators)`) with **timeout-skip failover**, monotonic timestamp bounds, and max future clock drift protection (`MaxFutureBlockDrift = 15s`).
  - P2P TCP networking with automatic reconnect and batched pagination sync.
  - In-memory branch dry-run and **atomic fork reorganization** (`BlockChain.Reorg`) — switches chains only after full PoA, `StateRoot`, and `ReceiptsRoot` verification succeeds on a strictly longer branch, while requeuing orphaned transactions.
- **Storage & State Integrity**
  - `Header.Version == 2` commits deterministic `StateRoot` (zero-copy streaming Keccak-256) and `ReceiptsRoot`.
  - Cold/hot block cache (latest 256 blocks in memory) backed by atomic single-transaction `bbolt` commits, periodic checkpoints, and offline compaction (`--mode compact`).
- **Operational Security & Keystore V3**
  - `MinGasPrice`, token creation fee, global symbol uniqueness, O(1) per-sender `TxPool` limits with gas-price-aware k-way merge ordering, 3-tier faucet rate limits, 1 MB HTTP body limit, and loopback-gated proxy IP extraction.
  - Supports **Web3 Keystore V3** encrypted keyfiles (`scrypt` + `AES-128-CTR` + constant-time `Keccak-256` MAC check) alongside legacy plaintext `0600` JSON keyfiles.

---

## Project Layout

```text
├── api/        # HTTP/RPC server wiring & embedded Web Wallet/Explorer UI
├── core/       # Chain engine, blocks, RLP tx, ABI, ERC-20, VM, PoA validator, bbolt storage
├── crypto/     # secp256k1, Keccak-256, Ecrecover, plaintext & Keystore V3 keyfiles
├── handlers/   # Ethereum JSON-RPC 2.0, Explorer REST API & rate-limited faucet
├── network/    # P2P TCP transport, node server, PoA loop, sync & gas-price TxPool
├── routes/     # Echo router, CORS, body size cap & sliding-window POST rate limiter
├── types/      # Address, Hash & List primitives
├── main.go     # CLI entry: demo, init, node, compact, demo-bot, send-tx
├── Dockerfile
├── docker-compose.yml
└── .github/workflows/ci.yml
```

---

## Quick Start

### Option 1: Docker Compose (3-Node PoA Testnet)

Start a persistent 3-validator cluster (`node0`, `node1`, `node2`) with automatic genesis initialization:

```bash
docker compose up --build -d
```

- Web UI & JSON-RPC: `http://127.0.0.1:9991` (`node0`, with faucet)
- Peer APIs: `http://127.0.0.1:9992` (`node1`), `http://127.0.0.1:9993` (`node2`)
- Check health: `curl http://127.0.0.1:9991/status`
- Stop cluster: `docker compose down` (add `-v` to wipe chain data and genesis)

### Option 2: Run Locally with Go (1.24+)

```bash
make build
./bin/duanBlock --datadir ./data --block-time 5s
```

Run tests with race detection and vet:

```bash
go vet ./...
go test -count=1 -race ./...
```

### Option 3: Initialize & Run Independent Nodes

```bash
./bin/duanBlock --mode init --datadir ./testnet --validators 3 --block-time 5s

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

Send a quick EIP-155 test transfer (automatically reads `chainId` from `/status`):

```bash
./bin/duanBlock --mode send-tx --amount 5 --api-url http://localhost:9991
```

Offline `bbolt` compaction:

```bash
./bin/duanBlock --mode compact --datadir ./testnet/data
```

---

## MetaMask Setup

| Field | Value |
|---|---|
| Network Name | `duanBlock Testnet` |
| RPC URL | `http://127.0.0.1:9991` |
| Chain ID | `13370` (`0x343a`) |
| Currency Symbol | `DUAN` |

---

## HTTP & JSON-RPC Endpoints

| Endpoint | Description |
|---|---|
| `GET /` | Embedded Web wallet console & real-time block explorer |
| `POST /` or `POST /rpc` | Ethereum JSON-RPC 2.0 endpoint (single & batch requests) |
| `GET /status` | ChainID, height, latest hash, validator set & `TokenFactory` |
| `GET /blocks?limit=20&offset=0` | Paginated latest blocks |
| `GET /block/:hashorid` | Block details & transaction summaries by height or hash |
| `GET /tx/:hash` | Transaction details, execution receipt & event logs |
| `GET /account/:address` | Native balance, nonce & ERC-20 holdings |
| `GET /address/:address/txs` | Address transaction history |
| `GET /tokens` / `GET /token/:address` | List all issued tokens or query a single token |
| `POST /faucet` | Claim testnet DUAN (`{"address":"0x..."}`) |

---

## Related Docs (Chinese)

- [README.md](README.md) — Chinese overview
- [USER_GUIDE.md](USER_GUIDE.md) — End-user MetaMask guide
- [TESTNET_GUIDE.md](TESTNET_GUIDE.md) — Multi-node deployment & API guide
- [TEAM_PLAYBOOK.md](TEAM_PLAYBOOK.md) — Daemon operations & team demo playbook
