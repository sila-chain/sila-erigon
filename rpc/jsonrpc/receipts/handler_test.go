// Copyright 2015 The go-sila Authors
// (original work)
// Copyright 2024 The Erigon Authors
// (modifications)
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

package receipts_test

import (
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/crypto"
	"github.com/sila-chain/sila-erigon/db/rawdb"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/execmodule/execmoduletester"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
	"github.com/sila-chain/sila-erigon/execution/rlp"
	"github.com/sila-chain/sila-erigon/execution/tests/blockgen"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/node/direct"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/sentryproto"
	"github.com/sila-chain/sila-erigon/p2p/protocols/sil"
	"github.com/sila-chain/sila-erigon/rpc/jsonrpc/receipts"
)

var (
	// testKey is a private key to use for funding a tester account.
	testKey, _ = crypto.HexToECDSA("b71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291")

	// testAddr is the Sila address of the tester account.
	testAddr = crypto.PubkeyToAddress(testKey.PublicKey)
)

func TestGetBlockHeaders(t *testing.T) {
	// Create a batch of tests for various scenarios
	limit := uint64(100)
	backend := mockWithGenerator(t, int(limit), nil)
	tx, err := backend.DB.BeginTemporalRo(backend.Ctx)
	require.NoError(t, err)
	defer tx.Rollback()
	// Create a "random" unknown hash for testing
	var unknown common.Hash
	for i := range unknown {
		unknown[i] = byte(i)
	}

	var blocks []*types.Block
	for i := uint64(0); i < limit; i++ {
		block, err := backend.BlockReader.BlockByNumber(backend.Ctx, tx, i)
		require.NoError(t, err)
		blocks = append(blocks, block)
	}

	currentBlock, err := backend.BlockReader.CurrentBlock(tx)
	require.NoError(t, err)

	getHashes := func(from, limit uint64) (hashes []common.Hash) {
		for i := uint64(0); i < limit; i++ {
			hashes = append(hashes, blocks[from-1-i].Hash())
		}
		return hashes
	}

	tests := []struct {
		query  *sil.GetBlockHeadersPacket // The query to execute for header retrieval
		expect []common.Hash              // The hashes of the block whose headers are expected
	}{
		// A single random block should be retrievable by hash
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Hash: blocks[limit/2].Hash()}, Amount: 1},
			[]common.Hash{blocks[limit/2].Hash()},
		},
		// A single random block should be retrievable by number
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: limit / 2}, Amount: 1},
			[]common.Hash{blocks[limit/2].Hash()},
		},
		// Multiple headers should be retrievable in both directions
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: limit / 2}, Amount: 3},
			[]common.Hash{
				blocks[limit/2].Hash(),
				blocks[limit/2+1].Hash(),
				blocks[limit/2+2].Hash(),
			},
		},
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: limit / 2}, Amount: 3, Reverse: true},
			[]common.Hash{
				blocks[limit/2].Hash(),
				blocks[limit/2-1].Hash(),
				blocks[limit/2-2].Hash(),
			},
		},
		// Multiple headers with skip lists should be retrievable
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: limit / 2}, Skip: 3, Amount: 3},
			[]common.Hash{
				blocks[limit/2].Hash(),
				blocks[limit/2+4].Hash(),
				blocks[limit/2+8].Hash(),
			},
		},
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: limit / 2}, Skip: 3, Amount: 3, Reverse: true},
			[]common.Hash{
				blocks[limit/2].Hash(),
				blocks[limit/2-4].Hash(),
				blocks[limit/2-8].Hash(),
			},
		},
		// The chain endpoints should be retrievable
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 0}, Amount: 1},
			[]common.Hash{blocks[0].Hash()},
		},
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64()}, Amount: 1},
			[]common.Hash{currentBlock.Hash()},
		},
		{ // If the peer requests a bit into the future, we deliver what we have
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64()}, Amount: 10},
			[]common.Hash{currentBlock.Hash()},
		},
		// Ensure protocol limits are honored
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64() - 1}, Amount: limit + 10, Reverse: true},
			getHashes(currentBlock.NumberU64(), limit),
		},
		// Check that requesting more than available is handled gracefully
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64() - 4}, Skip: 3, Amount: 3},
			[]common.Hash{
				blocks[currentBlock.NumberU64()-4].Hash(),
				currentBlock.Hash(),
			},
		},
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 4}, Skip: 3, Amount: 3, Reverse: true},
			[]common.Hash{
				blocks[4].Hash(),
				blocks[0].Hash(),
			},
		},
		// Check that requesting more than available is handled gracefully, even if mid skip
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64() - 4}, Skip: 2, Amount: 3},
			[]common.Hash{
				blocks[currentBlock.NumberU64()-4].Hash(),
				blocks[currentBlock.NumberU64()-1].Hash(),
			},
		}, {
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 4}, Skip: 2, Amount: 3, Reverse: true},
			[]common.Hash{
				blocks[4].Hash(),
				blocks[1].Hash(),
			},
		},
		// Check a corner case where requesting more can iterate past the endpoints
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 2}, Amount: 5, Reverse: true},
			[]common.Hash{
				blocks[2].Hash(),
				blocks[1].Hash(),
				blocks[0].Hash(),
			},
		},
		// Check a corner case where skipping causes overflow with reverse=false
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 1}, Amount: 2, Reverse: false, Skip: math.MaxUint64 - 1},
			[]common.Hash{
				blocks[1].Hash(),
			},
		},
		// Check a corner case where skipping causes overflow with reverse=true
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 1}, Amount: 2, Reverse: true, Skip: math.MaxUint64 - 1},
			[]common.Hash{
				blocks[1].Hash(),
			},
		},
		// Check another corner case where skipping causes overflow with reverse=false
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 1}, Amount: 2, Reverse: false, Skip: math.MaxUint64},
			[]common.Hash{
				blocks[1].Hash(),
			},
		},
		// Check another corner case where skipping causes overflow with reverse=true
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: 1}, Amount: 2, Reverse: true, Skip: math.MaxUint64},
			[]common.Hash{
				blocks[1].Hash(),
			},
		},
		// Check a corner case where skipping overflow loops back into the chain start
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Hash: blocks[3].Hash()}, Amount: 2, Reverse: false, Skip: math.MaxUint64 - 1},
			[]common.Hash{
				blocks[3].Hash(),
			},
		},
		// Check a corner case where skipping overflow loops back to the same header
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Hash: blocks[1].Hash()}, Amount: 2, Reverse: false, Skip: math.MaxUint64},
			[]common.Hash{
				blocks[1].Hash(),
			},
		},
		// Check that non existing headers aren't returned
		{
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Hash: unknown}, Amount: 1},
			[]common.Hash{},
		}, {
			&sil.GetBlockHeadersPacket{Origin: sil.HashOrNumber{Number: currentBlock.NumberU64() + 1}, Amount: 1},
			[]common.Hash{},
		},
	}
	for i, tt := range tests {
		_ = i
		var expectedHeaders []*types.Header
		for _, hash := range tt.expect {
			block, err := backend.BlockReader.BlockByHash(backend.Ctx, tx, hash)
			require.NoError(t, err)
			expectedHeaders = append(expectedHeaders, block.Header())
		}
		backend.StreamWg.Wait()
		backend.ReceiveWg.Add(1)
		encodedMessage, err := rlp.EncodeToBytes(sil.GetBlockHeadersPacket66{RequestId: 1, GetBlockHeadersPacket: tt.query})
		require.NoError(t, err)
		for _, err = range backend.Send(&sentryproto.InboundMessage{Id: sil.ToProto[direct.SIL68][sil.GetBlockHeadersMsg], Data: encodedMessage, PeerId: backend.PeerId}) {
			require.NoError(t, err)
		}
		expect, err := rlp.EncodeToBytes(sil.BlockHeadersPacket66{RequestId: 1, BlockHeadersPacket: expectedHeaders})
		require.NoError(t, err)
		backend.ReceiveWg.Wait()
		sentMessage, err := backend.SentMessage(i)
		require.NoError(t, err)
		require.Equal(t, sil.ToProto[backend.SentryClient.Protocol()][sil.BlockHeadersMsg], sentMessage.Id)
		require.Equal(t, expect, sentMessage.Data)
	}
}

