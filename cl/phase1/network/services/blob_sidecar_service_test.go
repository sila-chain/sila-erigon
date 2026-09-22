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

package services

import (
	"context"
	_ "embed"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sila-chain/sila-erigon/cl/beacon/beaconevents"
	"github.com/sila-chain/sila-erigon/cl/beacon/synced_data"
	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/cl/cltypes"
	"github.com/sila-chain/sila-erigon/cl/cltypes/solid"
	"github.com/sila-chain/sila-erigon/cl/phase1/core/state"
	"github.com/sila-chain/sila-erigon/cl/phase1/forkchoice/mock_services"
	"github.com/sila-chain/sila-erigon/cl/utils"
	"github.com/sila-chain/sila-erigon/cl/utils/sil_clock"
	"github.com/sila-chain/sila-erigon/common"
)

//go:embed test_data/blob_sidecar_service_blob.ssz_snappy
var blobSidecarServiceBlob []byte

//go:embed test_data/blob_sidecar_service_block.ssz_snappy
var blobSidecarServiceBlock []byte

//go:embed test_data/blob_sidecar_service_state.ssz_snappy
var blobSidecarServiceState []byte

func getObjectsForBlobSidecarServiceTests(t *testing.T) (*state.CachingBeaconState, *cltypes.SignedBeaconBlock, *cltypes.BlobSidecar) {
	stateObj := state.New(&clparams.SilaMainnetBeaconConfig)
	block := cltypes.NewSignedBeaconBlock(&clparams.SilaMainnetBeaconConfig, clparams.SilaDenebVersion)
	blob := cltypes.Blob{}
	require.NoError(t, utils.DecodeSSZSnappy(stateObj, blobSidecarServiceState, int(clparams.SilaDenebVersion)))
	require.NoError(t, utils.DecodeSSZSnappy(block, blobSidecarServiceBlock, int(clparams.SilaDenebVersion)))
	require.NoError(t, utils.DecodeSSZSnappy(&blob, blobSidecarServiceBlob, int(clparams.SilaDenebVersion)))
	var proof common.Bytes48
	proofStr := "0xb5a64254a75a8dd4e5fde529e2f657de268fcb9eedff43363c946f40bbf36ef16ee13a890504a7a8c4f689085146ad51"
	proofBytes := common.Hex2Bytes(proofStr[2:])
	copy(proof[:], proofBytes)
	sidecar := &cltypes.BlobSidecar{
		Index:                    uint64(0),
		SignedBlockHeader:        block.SignedBeaconBlockHeader(),
		Blob:                     blob,
		KzgCommitment:            common.Bytes48(*block.Block.Body.BlobKzgCommitments.Get(0)),
		KzgProof:                 proof,
		CommitmentInclusionProof: solid.NewHashVector(cltypes.CommitmentBranchSize),
	}
	return stateObj, block, sidecar
}

func setupBlobSidecarService(t *testing.T, ctrl *gomock.Controller, test bool) (BlobSidecarsService, *synced_data.SyncedDataManager, *sil_clock.MockEthereumClock, *mock_services.ForkChoiceStorageMock) {
	ctx := context.Background()
	ctx2, cn := context.WithTimeout(ctx, 1)
	cn()
	cfg := &clparams.SilaMainnetBeaconConfig
	syncedDataManager := synced_data.NewSyncedDataManager(cfg, true)
	silClock := sil_clock.NewMockEthereumClock(ctrl)
	forkchoiceMock := mock_services.NewForkChoiceStorageMock(t)
	emitters := beaconevents.NewEventEmitter()
	blockService := NewBlobSidecarService(ctx2, cfg, forkchoiceMock, syncedDataManager, silClock, emitters, test)
	return blockService, syncedDataManager, silClock, forkchoiceMock
}

func TestBlobServiceUnsynced(t *testing.T) {
	if testing.Short() {
		t.Skip("slow test")
	}
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, _, _, _ := setupBlobSidecarService(t, ctrl, true)

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, nil, &cltypes.BlobSidecar{}))
}

