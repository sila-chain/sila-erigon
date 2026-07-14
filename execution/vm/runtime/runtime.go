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

package runtime

import (
	"context"
	"math"
	"math/big"
	"os"

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/crypto"
	"github.com/sila-chain/sila-erigon/common/dir"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/datadir"
	"github.com/sila-chain/sila-erigon/db/kv/temporal/temporaltest"
	"github.com/sila-chain/sila-erigon/db/state/execctx"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol/mdgas"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/tracing"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
	"github.com/sila-chain/sila-erigon/execution/vm"
)

// Config is a basic type specifying certain configuration flags for running
// the SAVM.
type Config struct {
	ChainConfig *chain.Config
	Difficulty  *uint256.Int
	Origin      accounts.Address
	Coinbase    accounts.Address
	BlockNumber uint64
	Time        uint64
	GasLimit    uint64
	GasPrice    uint256.Int
	Value       uint256.Int
	SAVMConfig   vm.Config
	BaseFee     uint256.Int

	State     *state.IntraBlockState
	GetHashFn func(n uint64) (common.Hash, error)
}

// sets defaults on the config
func setDefaults(cfg *Config) {
	if cfg.ChainConfig == nil {
		cfg.ChainConfig = &chain.Config{
			ChainID:               uint256.NewInt(1),
			HomesteadBlock:        new(uint64),
			TangerineWhistleBlock: new(uint64),
			SpuriousDragonBlock:   new(uint64),
			ByzantiumBlock:        new(uint64),
			ConstantinopleBlock:   new(uint64),
			PetersburgBlock:       new(uint64),
			IstanbulBlock:         new(uint64),
			MuirGlacierBlock:      new(uint64),
			BerlinBlock:           new(uint64),
			LondonBlock:           new(uint64),
			ArrowGlacierBlock:     new(uint64),
			GrayGlacierBlock:      new(uint64),
			SilaShanghaiTime:          new(uint64),
			SilaCancunTime:            new(uint64),
			SilaPragueTime:            new(uint64),
			SilaOsakaTime:             new(uint64),
			SilaAmsterdamTime:         new(uint64),
		}
	}

	if cfg.Origin.IsNil() {
		cfg.Origin = accounts.ZeroAddress
	}
	if cfg.Difficulty == nil {
		cfg.Difficulty = new(uint256.Int)
	}
	if cfg.GasLimit == 0 {
		cfg.GasLimit = math.MaxUint64
	}
	if cfg.GetHashFn == nil {
		cfg.GetHashFn = func(n uint64) (common.Hash, error) {
			return common.BytesToHash(crypto.Keccak256([]byte(new(big.Int).SetUint64(n).String()))), nil
		}
	}
}

// Execute executes the code using the input as call data during the execution.
// It returns the SAVM's return value, the new state and an error if it failed.
//
// Execute sets up an in-memory, temporary, environment for the execution of
// the given code. It makes sure that it's restored to its original state afterwards.

var contractAsAddress = accounts.InternAddress(common.BytesToAddress([]byte("contract")))

func Execute(code, input []byte, cfg *Config, tempdir string) ([]byte, *state.IntraBlockState, error) {
	if cfg == nil {
		cfg = new(Config)
	}
	setDefaults(cfg)

	externalState := cfg.State != nil
	if !externalState {
		dirs := datadir.New(tempdir)
		db := temporaltest.NewTestDB(nil, dirs)
		defer db.Close()

		tx, err := db.BeginTemporalRw(context.Background()) //nolint:gocritic
		if err != nil {
			return nil, nil, err
		}
		defer tx.Rollback()
		sd, err := execctx.NewSharedDomains(context.Background(), tx, log.New())
		if err != nil {
			return nil, nil, err
		}
		defer sd.Close()
		//cfg.w = state.NewWriter(sd, nil)
		cfg.State = state.New(state.NewReaderV3(sd.AsGetter(tx)))
	}
	var (
		address = contractAsAddress
		vmenv   = NewEnv(cfg)
		sender  = cfg.Origin
		rules   = vmenv.ChainRules()
	)
	cfg.State.Prepare(rules, cfg.Origin, cfg.Coinbase, address, vm.ActivePrecompiles(rules), nil, nil)
	cfg.State.CreateAccount(address, true)
	// set the receiver's (the executing contract) code for execution.
	cfg.State.SetCode(address, code, tracing.CodeChangeUnspecified)
	// Call the code with the given configuration.
	if cfg.SAVMConfig.Tracer != nil && cfg.SAVMConfig.Tracer.OnTxStart != nil {
		cfg.SAVMConfig.Tracer.OnTxStart(&tracing.VMContext{IntraBlockState: cfg.State}, nil, accounts.ZeroAddress)
	}
	ret, _, _, err := vmenv.Call(
		sender,
		contractAsAddress,
		input,
		mdgas.SplitTxnGasLimit(cfg.GasLimit, mdgas.MdGas{}, rules),
		cfg.Value,
		false, /* bailout */
	)
	if cfg.SAVMConfig.Tracer != nil && cfg.SAVMConfig.Tracer.OnTxEnd != nil {
		cfg.SAVMConfig.Tracer.OnTxEnd(nil, err)
	}

	return ret, cfg.State, err
}

