// Copyright 2014 The go-sila Authors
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

package vm

import (
	"errors"
	"fmt"
	"sync/atomic"

	keccak "github.com/erigontech/fastkeccak"
	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/crypto"
	"github.com/sila-chain/sila-erigon/common/dbg"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol/mdgas"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/tracing"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
	"github.com/sila-chain/sila-erigon/execution/vm/savmtypes"
)

func (savm *SAVM) precompile(addr accounts.Address) (PrecompiledContract, bool) {
	// Precompiled contracts can be overridden, otherwise determine the active set based on chain rules
	precompiles := savm.precompiles
	if precompiles == nil {
		precompiles = Precompiles(savm.chainRules)
	}
	p, ok := precompiles[addr]
	return p, ok
}

// SAVM is the Sila Virtual Machine base object and provides
// the necessary tools to run a contract on the given state with
// the provided context. It should be noted that any error
// generated through any of the calls should be considered a
// revert-state-and-consume-all-gas operation, no checks on
// specific errors should ever be performed. The interpreter makes
// sure that any errors generated are to be considered faulty code.
//
// The SAVM should never be reused and is not thread safe.
type SAVM struct {
	// Context provides auxiliary blockchain related information
	Context savmtypes.BlockContext
	savmtypes.TxContext
	// IntraBlockState gives access to the underlying state
	intraBlockState *state.IntraBlockState

	// table holds the opcode specific handlers
	jt *JumpTable

	// depth is the current call stack
	depth int

	// chainConfig contains information about the current chain
	chainConfig *chain.Config
	// chain rules contains the chain rules for the current epoch
	chainRules *chain.Rules
	// virtual machine configuration options used to initialise the
	// savm.
	config Config
	// abort is used to abort the SAVM calling operations
	abort atomic.Bool
	// callGasTemp holds the gas available for the current call. This is needed because the
	// available gas is calculated in gasCall* according to the 63/64 rule and later
	// applied in opCall*.
	callGasTemp uint64
	// callNewAccountCharged records whether the in-progress CALL charged the
	// SIP-8037 NEW_ACCOUNT state gas (value transfer to a non-existent
	// account), so opCall can refill it source-based when the call fails and
	// no account ends up created. Set during the CALL gas phase, read in
	// the immediately following opCall.
	callNewAccountCharged bool
	// optional overridden set of precompiled contracts
	precompiles PrecompiledContracts

	hasher    keccak.KeccakState // Keccak256 hasher instance shared across opcodes
	hasherBuf common.Hash        // Keccak256 hasher result array shared across opcodes

	readOnly   bool   // Whether to throw on stateful modifications
	returnData []byte // Last CALL's return data for subsequent reuse

}

// NewSAVM returns a new SAVM. The returned SAVM is not thread safe and should
// only ever be used *once*.
func NewSAVM(blockCtx savmtypes.BlockContext, txCtx savmtypes.TxContext, ibs *state.IntraBlockState, chainConfig *chain.Config, vmConfig Config) *SAVM {
	if vmConfig.NoBaseFee {
		if txCtx.GasPrice.IsZero() {
			blockCtx.BaseFee = uint256.Int{}
		}
	}
	savm := &SAVM{
		Context:         blockCtx,
		TxContext:       txCtx,
		intraBlockState: ibs,
		config:          vmConfig,
		chainConfig:     chainConfig,
		chainRules:      blockCtx.Rules(chainConfig),
	}
	savm.jt = jumpTable(savm.chainRules, vmConfig)

	return savm
}

// Reset resets the SAVM with a new transaction context.Reset
// This is not threadsafe and should only be done very cautiously.
func (savm *SAVM) Reset(txCtx savmtypes.TxContext, ibs *state.IntraBlockState) {
	savm.TxContext = txCtx
	savm.intraBlockState = ibs

	// ensure the savm is reset to be used again
	savm.abort.Store(false)
}

func (savm *SAVM) ResetBetweenBlocks(blockCtx savmtypes.BlockContext, txCtx savmtypes.TxContext, ibs *state.IntraBlockState, vmConfig Config, chainRules *chain.Rules) {
	if vmConfig.NoBaseFee {
		if txCtx.GasPrice.IsZero() {
			blockCtx.BaseFee = uint256.Int{}
		}
	}
	savm.Context = blockCtx
	savm.TxContext = txCtx
	savm.intraBlockState = ibs
	savm.config = vmConfig
	savm.chainRules = chainRules

	savm.depth = 0
	savm.returnData = nil
	savm.jt = jumpTable(chainRules, vmConfig)

	// ensure the savm is reset to be used again
	savm.abort.Store(false)
}

