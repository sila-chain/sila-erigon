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

package engineapi

import (
	"context"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/hexutil"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_types"
)

// EngineAPI Beacon chain communication endpoint
type EngineAPI interface {
	NewPayloadV1(context.Context, *silaEngine_types.ExecutionPayload) (*silaEngine_types.PayloadStatus, error)
	NewPayloadV2(context.Context, *silaEngine_types.ExecutionPayload) (*silaEngine_types.PayloadStatus, error)
	NewPayloadV3(ctx context.Context, executionPayload *silaEngine_types.ExecutionPayload, expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash) (*silaEngine_types.PayloadStatus, error)
	NewPayloadV4(ctx context.Context, executionPayload *silaEngine_types.ExecutionPayload, expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash, executionRequests []hexutil.Bytes) (*silaEngine_types.PayloadStatus, error)
	NewPayloadV5(ctx context.Context, executionPayload *silaEngine_types.ExecutionPayload, expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash, executionRequests []hexutil.Bytes) (*silaEngine_types.PayloadStatus, error)
	ForkchoiceUpdatedV1(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error)
	ForkchoiceUpdatedV2(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error)
	ForkchoiceUpdatedV3(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error)
	ForkchoiceUpdatedV4(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error)
	GetPayloadV1(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.ExecutionPayload, error)
	GetPayloadV2(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error)
	GetPayloadV3(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error)
	GetPayloadV4(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error)
	GetPayloadV5(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error)
	GetPayloadV6(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error)
	GetPayloadBodiesByHashV1(ctx context.Context, hashes []common.Hash) ([]*silaEngine_types.ExecutionPayloadBody, error)
	GetPayloadBodiesByHashV2(ctx context.Context, hashes []common.Hash) ([]*silaEngine_types.ExecutionPayloadBodyV2, error)
	GetPayloadBodiesByRangeV1(ctx context.Context, start, count hexutil.Uint64) ([]*silaEngine_types.ExecutionPayloadBody, error)
	GetPayloadBodiesByRangeV2(ctx context.Context, start, count hexutil.Uint64) ([]*silaEngine_types.ExecutionPayloadBodyV2, error)
	GetClientVersionV1(ctx context.Context, callerVersion *silaEngine_types.ClientVersionV1) ([]silaEngine_types.ClientVersionV1, error)
	GetBlobsV1(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV1, error)
	GetBlobsV2(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV2, error)
	GetBlobsV3(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV2, error)
}
