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

package exec

import (
	"fmt"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol"
	"github.com/sila-chain/sila-erigon/execution/protocol/aa"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/tracing"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/vm"
	"github.com/sila-chain/sila-erigon/execution/vm/savmtypes"
	"github.com/sila-chain/sila-erigon/rpc/transactions"
)

type GenericTracer interface {
	TracingHooks() *tracing.Hooks
	SetTransaction(tx types.Transaction)
	Found() bool
}

type Resetable interface {
	Reset()
}

type TraceWorker struct {
	stateReader  *state.HistoryReaderV3
	engine       rules.EngineReader
	headerReader dbservices.HeaderReader
	tx           kv.Getter
	chainConfig  *chain.Config
	tracer       GenericTracer
	ibs          *state.IntraBlockState
	savm          *vm.SAVM

	// calculated by .changeBlock()
	blockHash common.Hash
	blockNum  uint64
	header    *types.Header
	blockCtx  *savmtypes.BlockContext
	rules     *chain.Rules
	signer    *types.Signer
	vmConfig  *vm.Config
}

func NewTraceWorker(tx kv.TemporalTx, cc *chain.Config, engine rules.EngineReader, br dbservices.HeaderReader, tracer GenericTracer) *TraceWorker {
	stateReader := state.NewHistoryReaderV3(tx, 0)

	ie := &TraceWorker{
		tx:           tx,
		engine:       engine,
		chainConfig:  cc,
		headerReader: br,
		stateReader:  stateReader,
		tracer:       tracer,
		savm:          vm.NewSAVM(savmtypes.BlockContext{}, savmtypes.TxContext{}, nil, cc, vm.Config{}),
		vmConfig:     &vm.Config{NoBaseFee: true},
		ibs:          state.New(stateReader),
	}
	if tracer != nil {
		ie.vmConfig.Tracer = tracer.TracingHooks()
	}
	return ie
}

func (e *TraceWorker) Close() {}

func (e *TraceWorker) ChangeBlock(header *types.Header) {
	e.blockNum = header.Number.Uint64()
	blockCtx := transactions.NewSAVMBlockContext(e.engine, header, true /* requireCanonical */, e.tx, e.headerReader, e.savm.ChainConfig())
	e.blockCtx = &blockCtx
	e.blockHash = header.Hash()
	e.header = header
	e.rules = blockCtx.Rules(e.chainConfig)
	e.signer = types.MakeSigner(e.chainConfig, e.blockNum, header.Time)
}

func (e *TraceWorker) GetRawLogs(txIdx int) types.Logs { return e.ibs.GetRawLogs(txIdx) }
func (e *TraceWorker) GetLogs(txIndex int, txnHash common.Hash, blockNumber uint64, blockHash common.Hash) []*types.Log {
	return e.ibs.GetLogs(txIndex, txnHash, blockNumber, blockHash)
}

func (e *TraceWorker) ExecTxn(txNum uint64, txIndex int, txn types.Transaction, gasBailout bool) error {
	e.stateReader.SetTxNum(txNum)
	e.ibs.Reset()
	e.ibs.SetTxContext(e.blockNum, txIndex)

	msg, err := txn.AsMessage(*e.signer, e.header.BaseFee, e.rules)
	if txn.Type() != types.AccountAbstractionTxType && err != nil {
		return err
	}
	msg.SetCheckNonce(!e.vmConfig.StatelessExec)

	txContext := protocol.NewSAVMTxContext(msg)
	if e.vmConfig.TraceJumpDest {
		txContext.TxHash = txn.Hash()
	}
	e.savm.ResetBetweenBlocks(*e.blockCtx, txContext, e.ibs, *e.vmConfig, e.rules)

	gp := new(protocol.GasPool).AddGas(txn.GetGasLimit()).AddBlobGas(txn.GetBlobGas())

	if txn.Type() == types.AccountAbstractionTxType {
		aaTxn := txn.(*types.AccountAbstractionTransaction)
		savm := vm.NewSAVM(*e.blockCtx, txContext, e.ibs, e.chainConfig, *e.vmConfig)
		paymasterContext, validationGasUsed, err := aa.ValidateAATransaction(aaTxn, e.ibs, gp, e.header, savm, e.chainConfig)
		if err != nil {
			return err
		}

		_, _, err = aa.ExecuteAATransaction(aaTxn, paymasterContext, validationGasUsed, gp, savm, e.header, e.ibs)
		if err != nil {
			return err
		}
	} else {
		result, err := protocol.ApplyMessage(e.savm, msg, gp, true /* refunds */, gasBailout /* gasBailout */, e.engine)
		if err != nil {
			if result == nil {
				return fmt.Errorf("%w: blockNum=%d, txNum=%d", err, e.blockNum, txNum)
			}
			return fmt.Errorf("%w: blockNum=%d, txNum=%d, %s", err, e.blockNum, txNum, result.Err)
		}
	}

	e.ibs.SoftFinalise()
	if e.vmConfig.Tracer != nil {
		if e.tracer.Found() {
			e.tracer.SetTransaction(txn)
		}
	}

	return nil
}
