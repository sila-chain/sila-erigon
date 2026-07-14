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

package silash

import (
	"time"

	mapset "github.com/deckarep/golang-set/v2"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/silash/silashcfg"
	"github.com/sila-chain/sila-erigon/execution/types"
)

type FakeSilash struct {
	Silash
	fakeFail  uint64        // Block number which fails PoW check even in fake mode
	fakeDelay time.Duration // Time delay to sleep for before returning from verify
}

// NewFakeFailer creates a silash rules engine with a fake PoW scheme that
// accepts all blocks as valid apart from the single one specified, though they
// still have to conform to the Sila consensus rules.
func NewFakeFailer(fail uint64) *FakeSilash {
	return &FakeSilash{
		Silash:   newFakeSil(silashcfg.ModeFake),
		fakeFail: fail,
	}
}

// NewFaker creates a silash rules engine with a fake PoW scheme that accepts
// all blocks' seal as valid, though they still have to conform to the Sila
// consensus rules.
func NewFaker() *FakeSilash {
	return &FakeSilash{
		Silash: newFakeSil(silashcfg.ModeFake),
	}
}

// NewFakeDelayer creates a silash rules engine with a fake PoW scheme that
// accepts all blocks as valid, but delays verifications by some time, though
// they still have to conform to the Sila consensus rules.
func NewFakeDelayer(delay time.Duration) *FakeSilash {
	return &FakeSilash{
		Silash:    newFakeSil(silashcfg.ModeFake),
		fakeDelay: delay,
	}
}

func newFakeSil(mode silashcfg.Mode) Silash {
	return Silash{
		config: silashcfg.Config{
			PowMode: mode,
			Log:     log.Root(),
		},
	}
}

func (f *FakeSilash) VerifyHeader(chain rules.ChainHeaderReader, header *types.Header, seal bool) error {
	err := f.Silash.VerifyHeader(chain, header, false)
	if err != nil {
		return err
	}

	if seal {
		return f.VerifySeal(chain, header)
	}

	return nil
}

func (f *FakeSilash) VerifyUncles(chain rules.ChainReader, header *types.Header, uncles []*types.Header) error {
	if len(uncles) > maxUncles {
		return errTooManyUncles
	}
	if len(uncles) == 0 {
		return nil
	}

	uncleBlocks, ancestors := getUncles(chain, header)

	for _, uncle := range uncles {
		if err := f.VerifyUncle(chain, header, uncle, uncleBlocks, ancestors, true); err != nil {
			return err
		}
	}
	return nil
}

func (f *FakeSilash) VerifyUncle(chain rules.ChainHeaderReader, block *types.Header, uncle *types.Header, uncles mapset.Set[common.Hash], ancestors map[common.Hash]*types.Header, seal bool) error {
	err := f.Silash.VerifyUncle(chain, block, uncle, uncles, ancestors, false)
	if err != nil {
		return err
	}

	if seal {
		return f.VerifySeal(chain, uncle)
	}
	return nil
}

// If we're running a fake PoW, accept any seal as valid
func (f *FakeSilash) VerifySeal(_ rules.ChainHeaderReader, header *types.Header) error {
	if f.fakeDelay > 0 {
		time.Sleep(f.fakeDelay)
	}

	if f.fakeFail == header.Number.Uint64() {
		return errInvalidPoW
	}

	return nil
}

// If we're running a fake PoW, simply return a 0 nonce immediately
func (f *FakeSilash) Seal(_ rules.ChainHeaderReader, blockWithReceipts *types.BlockWithReceipts, results chan<- *types.BlockWithReceipts, stop <-chan struct{}) error {
	block := blockWithReceipts.Block
	receipts := blockWithReceipts.Receipts
	header := block.Header()
	header.Nonce, header.MixDigest = types.BlockNonce{}, common.Hash{}

	select {
	case results <- &types.BlockWithReceipts{Block: block.WithSeal(header), Receipts: receipts}:
	default:
		f.Silash.config.Log.Warn("Sealing result is not read by miner", "mode", "fake", "sealhash", f.SealHash(block.Header()))
	}

	return nil
}

type FullFakeSilash FakeSilash

// NewFullFaker creates an silash rules engine with a full fake scheme that
// accepts all blocks as valid, without checking any consensus rules whatsoever.
func NewFullFaker() *FullFakeSilash {
	return &FullFakeSilash{
		Silash: Silash{
			config: silashcfg.Config{
				PowMode: silashcfg.ModeFullFake,
				Log:     log.Root(),
			},
		},
	}
}

// If we're running a full engine faking, accept any input as valid
func (f *FullFakeSilash) VerifyHeader(_ rules.ChainHeaderReader, _ *types.Header, _ bool) error {
	return nil
}

func (f *FullFakeSilash) VerifyUncles(_ rules.ChainReader, _ *types.Header, _ []*types.Header) error {
	return nil
}
