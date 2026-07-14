// Copyright 2020 The go-sila Authors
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

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common/dbg"
	"github.com/sila-chain/sila-erigon/common/math"
	"github.com/sila-chain/sila-erigon/execution/protocol/mdgas"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
	"github.com/sila-chain/sila-erigon/execution/tracing"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
)

func makeGasSStoreFunc(clearingRefund uint64) gasFunc {
	return func(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
		rules := savm.chainRules
		if savm.readOnly {
			return mdgas.MdGas{}, ErrWriteProtection
		}
		// If we fail the minimum gas availability invariant, fail (0)
		if scopeGas.Regular <= params.SstoreSentryGasSIP2200 {
			return mdgas.MdGas{}, errors.New("not enough gas for reentrancy sentry")
		}
		var coldAccess, writeCreate, writeExisting, clearRefund, stateCreate uint64
		if rules.IsSilaAmsterdam {
			coldAccess = params.ColdStorageAccessCostSIP8038
			writeCreate = params.StorageWriteCostSIP8038
			writeExisting = params.StorageWriteCostSIP8038
			clearRefund = params.SstoreClearsScheduleRefundSIP8038
			stateCreate = params.StateGasPerStorageSet
		} else {
			coldAccess = params.SstoreColdAccessSIP2929
			writeCreate = params.SstoreWriteCreateSIP2929
			writeExisting = params.SstoreWriteExistingSIP2929
			clearRefund = clearingRefund
			stateCreate = 0
		}

		slot := callContext.peekStorageKey()
		access := params.WarmStorageReadCostSIP2929
		if _, slotMod := savm.IntraBlockState().AddSlotToAccessList(callContext.Address(), slot); slotMod {
			access = coldAccess
			if callContext.gas < access {
				return mdgas.MdGas{}, ErrOutOfGas
			}
		}
		var value uint256.Int
		value.Set(callContext.Stack.Back(1))
		current, _ := savm.IntraBlockState().GetState(callContext.Address(), slot)

		if current.Eq(&value) { // noop (1)
			return mdgas.MdGas{Regular: access}, nil
		}
		original, _ := savm.IntraBlockState().GetCommittedState(callContext.Address(), slot)
		if original.Eq(&current) {
			if original.IsZero() { // create slot (2.1.1)
				return mdgas.MdGas{Regular: access + writeCreate, State: stateCreate}, nil
			}
			if value.IsZero() { // delete slot (2.1.2b)
				savm.IntraBlockState().AddRefund(clearRefund)
			}
			return mdgas.MdGas{Regular: access + writeExisting}, nil // write existing slot (2.1.2)
		}
		if !original.IsZero() {
			if current.IsZero() { // recreate slot (2.2.1.1)
				savm.IntraBlockState().SubRefund(clearRefund)
			} else if value.IsZero() { // delete slot (2.2.1.2)
				savm.IntraBlockState().AddRefund(clearRefund)
			}
		}
		if original.Eq(&value) {
			if original.IsZero() { // reset to original inexistent slot (2.2.2.1)
				savm.IntraBlockState().AddRefund(writeCreate)
				if stateCreate > 0 {
					callContext.refillStateGas(stateCreate)
				}
			} else { // reset to original existing slot (2.2.2.2)
				savm.IntraBlockState().AddRefund(writeExisting)
			}
		}
		return mdgas.MdGas{Regular: access}, nil // dirty update (2.2)
	}
}

// gasSLoadSIP2929 calculates dynamic gas for SLOAD according to SIP-2929
// For SLOAD, if the (address, storage_key) pair (where address is the address of the contract
// whose storage is being read) is not yet in accessed_storage_keys,
// charge 2100 gas and add the pair to accessed_storage_keys.
// If the pair is already in accessed_storage_keys, charge 100 gas.
func gasSLoadSIP2929(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
	// If the caller cannot afford the cost, this change will be rolled back
	// If he does afford it, we can skip checking the same thing later on, during execution
	if _, slotMod := savm.IntraBlockState().AddSlotToAccessList(callContext.Address(), callContext.peekStorageKey()); slotMod {
		return mdgas.MdGas{Regular: coldStorageAccessCost(savm.chainRules)}, nil
	}
	return mdgas.MdGas{Regular: params.WarmStorageReadCostSIP2929}, nil
}

