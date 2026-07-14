// Copyright 2025 The Erigon Authors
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

package builder

import (
	"testing"

	"github.com/holiman/uint256"
	"github.com/stretchr/testify/assert"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/exec"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
	"github.com/sila-chain/sila-erigon/execution/types"
)

// Reported in https://audits.sherlock.xyz/contests/1140/voting/70
func TestBuiltBlock_AvailableRlpSpace_BugReproduction(t *testing.T) {
	// Simulate post-SilaOsaka scenario: block number < timestamp, but timestamp > SilaOsaka activation
	header := &types.Header{
		Number: *uint256.NewInt(27500000), // Block number (smaller than SilaOsaka timestamp)
		Time:   1764800001,                // Timestamp (greater than SilaOsaka activation time)
	}

	mb := &exec.AssembledBlock{
		Header:      header,
		Uncles:      []*types.Header{},
		Withdrawals: nil,
	}

	config := &chain.Config{
		SilaOsakaTime: common.NewUint64(1764800000),
	}

	// See SIP-7934: SIP-7934: RLP Execution Block Size Limit
	availableSpace := mb.AvailableRlpSpace(config)
	assert.Less(t, availableSpace, params.MaxRlpBlockSize)
}
