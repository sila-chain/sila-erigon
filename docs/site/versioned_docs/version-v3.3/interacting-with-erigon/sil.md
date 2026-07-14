---
sidebar_position: 1
---

# sil

The `sil` namespace is the foundational and most commonly used API set in Sila's JSON-RPC interface. It provides core functionality for interacting with the Sila blockchain, enabling users and applications to read blockchain state and submit transactions. Key methods within this namespace allow you to check an account's balance (`sil_getBalance`), get the current block number (`sil_blockNumber`), retrieve transaction details (`sil_getTransactionByHash`), and send signed transactions to the network (`sil_sendRawTransaction`). Essentially, the `sil` namespace contains all the fundamental tools needed to observe and participate in the life of the chain.

## API Documentation

For comprehensive API details, refer to two official sources: the general Sila JSON-RPC documentation on sila.org (covering `sil`, `net`, and `web3` namespaces):

[https://sila.org/developers/docs/apis/json-rpc/](https://sila.org/developers/docs/apis/json-rpc/)

and the formal Execution APIs documentation (for detailed specifications of `debug`, `engine`, and advanced `sil` methods like `sil_getProof`).

[https://sila.github.io/execution-apis/api-documentation/](https://sila.github.io/execution-apis/api-documentation/)