func TestBlobServiceInvalidIndex(t *testing.T) {
	if testing.Short() {
		t.Skip("slow test")
	}
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, _, _ := setupBlobSidecarService(t, ctrl, true)
	stateObj, _, _ := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, nil, &cltypes.BlobSidecar{
		Index: 99999,
	}))
}

func TestBlobServiceInvalidSubnet(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, _, _ := setupBlobSidecarService(t, ctrl, true)
	stateObj, _, _ := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(99999)

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, &sn, &cltypes.BlobSidecar{
		Index: 0,
	}))
}

func TestBlobServiceBadTimings(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, silClock, _ := setupBlobSidecarService(t, ctrl, false)
	stateObj, _, blobSidecar := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(0)

	silClock.EXPECT().GetCurrentSlot().Return(uint64(0)).AnyTimes()
	silClock.EXPECT().IsSlotCurrentSlotWithMaximumClockDisparity(gomock.Any()).Return(false).AnyTimes()

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, &sn, blobSidecar))
}

func TestBlobServiceAlreadyHave(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, silClock, fcu := setupBlobSidecarService(t, ctrl, false)
	stateObj, _, blobSidecar := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(0)
	sidecarRoot, err := blobSidecar.SignedBlockHeader.Header.HashSSZ()
	require.NoError(t, err)

	fcu.Headers[sidecarRoot] = blobSidecar.SignedBlockHeader.Header.Copy()

	silClock.EXPECT().GetCurrentSlot().Return(uint64(0)).AnyTimes()
	silClock.EXPECT().IsSlotCurrentSlotWithMaximumClockDisparity(gomock.Any()).Return(true).AnyTimes()

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, &sn, blobSidecar))
}

func TestBlobServiceDontHaveParentRoot(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, silClock, _ := setupBlobSidecarService(t, ctrl, false)
	stateObj, _, blobSidecar := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(0)

	// fcu.Headers[blobSidecar.SignedBlockHeader.Header.ParentRoot] = blobSidecar.SignedBlockHeader.Header.Copy()

	silClock.EXPECT().GetCurrentSlot().Return(uint64(0)).AnyTimes()
	silClock.EXPECT().IsSlotCurrentSlotWithMaximumClockDisparity(gomock.Any()).Return(true).AnyTimes()

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, &sn, blobSidecar))
}

func TestBlobServiceInvalidSidecarSlot(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, silClock, fcu := setupBlobSidecarService(t, ctrl, false)
	stateObj, _, blobSidecar := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(0)

	fcu.Headers[blobSidecar.SignedBlockHeader.Header.ParentRoot] = blobSidecar.SignedBlockHeader.Header.Copy()

	silClock.EXPECT().GetCurrentSlot().Return(uint64(0)).AnyTimes()
	silClock.EXPECT().IsSlotCurrentSlotWithMaximumClockDisparity(gomock.Any()).Return(true).AnyTimes()

	ctx := t.Context()
	require.Error(t, blobService.ProcessMessage(ctx, &sn, blobSidecar))
}

func TestBlobServiceSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	blobService, syncedData, silClock, fcu := setupBlobSidecarService(t, ctrl, true)
	stateObj, _, blobSidecar := getObjectsForBlobSidecarServiceTests(t)
	syncedData.OnHeadState(stateObj)
	sn := uint64(0)

	fcu.Headers[blobSidecar.SignedBlockHeader.Header.ParentRoot] = blobSidecar.SignedBlockHeader.Header.Copy()
	fcu.Headers[blobSidecar.SignedBlockHeader.Header.ParentRoot].Slot--
	silClock.EXPECT().GetCurrentSlot().Return(uint64(0)).AnyTimes()
	silClock.EXPECT().IsSlotCurrentSlotWithMaximumClockDisparity(gomock.Any()).Return(true).AnyTimes()

	require.NoError(t, blobService.ProcessMessage(context.Background(), &sn, blobSidecar))
}
