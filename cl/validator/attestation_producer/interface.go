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

package attestation_producer

import (
	"github.com/sila-chain/sila-erigon/cl/cltypes/solid"
	"github.com/sila-chain/sila-erigon/cl/phase1/core/state"
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/db/kv"
)

type AttestationDataProducer interface {
	ProduceAndCacheAttestationData(tx kv.Tx, baseState *state.CachingBeaconState, baseStateBlockRoot common.Hash, slot uint64) (solid.AttestationData, error)
	CachedAttestationData(slot uint64) (solid.AttestationData, bool, error)
}
