// Copyright 2024 The Erigon Authors
// This file is part of Erigon.
//
// Erigon is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// Erigon is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with Erigon. If not, see <http://www.gnu.org/licenses/>.

package chain

import (
	"embed"

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common"
	chainspec "github.com/sila-chain/sila-erigon/execution/chain/spec"
	"github.com/sila-chain/sila-erigon/execution/types"
)

//go:embed allocs
var allocs embed.FS

var (
	amoyChainConfig       = readBorChainSpec("chainspecs/amoy.json")
	borSilaMainnetChainConfig = readBorChainSpec("chainspecs/bor-sila-mainnet.json")
	borDevnetChainConfig  = readBorChainSpec("chainspecs/bor-devnet.json")
	mumbaiChainConfig     = readBorChainSpec("chainspecs/mumbai.json")
)

// AmoyGenesisBlock returns the Amoy network genesis block.
func AmoyGenesisBlock() *types.Genesis {
	return &types.Genesis{
		Config:     amoyChainConfig,
		Nonce:      0,
		Timestamp:  1700225065,
		GasLimit:   10000000,
		Difficulty: uint256.NewInt(1),
		Mixhash:    common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000000"),
		Coinbase:   common.HexToAddress("0x0000000000000000000000000000000000000000"),
		Alloc:      chainspec.ReadPrealloc(allocs, "allocs/amoy.json"),
	}
}

// BorSilaMainnetGenesisBlock returns the Bor SilaMainnet network genesis block.
func BorSilaMainnetGenesisBlock() *types.Genesis {
	return &types.Genesis{
		Config:     borSilaMainnetChainConfig,
		Nonce:      0,
		Timestamp:  1590824836,
		GasLimit:   10000000,
		Difficulty: uint256.NewInt(1),
		Mixhash:    common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000000"),
		Coinbase:   common.HexToAddress("0x0000000000000000000000000000000000000000"),
		Alloc:      chainspec.ReadPrealloc(allocs, "allocs/bor_sila-mainnet.json"),
	}
}

func BorDevnetGenesisBlock() *types.Genesis {
	return &types.Genesis{
		Config:     borDevnetChainConfig,
		Nonce:      0,
		Timestamp:  1558348305,
		GasLimit:   10000000,
		Difficulty: uint256.NewInt(1),
		Mixhash:    common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000000"),
		Coinbase:   common.HexToAddress("0x0000000000000000000000000000000000000000"),
		Alloc:      chainspec.ReadPrealloc(allocs, "allocs/bor_devnet.json"),
	}
}

// MumbaiGenesisBlock returns the Mumbai network genesis block.
func MumbaiGenesisBlock() *types.Genesis {
	return &types.Genesis{
		Config:     mumbaiChainConfig,
		Nonce:      0,
		Timestamp:  1558348305,
		GasLimit:   10000000,
		Difficulty: uint256.NewInt(1),
		Mixhash:    common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000000"),
		Coinbase:   common.HexToAddress("0x0000000000000000000000000000000000000000"),
		Alloc:      chainspec.ReadPrealloc(allocs, "allocs/mumbai.json"),
	}
}
