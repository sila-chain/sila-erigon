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

package builder

import (
	"context"
	"fmt"

	"github.com/sila-chain/sila-erigon/common/dbg"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/exec"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/stagedsync"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/silutils"
)

type BuilderFinishCfg struct {
	chainConfig           *chain.Config
	engine                rules.Engine
	sealCancel            chan struct{}
	builderState          BuilderState
	blockReader           dbservices.FullBlockReader
	latestBlockBuiltStore *LatestBlockBuiltStore
}

func StageBuilderFinishCfg(
	chainConfig *chain.Config,
	engine rules.Engine,
	builderState BuilderState,
	sealCancel chan struct{},
	blockReader dbservices.FullBlockReader,
	latestBlockBuiltStore *LatestBlockBuiltStore,
) BuilderFinishCfg {
	return BuilderFinishCfg{
		chainConfig:           chainConfig,
		engine:                engine,
		builderState:          builderState,
		sealCancel:            sealCancel,
		blockReader:           blockReader,
		latestBlockBuiltStore: latestBlockBuiltStore,
	}
}

func finishBlock(ctx context.Context, tx kv.TemporalTx, cfg BuilderFinishCfg, logger log.Logger) error {
	const logPrefix = "BuilderFinish"
	if err := ctx.Err(); err != nil {
		return err
	}
	current := cfg.builderState.BuiltBlock

	// Short circuit when receiving duplicate result caused by resubmitting.
	//if w.chain.HasBlock(block.Hash(), block.NumberU64()) {
	//	continue
	//}

	block := types.NewBlockForAsembling(current.Header, current.Txns, current.Uncles, current.Receipts, current.Withdrawals)
	// Only embed the BAL hash in the header for SilaAmsterdam+ chains.
	// For pre-SilaAmsterdam chains with ExperimentalBAL, the BAL is computed
	// and validated but NOT included in the block header.
	if current.BlockAccessList != nil && cfg.chainConfig.IsAmsterdam(current.Header.Time) && !cfg.chainConfig.IsEIPDisabled(7928) {
		hash := current.BlockAccessList.Hash()
		block.HeaderNoCopy().BlockAccessListHash = &hash
	}
	blockWithReceipts := &types.BlockWithReceipts{Block: block, Receipts: current.Receipts, Requests: current.Requests, BlockAccessList: current.BlockAccessList}
	if dbg.LogHashMismatchReason() {
		silutils.LogReceipts(log.LvlInfo, "Block built", current.Receipts, current.Txns, cfg.chainConfig, current.Header, logger)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	*current = exec.AssembledBlock{} // hack to clean global data

	//sealHash := engine.SealHash(block.Header())
	// Reject duplicate sealing work due to resubmitting.
	//if sealHash == prev {
	//	s.Done()
	//	return nil
	//}
	//prev = sealHash
	cfg.latestBlockBuiltStore.AddBlockBuilt(block)

	// Tests may set pre-calculated nonce
	if block.NonceU64() != 0 {
		cfg.builderState.BuilderResultCh <- blockWithReceipts
		return nil
	}

	select {
	case cfg.builderState.PendingResultCh <- block:
	default:
		// PendingResultCh is a best-effort notification channel; drop if nobody is reading.
		// This prevents deadlock when Build is called again before the previous pending
		// block has been consumed (e.g. in tests or when the broadcaster is slow).
	}

	if block.Transactions().Len() > 0 {
		logger.Info(fmt.Sprintf("[%s] block ready for seal", logPrefix),
			"blockNum", block.NumberU64(),
			"nonce", block.NonceU64(),
			"hash", block.Hash(),
			"gasLimit", block.GasLimit(),
			"gasUsed", block.GasUsed(),
			"blobGasUsed", block.Header().BlobGasUsed,
			"transactionsCount", block.Transactions().Len(),
			"coinbase", block.Coinbase(),
			"stateRoot", block.Root(),
			"withdrawalsHash", block.WithdrawalsHash(),
			"requestsHash", block.RequestsHash(),
		)
	}
	// interrupt aborts the in-flight sealing task.
	select {
	case cfg.sealCancel <- struct{}{}:
	default:
		logger.Trace("No in-flight sealing task.")
	}
	chain := stagedsync.ChainReader{Cfg: cfg.chainConfig, Db: tx, BlockReader: cfg.blockReader, Logger: logger}
	if err := cfg.engine.Seal(chain, blockWithReceipts, cfg.builderState.BuilderResultCh, cfg.sealCancel); err != nil {
		// Return the error so Build sees it and doesn't block reading BuilderResultCh.
		return fmt.Errorf("block sealing failed: %w", err)
	}

	return nil
}