// gasExtCodeCopySIP2929 implements extcodecopy according to SIP-2929
// SIP spec:
// > If the target is not in accessed_addresses,
// > charge COLD_ACCOUNT_ACCESS_COST gas, and add the address to accessed_addresses.
// > Otherwise, charge WARM_STORAGE_READ_COST gas.
func gasExtCodeCopySIP2929(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
	// memory expansion first (dynamic part of pre-2929 implementation)
	gas, err := gasExtCodeCopy(savm, callContext, scopeGas, memorySize)
	if err != nil {
		return mdgas.MdGas{}, err
	}
	addr := callContext.peekAddress()
	// Check slot presence in the access list
	if savm.IntraBlockState().AddAddressToAccessList(addr) {
		var overflow bool
		// We charge (cold-warm), since 'warm' is already charged as constantGas
		if gas.Regular, overflow = math.SafeAdd(gas.Regular, coldAccountAccessCost(savm.chainRules)-params.WarmStorageReadCostSIP2929); overflow {
			return mdgas.MdGas{}, ErrGasUintOverflow
		}
		return gas, nil
	}
	return gas, nil
}

// gasSip2929AccountCheck checks whether the first stack item (as address) is present in the access list.
// If it is, this method returns '0', otherwise 'cold-warm' gas, presuming that the opcode using it
// is also using 'warm' as constant factor.
// This method is used by:
// - extcodehash,
// - extcodesize,
// - (ext) balance
func gasSip2929AccountCheck(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
	addr := callContext.peekAddress()
	// If the caller cannot afford the cost, this change will be rolled back
	if savm.IntraBlockState().AddAddressToAccessList(addr) {
		// The warm storage read cost is already charged as constantGas
		return mdgas.MdGas{Regular: coldAccountAccessCost(savm.chainRules) - params.WarmStorageReadCostSIP2929}, nil
	}
	return mdgas.MdGas{}, nil
}

func makeCallVariantGasCallSIP2929(oldCalculator gasFunc) gasFunc {
	return func(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
		addr := accounts.InternAddress(callContext.Stack.Back(1).Bytes20())
		// The WarmStorageReadCostSIP2929 (100) is already deducted in the form of a constant cost, so
		// the cost to charge for cold access, if any, is Cold - Warm
		coldCost := params.ColdAccountAccessCostSIP2929 - params.WarmStorageReadCostSIP2929
		warmAccess := savm.IntraBlockState().AddressInAccessList(addr)
		if !warmAccess {
			// Charge the remaining difference here already, to correctly calculate available
			// gas for call
			if _, ok := useGas(scopeGas.Regular, coldCost, savm.Config().Tracer, tracing.GasChangeCallStorageColdAccess); !ok {
				return mdgas.MdGas{}, ErrOutOfGas
			}
			savm.IntraBlockState().AddAddressToAccessList(addr)
			scopeGas.Regular -= coldCost
		}

		// Now call the old calculator, which takes into account
		// - create new account
		// - transfer value
		// - memory expansion
		// - 63/64ths rule
		gas, err := oldCalculator(savm, callContext, scopeGas, memorySize)
		if warmAccess || err != nil {
			return gas, err
		}
		// In case of a cold access, we temporarily add the cold charge back, and also
		// add it to the returned gas. By adding it to the return, it will be charged
		// outside of this function, as part of the dynamic gas, and that will make it
		// also become correctly reported to tracers.
		gas.Regular += coldCost
		return gas, nil
	}
}

var (
	gasCallSIP2929         = makeCallVariantGasCallSIP2929(gasCall)
	gasDelegateCallSIP2929 = makeCallVariantGasCallSIP2929(gasDelegateCall)
	gasStaticCallSIP2929   = makeCallVariantGasCallSIP2929(gasStaticCall)
	gasCallCodeSIP2929     = makeCallVariantGasCallSIP2929(gasCallCode)
	gasSelfdestructSIP2929 = makeSelfdestructGasFn(true)
	// gasSelfdestructSIP3529 implements the changes in SIP-2539 (no refunds)
	gasSelfdestructSIP3529 = makeSelfdestructGasFn(false)

	// gasSStoreSIP2929 implements gas cost for SSTORE according to SIP-2929
	//
	// When calling SSTORE, check if the (address, storage_key) pair is in accessed_storage_keys.
	// If it is not, charge an additional COLD_SLOAD_COST gas, and add the pair to accessed_storage_keys.
	// Additionally, modify the parameters defined in SIP 2200 as follows:
	//
	// Parameter 	Old value 	New value
	// SLOAD_GAS 	800 	= WARM_STORAGE_READ_COST
	// SSTORE_RESET_GAS 	5000 	5000 - COLD_SLOAD_COST
	//
	//The other parameters defined in SIP 2200 are unchanged.
	// see gasSStoreSIP2200(...) in core/vm/gas_table.go for more info about how SIP 2200 is specified
	gasSStoreSIP2929 = makeGasSStoreFunc(params.SstoreClearsScheduleRefundSIP2200)

	// gasSStoreSIP2539 implements gas cost for SSTORE according to EPI-2539
	// Replace `SSTORE_CLEARS_SCHEDULE` with `SSTORE_RESET_GAS + ACCESS_LIST_STORAGE_KEY_COST` (4,800)
	gasSStoreSIP3529 = makeGasSStoreFunc(params.SstoreClearsScheduleRefundSIP3529)
)