func TestGetBlockReceipts(t *testing.T) {
	// Define three accounts to simulate transactions with
	acc1Key, _ := crypto.HexToECDSA("8a1f9a8f95be41cd7ccb6168179afb4504aefe388d1e14474d32c45c72ce7b7a")
	acc2Key, _ := crypto.HexToECDSA("49a7b37aa6f6645917e7b807e9d1c00d4fa71f18343b0d4122a4d2df64dd6fee")
	acc1Addr := crypto.PubkeyToAddress(acc1Key.PublicKey)
	acc2Addr := crypto.PubkeyToAddress(acc2Key.PublicKey)

	signer := types.LatestSignerForChainID(nil)
	// Create a chain generator with some simple transactions (blatantly stolen from @fjl/chain_markets_test)
	generator := func(i int, block *blockgen.BlockGen) {
		switch i {
		case 0:
			// In block 1, the test bank sends account #1 some siler.
			tx, _ := types.SignTx(types.NewTransaction(block.TxNonce(testAddr), acc1Addr, uint256.NewInt(10000), params.TxGas, nil, nil), *signer, testKey)
			block.AddTx(tx)
		case 1:
			// In block 2, the test bank sends some more siler to account #1.
			// acc1Addr passes it on to account #2.
			tx1, _ := types.SignTx(types.NewTransaction(block.TxNonce(testAddr), acc1Addr, uint256.NewInt(1000), params.TxGas, nil, nil), *signer, testKey)
			tx2, _ := types.SignTx(types.NewTransaction(block.TxNonce(acc1Addr), acc2Addr, uint256.NewInt(1000), params.TxGas, nil, nil), *signer, acc1Key)
			block.AddTx(tx1)
			block.AddTx(tx2)
		case 2:
			// Block 3 is empty but was mined by account #2.
			block.SetCoinbase(acc2Addr)
			block.SetExtra([]byte("yeehaw"))
		case 3:
			// Block 4 includes blocks 2 and 3 as uncle headers (with modified extra data).
			b2 := block.PrevBlock(1).Header()
			b2.Extra = []byte("foo")
			block.AddUncle(b2)
			b3 := block.PrevBlock(2).Header()
			b3.Extra = []byte("foo")
			block.AddUncle(b3)
		}
	}
	// Assemble the test environment
	m := mockWithGenerator(t, 4, generator)
	receiptsGetter := receipts.NewGenerator(m.Dirs, m.BlockReader, m.Engine, nil, time.Minute)
	// Collect the hashes to request, and the response to expect
	var (
		hashes   []common.Hash
		receipts []rlp.RawValue
	)
	tx, err := m.DB.BeginTemporalRo(m.Ctx)
	require.NoError(t, err)
	defer tx.Rollback()

	for i := uint64(0); i <= rawdb.ReadCurrentHeader(tx).Number.Uint64(); i++ {
		block, err := m.BlockReader.BlockByNumber(m.Ctx, tx, i)
		require.NoError(t, err)

		hashes = append(hashes, block.Hash())
		// If known, encode and queue for response packet

		r, err := receiptsGetter.GetReceipts(m.Ctx, m.ChainConfig, tx, block, sil.ReceiptsOpts{})
		require.NoError(t, err)
		encoded, err := rlp.EncodeToBytes(r)
		require.NoError(t, err)
		receipts = append(receipts, encoded)
	}

	require.NoError(t, err)
	b, err := rlp.EncodeToBytes(sil.GetReceiptsPacket66{RequestId: 1, GetReceiptsPacket: hashes})
	require.NoError(t, err)

	m.StreamWg.Wait()

	m.ReceiveWg.Add(1)
	// Send the hash request and verify the response
	for _, err = range m.Send(&sentryproto.InboundMessage{Id: sil.ToProto[direct.SIL68][sil.GetReceiptsMsg], Data: b, PeerId: m.PeerId}) {
		require.NoError(t, err)
	}

	expect, err := rlp.EncodeToBytes(sil.ReceiptsRLPPacket66{RequestId: 1, ReceiptsRLPPacket: receipts})
	require.NoError(t, err)
	m.ReceiveWg.Wait()
	sent, err := m.SentMessage(0)
	require.NoError(t, err)
	require.Equal(t, sil.ToProto[m.SentryClient.Protocol()][sil.ReceiptsMsg], sent.Id)
	require.Equal(t, expect, sent.Data)
}

// newTestBackend creates a chain with a number of explicitly defined blocks and
// wraps it into a mock backend.
func mockWithGenerator(t *testing.T, blocks int, generator func(int, *blockgen.BlockGen)) *execmoduletester.ExecModuleTester {
	m := execmoduletester.New(
		t,
		execmoduletester.WithGenesisSpec(&types.Genesis{
			Config: chain.TestChainBerlinConfig,
			Alloc:  types.GenesisAlloc{testAddr: {Balance: big.NewInt(1000000)}},
		}),
		execmoduletester.WithKey(testKey),
	)
	if blocks > 0 {
		chain, _ := blockgen.GenerateChain(m.ChainConfig, m.Genesis, m.Engine, m.DB, blocks, generator)
		err := m.InsertChain(chain)
		require.NoError(t, err)
	}
	return m
}