// Create executes the code using the SAVM create method
func Create(input []byte, cfg *Config, blockNr uint64) ([]byte, common.Address, mdgas.MdGas, error) {
	if cfg == nil {
		cfg = new(Config)
	}
	setDefaults(cfg)

	externalState := cfg.State != nil
	if !externalState {
		tmp, err := os.MkdirTemp("", "erigon-create-vm-*")
		if err != nil {
			return nil, [20]byte{}, mdgas.MdGas{}, err
		}
		defer dir.RemoveAll(tmp)

		dirs := datadir.New(tmp)
		db := temporaltest.NewTestDB(nil, dirs)
		defer db.Close()
		tx, err := db.BeginTemporalRw(context.Background()) //nolint:gocritic
		if err != nil {
			return nil, [20]byte{}, mdgas.MdGas{}, err
		}
		defer tx.Rollback()
		sd, err := execctx.NewSharedDomains(context.Background(), tx, log.New())
		if err != nil {
			return nil, [20]byte{}, mdgas.MdGas{}, err
		}
		defer sd.Close()
		//cfg.w = state.NewWriter(sd, nil)
		cfg.State = state.New(state.NewReaderV3(sd.AsGetter(tx)))
	}
	var (
		vmenv  = NewEnv(cfg)
		sender = cfg.Origin
		rules  = vmenv.ChainRules()
	)
	cfg.State.Prepare(rules, cfg.Origin, cfg.Coinbase, accounts.NilAddress, vm.ActivePrecompiles(rules), nil, nil)

	// Call the code with the given configuration.
	code, address, leftOverGas, _, _, err := vmenv.Create(
		sender,
		input,
		mdgas.SplitTxnGasLimit(cfg.GasLimit, mdgas.MdGas{}, rules),
		cfg.Value,
		nil,
		false,
	)
	return code, address.Value(), leftOverGas, err
}

// Call executes the code given by the contract's address. It will return the
// SAVM's return value or an error if it failed.
//
// Call, unlike Execute, requires a config and also requires the State field to
// be set.
func Call(address accounts.Address, input []byte, cfg *Config) ([]byte, mdgas.MdGas, error) {
	setDefaults(cfg)

	vmenv := NewEnv(cfg)

	sender, err := cfg.State.GetOrNewStateObject(cfg.Origin)
	if err != nil {
		return nil, mdgas.MdGas{}, err
	}
	statedb := cfg.State
	rules := vmenv.ChainRules()
	statedb.Prepare(rules, cfg.Origin, cfg.Coinbase, address, vm.ActivePrecompiles(rules), nil, nil)

	if cfg.SAVMConfig.Tracer != nil && cfg.SAVMConfig.Tracer.OnTxStart != nil {
		cfg.SAVMConfig.Tracer.OnTxStart(&tracing.VMContext{IntraBlockState: cfg.State}, nil, accounts.ZeroAddress)
	}

	// Call the code with the given configuration.
	ret, leftOverGas, _, err := vmenv.Call(
		sender.Address(),
		address,
		input,
		mdgas.SplitTxnGasLimit(cfg.GasLimit, mdgas.MdGas{}, rules),
		cfg.Value,
		false, /* bailout */
	)

	if cfg.SAVMConfig.Tracer != nil && cfg.SAVMConfig.Tracer.OnTxEnd != nil {
		cfg.SAVMConfig.Tracer.OnTxEnd(&types.Receipt{GasUsed: cfg.GasLimit - leftOverGas.Total()}, err)
	}

	return ret, leftOverGas, err
}
