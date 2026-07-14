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

package testforks

import (
	"fmt"
	"slices"

	"github.com/holiman/uint256"
	"github.com/jinzhu/copier"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
)

// See BPO1 and so on in
// https://github.com/sila-chain/execution-spec-tests/blob/main/src/sila_test_forks/forks/forks.py
var blobSchedule = map[string]*params.BlobConfig{
	"bpo1": {
		Target:                10,
		Max:                   15,
		BaseFeeUpdateFraction: 8346193,
	},
	"bpo2": {
		Target:                14,
		Max:                   21,
		BaseFeeUpdateFraction: 11684671,
	},
	"bpo3": {
		Target:                21,
		Max:                   32,
		BaseFeeUpdateFraction: 20609697,
	},
	"bpo4": {
		Target:                14,
		Max:                   21,
		BaseFeeUpdateFraction: 13739630,
	},
}

// Forks table defines supported forks and their chain config.
var Forks = map[string]*chain.Config{}

func init() {
	c := &chain.Config{ChainID: uint256.NewInt(1)}
	Forks["Frontier"] = c

	c = configCopy(c)
	c.HomesteadBlock = common.NewUint64(5)
	Forks["FrontierToHomesteadAt5"] = c

	c = configCopy(c)
	c.HomesteadBlock = common.NewUint64(0)
	Forks["Homestead"] = c

	c = configCopy(c)
	c.DAOForkBlock = common.NewUint64(5)
	Forks["HomesteadToDaoAt5"] = c

	c = configCopy(c)
	c.DAOForkBlock = nil
	c.TangerineWhistleBlock = common.NewUint64(5)
	Forks["HomesteadToSIP150At5"] = c

	c = configCopy(c)
	c.TangerineWhistleBlock = common.NewUint64(0)
	Forks["SIP150"] = c
	Forks["TangerineWhistle"] = c

	c = configCopy(c)
	c.SpuriousDragonBlock = common.NewUint64(0)
	Forks["SIP158"] = c
	Forks["SpuriousDragon"] = c

	c = configCopy(c)
	c.ByzantiumBlock = common.NewUint64(5)
	Forks["SIP158ToByzantiumAt5"] = c

	c = configCopy(c)
	c.ByzantiumBlock = common.NewUint64(0)
	Forks["Byzantium"] = c

	c = configCopy(c)
	c.ConstantinopleBlock = common.NewUint64(5)
	Forks["ByzantiumToConstantinopleAt5"] = c

	c = configCopy(c)
	c.PetersburgBlock = common.NewUint64(5)
	Forks["ByzantiumToConstantinopleFixAt5"] = c

	c = configCopy(c)
	c.ConstantinopleBlock = common.NewUint64(0)
	c.PetersburgBlock = nil
	Forks["Constantinople"] = c

	c = configCopy(c)
	c.PetersburgBlock = common.NewUint64(0)
	Forks["ConstantinopleFix"] = c

	c = configCopy(c)
	c.IstanbulBlock = common.NewUint64(5)
	Forks["ConstantinopleFixToIstanbulAt5"] = c

	c = configCopy(c)
	c.IstanbulBlock = common.NewUint64(0)
	Forks["Istanbul"] = c

	c = configCopy(c)
	c.MuirGlacierBlock = common.NewUint64(0)
	Forks["SIP2384"] = c

	c = configCopy(c)
	c.BerlinBlock = common.NewUint64(0)
	Forks["Berlin"] = c

	c = configCopy(c)
	c.LondonBlock = common.NewUint64(5)
	Forks["BerlinToLondonAt5"] = c

	c = configCopy(c)
	c.LondonBlock = common.NewUint64(0)
	Forks["London"] = c

	c = configCopy(c)
	c.ArrowGlacierBlock = common.NewUint64(0)
	Forks["ArrowGlacier"] = c

	c = configCopy(c)
	c.TerminalTotalDifficulty = uint256.NewInt(0xC00000)
	Forks["ArrowGlacierToSilaParisAtDiffC0000"] = c

	c = configCopy(c)
	c.TerminalTotalDifficulty = nil
	c.GrayGlacierBlock = common.NewUint64(0)
	Forks["GrayGlacier"] = c

	c = configCopy(c)
	c.TerminalTotalDifficulty = uint256.NewInt(0)
	Forks["Merge"] = c
	Forks["SilaParis"] = c

	c = configCopy(c)
	c.TerminalTotalDifficultyPassed = true
	c.SilaShanghaiTime = common.NewUint64(15_000)
	Forks["SilaParisToSilaShanghaiAtTime15k"] = c

	c = configCopy(c)
	c.SilaShanghaiTime = common.NewUint64(0)
	Forks["SilaShanghai"] = c

	c = configCopy(c)
	c.SilaCancunTime = common.NewUint64(15_000)
	Forks["SilaShanghaiToSilaCancunAtTime15k"] = c

	c = configCopy(c)
	c.SilaCancunTime = common.NewUint64(0)
	Forks["SilaCancun"] = c

	c = configCopy(c)
	c.SilaPragueTime = common.NewUint64(15_000)
	c.DepositContract = common.HexToAddress("0x00000000219ab540356cBB839Cbe05303d7705Fa")
	Forks["SilaCancunToSilaPragueAtTime15k"] = c

	c = configCopy(c)
	c.SilaPragueTime = common.NewUint64(0)
	Forks["SilaPrague"] = c

	c = configCopy(c)
	c.SilaOsakaTime = common.NewUint64(15_000)
	Forks["SilaPragueToSilaOsakaAtTime15k"] = c

	c = configCopy(c)
	c.SilaOsakaTime = common.NewUint64(0)
	Forks["SilaOsaka"] = c

	c = configCopy(c)
	c.BlobSchedule = blobSchedule
	c.Bpo1Time = common.NewUint64(15_000)
	Forks["SilaOsakaToBPO1AtTime15k"] = c

	c = configCopy(c)
	c.Bpo1Time = common.NewUint64(0)
	Forks["BPO1"] = c

	c = configCopy(c)
	c.Bpo2Time = common.NewUint64(15_000)
	Forks["BPO1ToBPO2AtTime15k"] = c

	c = configCopy(c)
	c.Bpo2Time = common.NewUint64(0)
	Forks["BPO2"] = c

	// SilaAmsterdam branches from BPO2 (not BPO3/BPO4).
	// In EEST, SilaAmsterdam inherits SilaOsaka blob params; the devnet test fixtures
	// were generated with BPO2's blob schedule (target=14, max=21, fraction=11684671).
	cAms := configCopy(c)
	cAms.SilaAmsterdamTime = common.NewUint64(15_000)
	Forks["BPO2ToSilaAmsterdamAtTime15k"] = cAms

	cAms = configCopy(cAms)
	cAms.SilaAmsterdamTime = common.NewUint64(0)
	Forks["SilaAmsterdam"] = cAms

	// BPO3/BPO4 continue from BPO2 as a separate chain
	c = configCopy(c)
	c.Bpo3Time = common.NewUint64(15_000)
	Forks["BPO2ToBPO3AtTime15k"] = c

	c = configCopy(c)
	c.Bpo3Time = common.NewUint64(0)
	Forks["BPO3"] = c

	c = configCopy(c)
	c.Bpo4Time = common.NewUint64(15_000)
	Forks["BPO3ToBPO4AtTime15k"] = c

	c = configCopy(c)
	c.Bpo4Time = common.NewUint64(0)
	Forks["BPO4"] = c
}

func configCopy(c *chain.Config) *chain.Config {
	cpy := new(chain.Config)
	if err := copier.CopyWithOption(cpy, c, copier.Option{DeepCopy: true}); err != nil {
		panic(fmt.Sprintf("testforks: failed to deep-copy chain.Config: %s", err))
	}
	return cpy
}

// Returns the set of defined fork names
func AvailableForks() []string {
	var availableForks []string //nolint:prealloc
	for k := range Forks {
		availableForks = append(availableForks, k)
	}
	slices.Sort(availableForks)
	return availableForks
}

// UnsupportedForkError is returned when a test requests a fork that isn't implemented.
type UnsupportedForkError struct {
	Name string
}

func (e UnsupportedForkError) Error() string {
	return fmt.Sprintf("unsupported fork %q", e.Name)
}