// Cancel cancels any running SAVM operation. This may be called concurrently and
// it's safe to be called multiple times.
func (savm *SAVM) Cancel() { savm.abort.Store(true) }

// Cancelled returns true if Cancel has been called
func (savm *SAVM) Cancelled() bool { return savm.abort.Load() }

// handleFrameRevert reverts the frame's state, applies the SIP-8037 state-gas
// refill, and burns remaining regular gas on an exceptional halt (not REVERT).
//
// The frame fully reverted, so its net state-gas usage is zero: refund the
// spilled regular gas and restore the reservoir it started with. At depth 0
// there is no parent to restore to (the savm.call/savm.create depth==0 defers
// fold error semantics into gasUsed.State), but restoring gasRemaining still
// keeps the deferred deriveFrameRegularGasUsed correct.
func (savm *SAVM) handleFrameRevert(gasRemaining *mdgas.MdGas, err error, snapshot int, entryStateReservoir uint64, stateGasSpill uint64) {
	// 1. Revert state changes.
	savm.intraBlockState.RevertToSnapshot(snapshot, err)
	// 2. SIP-8037: refund spilled regular gas and restore the entry reservoir.
	if savm.chainRules.IsSilaAmsterdam {
		gasRemaining.Regular += stateGasSpill
		gasRemaining.State = entryStateReservoir
	}
	// 3. On exceptional halt (not REVERT), burn remaining regular gas.
	if err != ErrExecutionReverted {
		if savm.config.Tracer != nil && savm.config.Tracer.OnGasChange != nil {
			savm.config.Tracer.OnGasChange(gasRemaining.Regular, 0, tracing.GasChangeCallFailedExecution)
		}
		gasRemaining.Regular = 0
	}
}

// deriveFrameRegularGasUsed derives the regular-gas component of a frame's
// gasUsed from the total gas it received (inputTotal), the total left over
// at exit (gasRemainingTotal), and the frame's signed net state-gas usage.
//
// Regular = (input − leftover) − state. Computed in uint64 modular
// arithmetic: a negative stateGasUsed becomes a large uint64 via the cast,
// and subtracting it wraps mod 2^64 into the correct positive sum. Safe at
// any gas magnitude.
func deriveFrameRegularGasUsed(inputTotal, gasRemainingTotal uint64, stateGasUsed int64) uint64 {
	return inputTotal - gasRemainingTotal - uint64(stateGasUsed)
}

// CallGasTemp returns the callGasTemp for the SAVM
func (savm *SAVM) CallGasTemp() uint64 {
	return savm.callGasTemp
}

// SetCallGasTemp sets the callGasTemp for the SAVM
func (savm *SAVM) SetCallGasTemp(gas uint64) {
	savm.callGasTemp = gas
}

func isSystemCall(caller accounts.Address) bool {
	return caller == params.SystemAddress
}

// SetPrecompiles sets the precompiles for the SAVM
func (savm *SAVM) SetPrecompiles(precompiles PrecompiledContracts) {
	savm.precompiles = precompiles
}