// makeSelfdestructGasFn can create the selfdestruct dynamic gas function for SIP-2929 and SIP-2539
func makeSelfdestructGasFn(refundsEnabled bool) gasFunc {
	gasFunc := func(savm *SAVM, callContext *CallContext, scopeGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
		var (
			gas     mdgas.MdGas
			address = callContext.peekAddress()
		)
		if savm.readOnly {
			return mdgas.MdGas{}, ErrWriteProtection
		}
		// If the caller cannot afford the cost, this change will be rolled back
		if !savm.IntraBlockState().AddressInAccessList(address) {
			gas.Regular = coldAccountAccessCost(savm.chainRules)
			if _, ok := useGas(scopeGas.Regular, gas.Regular, savm.Config().Tracer, tracing.GasChangeCallStorageColdAccess); !ok {
				return mdgas.MdGas{}, ErrOutOfGas
			}
			savm.IntraBlockState().AddAddressToAccessList(address)
		}

		// if empty and transfers value
		empty, err := savm.IntraBlockState().Empty(address)
		if err != nil {
			return mdgas.MdGas{}, err
		}
		balance, err := savm.IntraBlockState().GetBalance(callContext.Address())
		if err != nil {
			return mdgas.MdGas{}, err
		}
		// Per SIP-7928, SELFDESTRUCT is a state access on the beneficiary
		// independently of any value transfer, so record it unconditionally.
		savm.IntraBlockState().MarkAddressAccess(address, false)
		if empty && !balance.IsZero() {
			if savm.chainRules.IsSilaAmsterdam {
				gas.Regular += params.AccountWriteCostSIP8038
				gas.State = params.StateGasNewAccount
			} else {
				gas.Regular += params.CreateBySelfdestructGas
			}
		}

		hasSelfdestructed, err := savm.IntraBlockState().HasSelfdestructed(callContext.Address())
		if err != nil {
			return mdgas.MdGas{}, err
		}
		if refundsEnabled && !hasSelfdestructed {
			savm.IntraBlockState().AddRefund(params.SelfdestructRefundGas)
		}
		return gas, nil
	}
	return gasFunc
}

var (
	gasCallSIP7702         = makeCallVariantGasCallSIP7702(statelessGasCall, statefulGasCall, true)
	gasDelegateCallSIP7702 = makeCallVariantGasCallSIP7702(statelessGasDelegateCall, statefulGasDelegateCall, false)
	gasStaticCallSIP7702   = makeCallVariantGasCallSIP7702(statelessGasStaticCall, statefulGasStaticCall, false)
	gasCallCodeSIP7702     = makeCallVariantGasCallSIP7702(statelessGasCallCode, statefulGasCallCode, false)
)

