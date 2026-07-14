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

package tracer

import (
	"context"
	"time"

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/tracing/tracers"
	tracersConfig "github.com/sila-chain/sila-erigon/execution/tracing/tracers/config"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
	"github.com/sila-chain/sila-erigon/execution/vm"
	"github.com/sila-chain/sila-erigon/execution/vm/savmtypes"
	"github.com/sila-chain/sila-erigon/polygon/bor/borcfg"
	bortypes "github.com/sila-chain/sila-erigon/polygon/bor/types"
	"github.com/sila-chain/sila-erigon/rpc/jsonstream"
	"github.com/sila-chain/sila-erigon/rpc/transactions"
)

func TraceBorStateSyncTxnDebugAPI(
	ctx context.Context,
	chainConfig *chain.Config,
	traceConfig *tracersConfig.TraceConfig,
	ibs *state.IntraBlockState,
	blockHash common.Hash,
	blockNum uint64,
	blockTime uint64,
	blockCtx savmtypes.BlockContext,
	stream jsonstream.Stream,
	callTimeout time.Duration,
	msgs []*types.Message,
	txIndex int,
) (gasUsed uint64, err error) {
	txCtx := initStateSyncTxContext(blockNum, blockHash)
	tracer, streaming, cancel, err := transactions.AssembleTracer(ctx, traceConfig, txCtx.TxHash, uint256.NewInt(blockNum), blockHash, txIndex, stream, callTimeout)
	if err != nil {
		return gasUsed, err
	}

	defer cancel()
	stateReceiverContract := chainConfig.Bor.(*borcfg.BorConfig).StateReceiverContractAddress()
	tracer = NewBorStateSyncTxnTracer(tracer, stateReceiverContract)
	rules := blockCtx.Rules(chainConfig)
	stateWriter := state.NewNoopWriter()
	execCb := func(savm *vm.SAVM, refunds bool) (*savmtypes.ExecutionResult, error) {
		tracer.OnTxStart(savm.GetVMContext(), bortypes.NewBorTransaction(), accounts.ZeroAddress)
		res, err := traceBorStateSyncTxn(ctx, ibs, stateWriter, msgs, savm, rules, txCtx, refunds)
		tracer.OnTxEnd(&types.Receipt{}, err)
		if err != nil {
			return res, err
		}
		gasUsed = res.ReceiptGasUsed
		return res, nil
	}

	err = transactions.ExecuteTraceTx(blockCtx, txCtx, ibs, traceConfig, chainConfig, stream, tracer, streaming, nil, execCb)
	return gasUsed, err
}

func TraceBorStateSyncTxnTraceAPI(
	ctx context.Context,
	vmConfig *vm.Config,
	chainConfig *chain.Config,
	ibs *state.IntraBlockState,
	stateWriter state.StateWriter,
	blockCtx savmtypes.BlockContext,
	blockHash common.Hash,
	blockNum uint64,
	blockTime uint64,
	msgs []*types.Message,
	tracer *tracers.Tracer,
) (*savmtypes.ExecutionResult, error) {
	stateReceiverContract := chainConfig.Bor.(*borcfg.BorConfig).StateReceiverContractAddress()
	if tracer != nil {
		vmConfig.Tracer = NewBorStateSyncTxnTracer(tracer, stateReceiverContract).Hooks
	}

	txCtx := initStateSyncTxContext(blockNum, blockHash)
	savm := vm.NewSAVM(blockCtx, txCtx, ibs, chainConfig, *vmConfig)
	rules := savm.ChainRules()

	return traceBorStateSyncTxn(ctx, ibs, stateWriter, msgs, savm, rules, txCtx, true)
}

func traceBorStateSyncTxn(
	ctx context.Context,
	ibs *state.IntraBlockState,
	stateWriter state.StateWriter,
	msgs []*types.Message,
	savm *vm.SAVM,
	rules *chain.Rules,
	txCtx savmtypes.TxContext,
	refunds bool,
) (*savmtypes.ExecutionResult, error) {
	for _, msg := range msgs {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		gp := new(protocol.GasPool).AddGas(msg.Gas()).AddBlobGas(msg.BlobGas())
		_, err := protocol.ApplyMessage(savm, msg, gp, refunds, false /* gasBailout */, nil /* engine */)
		if err != nil {
			return nil, err
		}

		err = ibs.FinalizeTx(rules, stateWriter)
		if err != nil {
			return nil, err
		}

		// reset to reuse
		savm.Reset(txCtx, ibs)
	}

	return &savmtypes.ExecutionResult{}, nil
}

func initStateSyncTxContext(blockNum uint64, blockHash common.Hash) savmtypes.TxContext {
	return savmtypes.TxContext{
		TxHash:   bortypes.ComputeBorTxHash(blockNum, blockHash),
		Origin:   accounts.ZeroAddress,
		GasPrice: uint256.Int{},
	}
}
