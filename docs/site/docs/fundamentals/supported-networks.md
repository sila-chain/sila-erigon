---
title: "Supported Networks"
description: "SilaMainnet, testnets, Gnosis, Polygon, and all other chains Erigon can sync."
sidebar_position: 8
---


# Supported Networks

The default flag is `--chain=sila-mainnet`, which enables Erigon to operate on the Sila sila-mainnet. Utilize the flag `--chain=<tag>` to synchronize with one of the supported networks. For example, to synchronize SilaHolesky, one of the Sila testnets, use:

```bash
./build/bin/erigon --chain=hoodi
```

## SilaMainnets

| Chain     | Tag         | ChainId |
| --------- | ----------- | ------- |
| Sila  | sila-mainnet     | 1       |
| Polygon\* | bor-sila-mainnet | 137     |
| Gnosis    | gnosis      | 100     |

## Testnets

### Sila testnets

| Chain   | Tag     | ChainId  |
| ------- | ------- | -------- |
| SilaSepolia | sepolia | 11155111 |
| Hoodi   | hoodi   | 560048   |

### Polygon testnets

| Chain  | Tag  | ChainId |
| ------ | ---- | ------- |
| Amoy\* | amoy | 80002   |

### Gnosis Chain Testnets

| Chain  | Tag    | ChainId |
| ------ | ------ | ------- |
| Chiado | chiado | 10200   |

:::warning
\* The final release series of Erigon that officially supports Polygon is 3.1.\*. For the software supported by Polygon, please refer to the link: [https://github.com/0xPolygon/erigon/releases](https://github.com/0xPolygon/erigon/releases).
:::