func makeCallVariantGasCallSIP7702(statelessCalculator statelessGasFunc, statefulCalculator statefulGasFunc, rejectStaticValueTransfer bool) gasFunc {
	return func(savm *SAVM, callContext *CallContext, availableGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
		// In static mode, CALL with value must fail before SIP-7702 can warm
		// the target or delegated address.
		if rejectStaticValueTransfer && savm.readOnly && !callContext.Stack.Back(2).IsZero() {
			return mdgas.MdGas{}, ErrWriteProtection
		}
		addr := accounts.InternAddress(callContext.Stack.Back(1).Bytes20())
		coldAccountAccess := coldAccountAccessCost(savm.ChainRules())
		// Check slot presence in the access list
		var gas mdgas.MdGas
		var accessGas uint64
		if !savm.intraBlockState.AddressInAccessList(addr) {
			// The WarmStorageReadCostSIP2929 (100) is already deducted in the form of a constant cost, so
			// the cost to charge for cold access, if any, is Cold - Warm
			accessGas = coldAccountAccess - params.WarmStorageReadCostSIP2929
			// Charge the remaining difference here already, to correctly calculate available
			// gas for call
			if availableGas.Regular < accessGas {
				return mdgas.MdGas{}, ErrOutOfGas
			}

			savm.intraBlockState.AddAddressToAccessList(addr)
		}

		// Call the old calculator, which takes into account
		// - create new account
		// - transfer value
		// - memory expansion
		statelessBaseGas, transfersValue, err := statelessCalculator(savm, callContext, availableGas, memorySize, false)
		if err != nil {
			return mdgas.MdGas{}, err
		}
		if statelessGas, overflow := math.SafeAdd(statelessBaseGas.Regular, accessGas); overflow {
			return mdgas.MdGas{}, ErrGasUintOverflow
		} else if availableGas.Regular < statelessGas {
			return mdgas.MdGas{}, ErrOutOfGas
		}

		statefulBaseGas, err := statefulCalculator(savm, callContext, statelessBaseGas, mdgas.MdGas{Regular: availableGas.Regular - accessGas}, transfersValue)
		if err != nil {
			return mdgas.MdGas{}, err
		}

		// SIP-8037: Match the reference execution spec charge order:
		//   regular base gas → state gas → 63/64 rule.
		//
		// Temporarily deduct the regular base from callContext so that the
		// state gas charge (which may spill into gas_left) sees the correct
		// reduced balance.  After computing the 63/64 rule we restore the
		// base so the interpreter can deduct (and trace) the full amount.
		regularBase := accessGas + statefulBaseGas.Regular
		if callContext.gas < regularBase {
			return mdgas.MdGas{}, ErrOutOfGas
		}
		callContext.gas -= regularBase // temporary

		if statefulBaseGas.State > 0 {
			ok := callContext.useMdGas(statefulBaseGas.State, mdgas.StateGas, nil, tracing.GasChangeIgnored)
			if !ok {
				callContext.gas += regularBase // restore before error
				return mdgas.MdGas{}, ErrOutOfGas
			}
		}

		// Check if code is a delegation and if so, charge for resolution.
		dd, ok, err := savm.intraBlockState.GetDelegatedDesignation(addr)
		if err != nil {
			return mdgas.MdGas{}, err
		}

		var delegationGas uint64
		if ok {
			if !savm.intraBlockState.AddressInAccessList(dd) {
				delegationGas = coldAccountAccess
			} else {
				delegationGas = params.WarmStorageReadCostSIP2929
			}
			_, err := savm.intraBlockState.GetCode(addr)
			if err != nil {
				return mdgas.MdGas{}, err
			}
			if callContext.gas < delegationGas {
				callContext.gas += regularBase
				return mdgas.MdGas{}, ErrOutOfGas
			}
			callContext.gas -= delegationGas // temporary
			savm.intraBlockState.AddAddressToAccessList(dd)
		}

		availableGas = callContext.Gas()
		// 63/64ths rule with the reduced gas (after base + state + delegation).
		callGas, err := calcCallGas(savm, callContext, availableGas.Regular, 0)
		if err != nil {
			return mdgas.MdGas{}, err
		}

		// Restore the temporarily deducted base + delegation so the
		// interpreter deducts (and traces) the full dynamic cost.
		callContext.gas += regularBase + delegationGas

		if dbg.TraceDynamicGas && savm.intraBlockState.Trace() {
			fmt.Printf("%d (%d.%d) Variant Gas: base %d, access: %d, delegation: %d, call: %d\n",
				savm.intraBlockState.BlockNumber(), savm.intraBlockState.TxIndex(), savm.intraBlockState.Incarnation(),
				statefulBaseGas, accessGas, delegationGas, callGas)
		}
		var overflow bool
		if gas.Regular, overflow = math.SafeAdd(gas.Regular, accessGas+delegationGas); overflow {
			return mdgas.MdGas{}, ErrGasUintOverflow
		}
		if gas.Regular, overflow = math.SafeAdd(gas.Regular, statefulBaseGas.Regular); overflow {
			return mdgas.MdGas{}, ErrGasUintOverflow
		}
		if gas.Regular, overflow = math.SafeAdd(gas.Regular, callGas); overflow {
			return mdgas.MdGas{}, ErrGasUintOverflow
		}
		return gas, nil
	}
}
