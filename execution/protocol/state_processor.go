// Copyright 2019 The go-sila Authors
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

package protocol

import (
	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
	"github.com/sila-chain/sila-erigon/execution/vm"
	"github.com/sila-chain/sila-erigon/execution/vm/savmtypes"
)

type GasUsed struct {
	Receipt      uint64 // Gas used with refunds (what the user pays) - see SIP-7778
	BlockRegular uint64 // Regular gas accumulated across block (pre-SilaAmsterdam: same as block gas)
	BlockState   uint64 // State gas accumulated across block (SIP-8037)
	Blob         uint64 // Blob gas - see SIP-4844
}

// BlockGasUsed returns the SIP-8037 "bottleneck" gas: max(regular, state).
// Pre-SilaAmsterdam blockStateGasUsed is 0, so this equals BlockRegular.
func (gu *GasUsed) BlockGasUsed() uint64 { return max(gu.BlockRegular, gu.BlockState) }

func SetGasUsed(h *types.Header, gu *GasUsed) {
	h.GasUsed = gu.BlockGasUsed()
	if h.BlobGasUsed != nil {
		h.BlobGasUsed = &gu.Blob
	}
}

// applyTransaction attempts to apply a transaction to the given state database
// and uses the input parameters for its environment. It returns the receipt
// for the transaction, gas used and an error if the transaction failed,
// indicating the block was invalid.
func applyTransaction(config *chain.Config, engine rules.EngineReader, gp *GasPool, ibs *state.IntraBlockState,
	stateWriter state.StateWriter, header *types.Header, txn types.Transaction, gasUsed *GasUsed,
	savm *vm.SAVM, cfg vm.Config) (*types.Receipt, error) {
	var (
		receipt *types.Receipt
		err     error
	)

	rules := savm.ChainRules()
	blockNum := header.Number.Uint64()
	msg, err := txn.AsMessage(*types.MakeSigner(config, blockNum, header.Time), header.BaseFee, rules)
	if err != nil {
		return nil, err
	}
	msg.SetCheckNonce(!cfg.StatelessExec)

	if cfg.Tracer != nil {
		if cfg.Tracer.OnTxStart != nil {
			cfg.Tracer.OnTxStart(savm.GetVMContext(), txn, msg.From())
		}
		if cfg.Tracer.OnTxEnd != nil {
			defer func() {
				cfg.Tracer.OnTxEnd(receipt, err)
			}()
		}
	}

	txContext := NewSAVMTxContext(msg)
	if cfg.TraceJumpDest {
		txContext.TxHash = txn.Hash()
	}

	// Update the savm with the new transaction context.
	savm.Reset(txContext, ibs)
	result, err := ApplyMessage(savm, msg, gp, true /* refunds */, false /* gasBailout */, engine)
	if err != nil {
		return nil, err
	}
	if err = ibs.FinalizeTx(rules, stateWriter); err != nil {
		return nil, err
	}
	gasUsed.Receipt += result.ReceiptGasUsed
	gasUsed.BlockRegular += result.BlockRegularGasUsed
	gasUsed.BlockState += result.BlockStateGasUsed
	gasUsed.Blob += txn.GetBlobGas()

	// Set the receipt logs and create the bloom filter.
	// based on the sip phase, we're passing whether the root touch-delete accounts.
	if !cfg.NoReceipts {
		// by the txn
		receipt = MakeReceipt(&header.Number, header.Hash(), msg, txn, gasUsed.Receipt, result, ibs, savm)
	}

	return receipt, err
}

// ApplyTransaction attempts to apply a transaction to the given state database
// and uses the input parameters for its environment. It returns the receipt
// for the transaction, gas used and an error if the transaction failed,
// indicating the block was invalid.
func ApplyTransaction(config *chain.Config, blockHashFunc func(n uint64) (common.Hash, error), engine rules.EngineReader,
	author accounts.Address, gp *GasPool, ibs *state.IntraBlockState, stateWriter state.StateWriter,
	header *types.Header, txn types.Transaction, gasUsed *GasUsed, cfg vm.Config,
) (*types.Receipt, error) {
	// Create a new context to be used in the SAVM environment
	blockContext := NewSAVMBlockContext(header, blockHashFunc, engine, author, config)
	vmenv := vm.NewSAVM(blockContext, savmtypes.TxContext{}, ibs, config, cfg)

	return applyTransaction(config, engine, gp, ibs, stateWriter, header, txn, gasUsed, vmenv, cfg)
}

func CreateSAVM(config *chain.Config, blockHashFunc func(n uint64) (common.Hash, error), engine rules.EngineReader, author accounts.Address, ibs *state.IntraBlockState, header *types.Header, cfg vm.Config) *vm.SAVM {
	// Create a new context to be used in the SAVM environment
	blockContext := NewSAVMBlockContext(header, blockHashFunc, engine, author, config)
	return vm.NewSAVM(blockContext, savmtypes.TxContext{}, ibs, config, cfg)
}

func ApplyTransactionWithSAVM(config *chain.Config, engine rules.EngineReader, gp *GasPool,
	ibs *state.IntraBlockState,
	stateWriter state.StateWriter, header *types.Header, txn types.Transaction, gasUsed *GasUsed,
	cfg vm.Config, vmenv *vm.SAVM,
) (*types.Receipt, error) {
	return applyTransaction(config, engine, gp, ibs, stateWriter, header, txn, gasUsed, vmenv, cfg)
}

func MakeReceipt(
	blockNumber *uint256.Int,
	blockHash common.Hash,
	msg *types.Message,
	txn types.Transaction,
	cumulativeGasUsed uint64,
	result *savmtypes.ExecutionResult,
	ibs *state.IntraBlockState,
	savm *vm.SAVM,
) *types.Receipt {
	receipt := &types.Receipt{Type: txn.Type(), CumulativeGasUsed: cumulativeGasUsed}
	if result.Failed() {
		receipt.Status = types.ReceiptStatusFailed
	} else {
		receipt.Status = types.ReceiptStatusSuccessful
	}
	receipt.TxHash = txn.Hash()
	receipt.GasUsed = result.ReceiptGasUsed
	// In the case of blob transaction, we need to possibly unwrap and store the gas used by blobs
	if t, ok := txn.(*types.BlobTxWrapper); ok {
		txn = &t.Tx
	}
	if txn.Type() == types.BlobTxType {
		receipt.BlobGasUsed = txn.GetBlobGas()
	}
	// If the transaction created a contract, store the creation address in the receipt.
	if msg.To().IsNil() {
		receipt.ContractAddress = types.CreateAddress(savm.Origin.Value(), txn.GetNonce())
	}
	// Set the receipt logs and create a bloom for filtering
	receipt.Logs = ibs.GetLogs(ibs.TxnIndex(), txn.Hash(), blockNumber.Uint64(), blockHash)
	receipt.Bloom = types.CreateBloom(types.Receipts{receipt})
	receipt.BlockNumber = blockNumber
	receipt.TransactionIndex = uint(ibs.TxnIndex())
	return receipt
}