// chargeTopLevelFrameGas applies the SIP-2780 depth-0 top-level frame charges:
// NEW_ACCOUNT state gas for an account-creating value transfer, and the
// SIP-7702 delegated-recipient cold access. Returns ErrOutOfGas if a charge
// can't be covered.
func (savm *SAVM) chargeTopLevelFrameGas(gasRemaining mdgas.MdGas, addr accounts.Address, topLevelNewAccount bool, isPrecompile bool) (mdgas.MdGas, int64, uint64, error) {
	var topLvlFrameStateGas int64
	var topLvlFrameStateGasSpill uint64
	if topLevelNewAccount {
		charged, spill, ok := useMdGas(gasRemaining, params.StateGasNewAccount, mdgas.StateGas, nil, tracing.GasChangeIgnored)
		if !ok {
			return gasRemaining, topLvlFrameStateGas, 0, ErrOutOfGas
		}
		gasRemaining = charged
		topLvlFrameStateGasSpill = spill
		topLvlFrameStateGas = int64(params.StateGasNewAccount)
	}
	if !isPrecompile {
		dd, isDelegated, err := savm.intraBlockState.GetDelegatedDesignation(addr)
		if err != nil {
			return gasRemaining, topLvlFrameStateGas, topLvlFrameStateGasSpill, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		if isDelegated {
			cold := coldAccountAccessCost(savm.chainRules)
			if gasRemaining.Regular < cold {
				return gasRemaining, topLvlFrameStateGas, topLvlFrameStateGasSpill, ErrOutOfGas
			}
			gasRemaining.Regular -= cold
			savm.intraBlockState.AddAddressToAccessList(dd)
		}
	}
	return gasRemaining, topLvlFrameStateGas, topLvlFrameStateGasSpill, nil
}

func (savm *SAVM) call(typ OpCode, caller accounts.Address, callerAddress accounts.Address, addr accounts.Address, input []byte, gas mdgas.MdGas, value uint256.Int, bailout bool) (ret []byte, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, err error) {
	if savm.abort.Load() {
		return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, nil
	}

	depth := savm.depth
	gasRemaining = gas
	inputTotal := gas.Total()
	defer func() {
		if depth == 0 && savm.chainRules.IsSilaAmsterdam && err != nil {
			gasUsed.State = 0
		}
		gasUsed.Regular = deriveFrameRegularGasUsed(inputTotal, gasRemaining.Total(), gasUsed.State)
	}()

	version := savm.intraBlockState.Version()
	if (dbg.TraceTransactionIO && !dbg.TraceInstructions) && (savm.intraBlockState.Trace() || dbg.TraceAccount(caller.Handle())) {
		fmt.Printf("%d (%d.%d) %s: %x %x\n", savm.intraBlockState.BlockNumber(), version.TxIndex, version.Incarnation, typ, addr, input)
		defer func() {
			fmt.Printf("%d (%d.%d) RETURN (%s): %x: %x, %d, %v\n", savm.intraBlockState.BlockNumber(), version.TxIndex, version.Incarnation, typ, addr, ret, gasRemaining, err)
		}()
	}

	p, isPrecompile := savm.precompile(addr)
	var code []byte
	if !isPrecompile {
		code, err = savm.intraBlockState.ResolveCode(addr)
		if err != nil {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
	}

	// Invoke tracer hooks that signal entering/exiting a call frame
	if savm.Config().Tracer != nil {
		savm.captureBegin(depth, typ, caller, addr, isPrecompile, input, gas, value, code)
		defer func(startGas mdgas.MdGas) {
			savm.captureEnd(depth, typ, startGas, gasRemaining, ret, err)
		}(gas)
	}

	// BAL: record address access even if call fails due to gas/call depth/insufficient balance
	savm.intraBlockState.MarkAddressAccess(addr, false)

	if savm.config.NoRecursion && depth > 0 {
		return nil, gasRemaining, mdgas.MdGasUsage{}, nil
	}
	// Fail if we're trying to execute above the call depth limit
	if depth > int(params.CallCreateDepth) {
		return nil, gasRemaining, mdgas.MdGasUsage{}, ErrDepth
	}
	syscall := isSystemCall(caller)

	if typ == CALL || typ == CALLCODE {
		// Fail if we're trying to transfer more than the available balance.
		// Skip the check for zero-value calls, matching geth's short-circuit.
		if !value.IsZero() {
			canTransfer, err := savm.Context.CanTransfer(savm.intraBlockState, caller, value)
			if err != nil {
				return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, err
			}
			if !canTransfer && !bailout {
				return nil, gasRemaining, mdgas.MdGasUsage{}, ErrInsufficientBalance
			}
		}
	}

	snapshot := savm.intraBlockState.PushSnapshot()
	defer savm.intraBlockState.PopSnapshot(snapshot)

	// SIP-2780 top-level frame charge for value transfers that create new account state.
	var topLevelNewAccount bool
	if depth == 0 && savm.chainRules.IsSilaAmsterdam && typ == CALL && !value.IsZero() {
		empty, err := savm.intraBlockState.Empty(addr)
		if err != nil {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		topLevelNewAccount = empty
	}

	if typ == CALL {
		exist, err := savm.intraBlockState.Exist(addr)
		if err != nil {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		if !exist {
			// Under SIP-161, a zero-value CALL to a non-existent
			// non-precompile account short-circuits as a no-op instead of
			// creating the account. This also preserves the SIP-4788
			// beacon-root syscall's "no-op when not deployed" semantics at
			// the fork-transition block, before the contract is deployed.
			if !isPrecompile && savm.chainRules.IsSIP161Enabled() && value.IsZero() {
				return nil, gasRemaining, mdgas.MdGasUsage{}, nil
			}
			savm.intraBlockState.CreateAccount(addr, false)
		}
		// System calls use TouchAccount instead of Transfer to avoid
		// spurious balance reads on the caller that would pollute the
		// Block Access List (SIP-7928). The touch is still needed so
		// AuRa/Gnosis keeps the empty system account in the PMT.
		if syscall && value.IsZero() {
			if err := savm.intraBlockState.TouchAccount(caller); err != nil {
				return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
			}
		} else {
			// Normal (non-syscall) calls always go through Transfer —
			// this handles both value movement and the zero-balance touch
			// required for state clearing.
			if err := savm.Context.Transfer(savm.intraBlockState, caller, addr, value, bailout, savm.chainRules); err != nil {
				return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
			}
		}
	} else if typ == STATICCALL {
		// Trigger a touch on the callee so SIP-161 state clearing applies to
		// empty accounts (matters on test networks; on SilaMainnet all empties are
		// gone by Byzantium). Use TouchAccount rather than AddBalance(0): the
		// latter has a serial-mode shortcut for the RIPEMD-160 precompile
		// (special-snowflake balance-increase path) that bypasses
		// GetOrNewStateObject. Without loading the account the FinalizeTx
		// "exists in dirties but not stateObjects → skip" branch fires and
		// the touch never reaches state-clearing — diverging from
		// CALL's behavior, which loads the account via Exist() before the
		// zero-value Transfer. Affects sila/tests RevertPrecompiledTouch_d3.
		if err := savm.intraBlockState.TouchAccount(addr); err != nil {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
	}

	var topLvlFrameStateGas int64
	var topLvlFrameStateGasSpill uint64
	if depth == 0 && savm.chainRules.IsSilaAmsterdam && typ == CALL && err == nil {
		gasRemaining, topLvlFrameStateGas, topLvlFrameStateGasSpill, err = savm.chargeTopLevelFrameGas(gasRemaining, addr, topLevelNewAccount, isPrecompile)
		if err != nil && !errors.Is(err, ErrOutOfGas) {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, err
		}
	}

	// It is allowed to call precompiles, even via delegatecall
	if err != nil {
		// A top-level frame charge above ran out of gas; skip execution and
		// fall through to the revert handling below.
	} else if isPrecompile {
		ret, gasRemaining.Regular, err = RunPrecompiledContract(p, input, gasRemaining.Regular, savm.Config().Tracer)
	} else if len(code) == 0 {
		// If the account has no code, we can abort here
		// The depth-check is already done, and precompiles handled above
		ret, err = nil, nil // gas is unchanged
	} else {
		// Initialise a new contract and set the code that is to be used by the SAVM.
		// The contract is a scoped environment for this execution context only.
		var codeHash accounts.CodeHash
		codeHash, err = savm.intraBlockState.ResolveCodeHash(addr)
		if err != nil {
			return nil, mdgas.MdGas{}, mdgas.MdGasUsage{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		var contract Contract
		if typ == CALLCODE {
			contract = Contract{
				caller:   caller,
				addr:     caller,
				value:    value,
				Code:     code,
				CodeHash: codeHash,
			}
		} else if typ == DELEGATECALL {
			contract = Contract{
				caller:   callerAddress,
				addr:     caller,
				value:    value,
				Code:     code,
				CodeHash: codeHash,
			}
		} else {
			contract = Contract{
				caller:   caller,
				addr:     addr,
				value:    value,
				Code:     code,
				CodeHash: codeHash,
			}
		}
		readOnly := false
		if typ == STATICCALL {
			readOnly = true
		}
		ret, gasRemaining, gasUsed, err = savm.Run(contract, gasRemaining, input, readOnly)
	}
	gasUsed.State += topLvlFrameStateGas
	gasUsed.StateSpill += topLvlFrameStateGasSpill
	// When an error was returned by the SAVM or when setting the creation code
	// above we revert to the snapshot and consume any gas remaining. Additionally
	// when we're in Homestead this also counts for code storage gas errors.
	if err != nil || savm.config.RestoreState {
		savm.handleFrameRevert(&gasRemaining, err, snapshot, gas.State, gasUsed.StateSpill)
	}

	return ret, gasRemaining, gasUsed, err
}

// Call executes the contract associated with the addr with the given input as
// parameters. It also handles any necessary value transfer required and takes
// the necessary steps to create accounts and reverses the state in case of an
// execution error or failed value transfer.
func (savm *SAVM) Call(caller accounts.Address, addr accounts.Address, input []byte, gas mdgas.MdGas, value uint256.Int, bailout bool) (ret []byte, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, err error) {
	return savm.call(CALL, caller, caller, addr, input, gas, value, bailout)
}

// CallCode executes the contract associated with the addr with the given input
// as parameters. It also handles any necessary value transfer required and takes
// the necessary steps to create accounts and reverses the state in case of an
// execution error or failed value transfer.
//
// CallCode differs from Call in the sense that it executes the given address'
// code with the caller as context.
func (savm *SAVM) CallCode(caller accounts.Address, addr accounts.Address, input []byte, gas mdgas.MdGas, value uint256.Int) (ret []byte, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, err error) {
	return savm.call(CALLCODE, caller, caller, addr, input, gas, value, false)
}

// DelegateCall executes the contract associated with the addr with the given input
// as parameters. It reverses the state in case of an execution error.
//
// DelegateCall differs from CallCode in the sense that it executes the given address'
// code with the caller as context and the caller is set to the caller of the caller.
func (savm *SAVM) DelegateCall(caller accounts.Address, callerAddress accounts.Address, addr accounts.Address, input []byte, value uint256.Int, gas mdgas.MdGas) (ret []byte, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, err error) {
	return savm.call(DELEGATECALL, caller, callerAddress, addr, input, gas, value, false)
}

// StaticCall executes the contract associated with the addr with the given input
// as parameters while disallowing any modifications to the state during the call.
// Opcodes that attempt to perform such modifications will result in exceptions
// instead of performing the modifications.
func (savm *SAVM) StaticCall(caller accounts.Address, addr accounts.Address, input []byte, gas mdgas.MdGas) (ret []byte, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, err error) {
	return savm.call(STATICCALL, caller, caller, addr, input, gas, uint256.Int{}, false)
}

type codeAndHash struct {
	code []byte
	hash accounts.CodeHash
}

func NewCodeAndHash(code []byte) *codeAndHash {
	return &codeAndHash{code: code}
}

func (c *codeAndHash) Hash() accounts.CodeHash {
	if c.hash.IsZero() {
		c.hash = accounts.InternCodeHash(crypto.HashData(c.code))
	}
	return c.hash
}

func (savm *SAVM) OverlayCreate(caller accounts.Address, codeAndHash *codeAndHash, gas mdgas.MdGas, value uint256.Int, address accounts.Address, typ OpCode, incrementNonce bool) ([]byte, accounts.Address, mdgas.MdGas, mdgas.MdGasUsage, error) {
	ret, addr, gasRemaining, gasUsed, _, err := savm.create(caller, codeAndHash, gas, value, address, typ, incrementNonce, false)
	return ret, addr, gasRemaining, gasUsed, err
}

// create creates a new contract using code as deployment code.
func (savm *SAVM) create(caller accounts.Address, codeAndHash *codeAndHash, gas mdgas.MdGas, value uint256.Int, address accounts.Address, typ OpCode, incrementNonce bool, bailout bool) (ret []byte, createAddress accounts.Address, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, wasBalanceOnly bool, err error) {
	gasRemaining = gas

	if dbg.TraceTransactionIO && (savm.intraBlockState.Trace() || dbg.TraceAccount(caller.Handle())) {
		defer func() {
			version := savm.intraBlockState.Version()
			if err != nil {
				fmt.Printf("%d (%d.%d) Create Contract: %x, err=%s\n", savm.intraBlockState.BlockNumber(), version.TxIndex, version.Incarnation, createAddress, err)
			} else {
				fmt.Printf("%d (%d.%d) Create Contract: %x, gas=%d\n", savm.intraBlockState.BlockNumber(), version.TxIndex, version.Incarnation, createAddress, gasRemaining)
			}
		}()
	}

	depth := savm.depth
	inputTotal := gas.Total()
	defer func() {
		if depth == 0 && savm.chainRules.IsSilaAmsterdam && err != nil {
			gasUsed.State = 0
		}
		gasUsed.Regular = deriveFrameRegularGasUsed(inputTotal, gasRemaining.Total(), gasUsed.State)
		// depth-0 create refills the intrinsic NEW_ACCOUNT (nothing created on error, no new leaf when account existed with balance only populated)
		if depth == 0 && savm.chainRules.IsSilaAmsterdam {
			if err != nil {
				gasUsed.State = -int64(params.StateGasNewAccount)
			} else if wasBalanceOnly {
				gasUsed.State -= int64(params.StateGasNewAccount)
			}
		}
	}()

	if savm.Config().Tracer != nil {
		savm.captureBegin(depth, typ, caller, address, false, codeAndHash.code, gas, value, nil)
		defer func(startGas mdgas.MdGas) {
			savm.captureEnd(depth, typ, startGas, gasRemaining, ret, err)
		}(gas)
	}

	// Depth check execution. Fail if we're trying to execute above the
	// limit.
	if depth > int(params.CallCreateDepth) {
		err = ErrDepth
		return nil, accounts.NilAddress, gasRemaining, mdgas.MdGasUsage{}, false, err
	}
	canTransfer, err := savm.Context.CanTransfer(savm.intraBlockState, caller, value)
	if err != nil {
		return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, err
	}
	if !canTransfer {
		if !bailout {
			err = ErrInsufficientBalance
			return nil, accounts.NilAddress, gasRemaining, mdgas.MdGasUsage{}, false, err
		}
	}
	if incrementNonce {
		nonce, err := savm.intraBlockState.GetNonce(caller)
		if err != nil {
			return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		if nonce+1 < nonce {
			err = ErrNonceUintOverflow
			return nil, accounts.NilAddress, gasRemaining, mdgas.MdGasUsage{}, false, err
		}
		savm.intraBlockState.SetNonce(caller, nonce+1, tracing.NonceChangeContractCreator)
	}
	// We add this to the access list _before_ taking a snapshot. Even if the creation fails,
	// the access-list change should not be rolled back
	if savm.chainRules.IsBerlin {
		savm.intraBlockState.AddAddressToAccessList(address)
	}
	// BAL: record target address even on failed CREATE/CREATE2 calls
	savm.intraBlockState.MarkAddressAccess(address, false)

	// Ensure there's no existing contract already at the designated address.
	// Use GetCodeHash (not ResolveCodeHash) so that an SIP-7702 delegation
	// designator (0xef0100...) is seen as non-empty code, triggering a collision.
	// This matches geth's behavior: CREATE/CREATE2 must not overwrite a
	// delegated account even if the delegation target is empty.
	contractHash, err := savm.intraBlockState.GetCodeHash(address)
	if err != nil {
		return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
	}
	nonce, err := savm.intraBlockState.GetNonce(address)
	if err != nil {
		return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
	}
	hasStorage, err := savm.intraBlockState.HasStorage(address)
	if err != nil {
		return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
	}
	if nonce != 0 || !contractHash.IsEmpty() || hasStorage {
		err = ErrContractAddressCollision
		if savm.config.Tracer != nil && savm.config.Tracer.OnGasChange != nil {
			savm.Config().Tracer.OnGasChange(gasRemaining.Regular, 0, tracing.GasChangeCallFailedExecution)
		}
		// Preserve State so the parent's reservoir is restored by restoreChildGas.
		return nil, accounts.NilAddress, mdgas.MdGas{State: gasRemaining.State}, mdgas.MdGasUsage{}, false, err
	}
	if savm.chainRules.IsSilaAmsterdam {
		// SIP-8037 check if deployable target was already created (e.g. balance only leaf)
		// at this point !Empty is true only if balance > 0
		empty, err := savm.intraBlockState.Empty(address)
		if err != nil {
			return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
		}
		wasBalanceOnly = !empty
	}
	// Create a new account on the state
	snapshot := savm.intraBlockState.PushSnapshot()
	defer savm.intraBlockState.PopSnapshot(snapshot)

	savm.intraBlockState.CreateAccount(address, true)
	if savm.chainRules.IsSIP161Enabled() {
		savm.intraBlockState.SetNonce(address, 1, tracing.NonceChangeNewContract)
	}
	if err := savm.Context.Transfer(savm.intraBlockState, caller, address, value, bailout, savm.chainRules); err != nil {
		return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
	}

	// Initialise a new contract and set the code that is to be used by the SAVM.
	// The contract is a scoped environment for this execution context only.
	contract := Contract{
		caller:   caller,
		addr:     address,
		value:    value,
		Code:     codeAndHash.code,
		CodeHash: codeAndHash.hash,
	}

	if savm.config.NoRecursion && depth > 0 {
		return nil, address, gasRemaining, mdgas.MdGasUsage{}, wasBalanceOnly, nil
	}

	ret, gasRemaining, gasUsed, err = savm.Run(contract, gas, nil, false)

	// SIP-170: Contract code size limit
	if err == nil {
		err = CheckMaxCodeSize(len(ret), savm.chainRules)
	}
	// Reject code starting with 0xEF if SIP-3541 is enabled.
	if err == nil && savm.chainRules.IsLondon && len(ret) >= 1 && ret[0] == 0xEF {
		err = ErrInvalidCode
	}
	// If the contract creation ran successfully and no errors were returned,
	// calculate the gas required to store the code. If the code could not
	// be stored due to not enough gas, set an error when we're in Homestead and let it be handled
	// by the error checking condition below.
	if err == nil {
		// SIP-8037: GAS_CODE_DEPOSIT = cpsb/byte (state) + 6*ceil(len/32) (regular)
		// Pre-SilaAmsterdam: GAS_CODE_DEPOSIT = 200/byte (regular only)
		preDepositGas := gasRemaining

		// Charge state gas (SilaAmsterdam only).
		stateGasOk := true
		var stateGas, depositStateSpill uint64
		if savm.chainRules.IsSilaAmsterdam {
			stateGas = uint64(len(ret)) * params.CostPerStateByte
			gasRemaining, depositStateSpill, stateGasOk = useMdGas(gasRemaining, stateGas, mdgas.StateGas, savm.Config().Tracer, tracing.GasChangeCallCodeStorage)
		}

		// Charge regular gas.
		var regularGasOk bool
		if stateGasOk {
			var regularGas uint64
			if savm.chainRules.IsSilaAmsterdam {
				// SIP-8037 "Contract deployment cost calculation", success path:
				// HASH_COST(L) = 6*ceil(L/32); the state component (cpsb*L) is charged above.
				regularGas = params.Keccak256WordGas * ToWordSize(uint64(len(ret)))
			} else {
				regularGas = uint64(len(ret)) * params.CreateDataGas
			}
			gasRemaining, _, regularGasOk = useMdGas(gasRemaining, regularGas, mdgas.RegularGas, savm.Config().Tracer, tracing.GasChangeCallCodeStorage)
		}

		if stateGasOk && regularGasOk {
			savm.intraBlockState.SetCode(address, ret, tracing.CodeChangeContractCreation)
			// SIP-8037: post-Run code-deposit state charge counts toward this
			// frame's state-gas usage; its spilled portion propagates so an
			// ancestor revert refills it from the right pool.
			gasUsed.State += int64(stateGas)
			gasUsed.StateSpill += depositStateSpill
		} else {
			if savm.chainRules.IsSilaAmsterdam {
				// Code deposit failed: per SIP-8037 the failure cost is
				// GAS_CREATE + initcode_execution_cost only; code deposit
				// gas (both state and regular) is excluded.
				gasRemaining = preDepositGas
			}
			// If we run out of gas, we do not store the code: the returned code must be empty.
			ret = []byte{}
			if savm.chainRules.IsHomestead {
				err = ErrCodeStoreOutOfGas
			}
		}
	}

	// When an error was returned by the SAVM or when setting the creation code
	// above, we revert to the snapshot and consume any gas remaining. Additionally,
	// when we're in Homestead, this also counts for code storage gas errors.
	if err != nil && (savm.chainRules.IsHomestead || err != ErrCodeStoreOutOfGas) {
		savm.handleFrameRevert(&gasRemaining, err, snapshot, gas.State, gasUsed.StateSpill)
	}

	return ret, address, gasRemaining, gasUsed, wasBalanceOnly, err
}

// Create creates a new contract using code as deployment code.
// If salt is non-nil, CREATE2 addressing is used (keccak256(0xff ++ msg.sender ++ salt ++ keccak256(init_code))[12:]);
// otherwise the usual sender-and-nonce-hash is used (CREATE).
// DESCRIBED: docs/programmers_guide/guide.md#nonce
func (savm *SAVM) Create(caller accounts.Address, code []byte, gas mdgas.MdGas, endowment uint256.Int, salt *uint256.Int, bailout bool) (ret []byte, contractAddr accounts.Address, gasRemaining mdgas.MdGas, gasUsed mdgas.MdGasUsage, wasBalanceOnly bool, err error) {
	ch := &codeAndHash{code: code}
	op := CREATE
	if salt != nil {
		op = CREATE2
		contractAddr = accounts.InternAddress(types.CreateAddress2(caller.Value(), salt.Bytes32(), ch.Hash()))
	} else {
		var nonce uint64
		nonce, err = savm.intraBlockState.GetNonce(caller)
		if err != nil {
			return nil, accounts.NilAddress, mdgas.MdGas{}, mdgas.MdGasUsage{}, false, err
		}
		contractAddr = accounts.InternAddress(types.CreateAddress(caller.Value(), nonce))
	}
	return savm.create(caller, ch, gas, endowment, contractAddr, op, true /* incrementNonce */, bailout)
}

// SysCreate is a special (system) contract creation methods for genesis constructors.
// Unlike the normal Create & Create2, it doesn't increment caller's nonce.
func (savm *SAVM) SysCreate(caller accounts.Address, code []byte, gas mdgas.MdGas, endowment uint256.Int, contractAddr accounts.Address) (ret []byte, gasRemaining mdgas.MdGas, err error) {
	ret, _, gasRemaining, _, _, err = savm.create(caller, &codeAndHash{code: code}, gas, endowment, contractAddr, CREATE, false /* incrementNonce */, false)
	return
}

// Config returns the environment's chain configuration
func (savm *SAVM) Config() Config {
	return savm.config
}

// ChainConfig returns the environment's chain configuration
func (savm *SAVM) ChainConfig() *chain.Config {
	return savm.chainConfig
}

// ChainRules returns the environment's chain rules
func (savm *SAVM) ChainRules() *chain.Rules {
	return savm.chainRules
}

// IntraBlockState returns the SAVM's IntraBlockState
func (savm *SAVM) IntraBlockState() *state.IntraBlockState {
	return savm.intraBlockState
}

// GetVMContext provides context about the block being executed as well as state
// to the tracers.
func (savm *SAVM) GetVMContext() *tracing.VMContext {
	return &tracing.VMContext{
		Coinbase:        savm.Context.Coinbase,
		BlockNumber:     savm.Context.BlockNumber,
		Time:            savm.Context.Time,
		Random:          savm.Context.PrevRanDao,
		GasPrice:        savm.TxContext.GasPrice,
		ChainConfig:     savm.ChainConfig(),
		IntraBlockState: savm.IntraBlockState(),
		TxHash:          savm.TxHash,
	}
}

func (savm *SAVM) captureBegin(depth int, typ OpCode, from accounts.Address, to accounts.Address, precompile bool, input []byte, startGas mdgas.MdGas, value uint256.Int, code []byte) {
	tracer := savm.Config().Tracer

	if tracer.OnEnter != nil {
		tracer.OnEnter(depth, byte(typ), from, to, precompile, input, startGas.Regular, value, code)
	}
	if tracer.OnGasChange != nil {
		tracer.OnGasChange(0, startGas.Regular, tracing.GasChangeCallInitialBalance)
	}
}

func (savm *SAVM) captureEnd(depth int, typ OpCode, startGas mdgas.MdGas, leftOverGas mdgas.MdGas, ret []byte, err error) {
	tracer := savm.Config().Tracer

	if leftOverGas.Regular != 0 && tracer.OnGasChange != nil {
		tracer.OnGasChange(leftOverGas.Regular, 0, tracing.GasChangeCallLeftOverReturned)
	}

	var reverted bool
	if err != nil {
		reverted = true
	}
	if !savm.chainRules.IsHomestead && errors.Is(err, ErrCodeStoreOutOfGas) {
		reverted = false
	}

	if tracer.OnExit != nil {
		tracer.OnExit(depth, ret, startGas.Regular-leftOverGas.Regular, VMErrorFromErr(err), reverted)
	}
}
