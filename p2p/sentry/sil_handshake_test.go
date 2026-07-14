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

package sentry

import (
	"math/big"
	"testing"

	"github.com/holiman/uint256"
	"github.com/stretchr/testify/assert"

	"github.com/sila-chain/sila-erigon/common"
	chainspec "github.com/sila-chain/sila-erigon/execution/chain/spec"
	"github.com/sila-chain/sila-erigon/node/direct"
	"github.com/sila-chain/sila-erigon/node/gointerfaces"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/sentryproto"
	"github.com/sila-chain/sila-erigon/p2p/forkid"
	"github.com/sila-chain/sila-erigon/p2p/protocols/sil"
)

func TestCheckPeerStatusCompatibility(t *testing.T) {
	var version uint = direct.SIL68
	networkID := chainspec.SilaMainnet.Config.ChainID.Uint64()
	heightForks, timeForks := forkid.GatherForks(chainspec.SilaMainnet.Config, 0 /* genesisTime */)
	goodReply := sil.StatusPacket{
		ProtocolVersion: uint32(version),
		NetworkID:       networkID,
		TD:              big.NewInt(0),
		Head:            common.Hash{},
		Genesis:         chainspec.SilaMainnet.GenesisHash,
		ForkID:          forkid.NewIDFromForks(heightForks, timeForks, chainspec.SilaMainnet.GenesisHash, 0, 0),
	}
	status := sentryproto.StatusData{
		NetworkId:       networkID,
		TotalDifficulty: gointerfaces.ConvertUint256IntToH256(new(uint256.Int)),
		BestHash:        nil,
		ForkData: &sentryproto.Forks{
			Genesis:     gointerfaces.ConvertHashToH256(chainspec.SilaMainnet.GenesisHash),
			HeightForks: heightForks,
			TimeForks:   timeForks,
		},
		MaxBlockHeight: 0,
	}

	t.Run("ok", func(t *testing.T) {
		err := compatStatusPacket(goodReply, &status, version, version)
		assert.NoError(t, err)
	})
	t.Run("network mismatch", func(t *testing.T) {
		reply := goodReply
		reply.NetworkID = 0
		err := compatStatusPacket(reply, &status, version, version)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "network")
	})
	t.Run("version mismatch min", func(t *testing.T) {
		reply := goodReply
		reply.ProtocolVersion = direct.SIL68 - 1
		err := compatStatusPacket(reply, &status, version, version)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "version is less")
	})
	t.Run("version mismatch max", func(t *testing.T) {
		reply := goodReply
		reply.ProtocolVersion = direct.SIL68 + 1
		err := compatStatusPacket(reply, &status, version, version)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "version is more")
	})
	t.Run("genesis mismatch", func(t *testing.T) {
		reply := goodReply
		reply.Genesis = common.Hash{}
		err := compatStatusPacket(reply, &status, version, version)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "genesis")
	})
	t.Run("fork mismatch", func(t *testing.T) {
		reply := goodReply
		reply.ForkID = forkid.ID{}
		err := compatStatusPacket(reply, &status, version, version)
		assert.Error(t, err)
		assert.ErrorIs(t, err, forkid.ErrLocalIncompatibleOrStale)
	})
}
