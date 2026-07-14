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

package transition

import (
	"github.com/sila-chain/sila-erigon/cl/abstract"
	"github.com/sila-chain/sila-erigon/cl/transition/impl/sil2"
	machine2 "github.com/sila-chain/sila-erigon/cl/transition/machine"

	"github.com/sila-chain/sila-erigon/cl/cltypes"
)

var _ machine2.Interface = (*sil2.Impl)(nil)

var DefaultMachine = &sil2.Impl{}
var ValidatingMachine = &sil2.Impl{FullValidation: true}

func TransitionState(s abstract.BeaconState, block *cltypes.SignedBeaconBlock, blockRewardsCollector *sil2.BlockRewardsCollector, fullValidation bool) error {
	cvm := &sil2.Impl{FullValidation: fullValidation, BlockRewardsCollector: blockRewardsCollector}
	return machine2.TransitionState(cvm, s, block)
}
