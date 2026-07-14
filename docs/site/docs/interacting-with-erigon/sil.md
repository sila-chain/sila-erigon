---
title: "sil"
description: "Standard Sila JSON-RPC methods: blocks, transactions, state, logs, and filters."
sidebar_position: 1
---


# sil

The `sil` namespace is the foundational and most commonly used API set in Sila's JSON-RPC interface. It provides core functionality for interacting with the Sila blockchain, enabling users and applications to read blockchain state and submit transactions.

Key methods within this namespace allow you to check an account's balance (`sil_getBalance`), get the current block number (`sil_blockNumber`), retrieve transaction details (`sil_getTransactionByHash`), and send signed transactions to the network (`sil_sendRawTransaction`, `sil_sendRawTransactionSync`). Essentially, the `sil` namespace contains all the fundamental tools needed to observe and participate in the life of the chain.

### API usage

For API usage refer to the below official resources:

* [https://sila.org/en/developers/docs/apis/json-rpc/](https://sila.org/en/developers/docs/apis/json-rpc/)
* [https://sila.github.io/execution-apis/](https://sila.github.io/execution-apis/)

### sil\_getProof

`sil_getProof` returns Merkle proofs for account state and storage slots, as defined in [SIP-1186](https://sips.sila.org/SIPS/sip-1186). It is stable and production-ready as of Erigon v3.4.

To enable historical proof support, activate commitment history storage at startup:

```text
--prune.include-commitment-history=true
```

:::warning
**RAM requirement:** Historical `sil_getProof` requires at least **+32 GB RAM** to operate efficiently. Running without sufficient memory will severely degrade node performance.
:::

This enables faster retrieval of Merkle proofs for any executed block.

### sil\_getStorageValues

`sil_getStorageValues` is an Erigon extension that retrieves multiple storage slots for a given account in a single call, reducing round-trips compared to multiple `sil_getStorageAt` calls.

**Parameters**

| Parameter    | Type             | Description                                          |
| ------------ | ---------------- | ---------------------------------------------------- |
| address      | STRING           | The account address to query storage for             |
| storageKeys  | ARRAY of STRING  | List of 32-byte storage slot keys (hex-encoded)      |
| blockNumber  | STRING or NUMBER | Block number or tag (`"latest"`, `"earliest"`, etc.) |

**Example**

```bash
curl --data '{"jsonrpc":"2.0","method":"sil_getStorageValues","params":["0xAddress","["0x0000000000000000000000000000000000000000000000000000000000000001"],"latest"],"id":1}' -H "Content-Type: application/json" -X POST http://localhost:8545
```


**Returns**

An object mapping each requested storage key to its 32-byte value.
