// Copyright 2025 The Erigon Authors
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
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/hexutil"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_helpers"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_types"
	"github.com/sila-chain/sila-erigon/rpc"
)

var errInvalidPayloadID = errors.New("invalid payload id: expected 8 bytes")

func decodePayloadID(payloadID hexutil.Bytes) (uint64, error) {
	if len(payloadID) != 8 {
		return 0, errInvalidPayloadID
	}
	return binary.BigEndian.Uint64(payloadID), nil
}

var ourCapabilities = []string{
	"silaEngine_forkchoiceUpdatedV1",
	"silaEngine_forkchoiceUpdatedV2",
	"silaEngine_forkchoiceUpdatedV3",
	"silaEngine_forkchoiceUpdatedV4",
	"silaEngine_newPayloadV1",
	"silaEngine_newPayloadV2",
	"silaEngine_newPayloadV3",
	"silaEngine_newPayloadV4",
	"silaEngine_newPayloadV5",
	"silaEngine_getPayloadV1",
	"silaEngine_getPayloadV2",
	"silaEngine_getPayloadV3",
	"silaEngine_getPayloadV4",
	"silaEngine_getPayloadV5",
	"silaEngine_getPayloadV6",
	"silaEngine_getPayloadBodiesByHashV1",
	"silaEngine_getPayloadBodiesByHashV2",
	"silaEngine_getPayloadBodiesByRangeV1",
	"silaEngine_getPayloadBodiesByRangeV2",
	"silaEngine_getClientVersionV1",
	"silaEngine_getBlobsV1",
	"silaEngine_getBlobsV2",
	"silaEngine_getBlobsV3",
	"POST /engine/v1/payloads",
	"POST /engine/v2/payloads",
	"POST /engine/v3/payloads",
	"POST /engine/v4/payloads",
	"POST /engine/v5/payloads",
	"GET /engine/v1/payloads/{payload_id}",
	"GET /engine/v2/payloads/{payload_id}",
	"GET /engine/v3/payloads/{payload_id}",
	"GET /engine/v4/payloads/{payload_id}",
	"GET /engine/v5/payloads/{payload_id}",
	"GET /engine/v6/payloads/{payload_id}",
	"POST /engine/v1/forkchoice",
	"POST /engine/v2/forkchoice",
	"POST /engine/v3/forkchoice",
	"POST /engine/v4/forkchoice",
	"POST /engine/v1/blobs",
	"POST /engine/v2/blobs",
	"POST /engine/v3/blobs",
	"POST /engine/v1/client/version",
	"POST /engine/v1/capabilities",
}

// Returns the most recent version of the payload(for the payloadID) at the time of receiving the call
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/paris.md#silaEngine_getpayloadv1
func (e *EngineServer) GetPayloadV1(ctx context.Context, payloadId hexutil.Bytes) (*silaEngine_types.ExecutionPayload, error) {
	if e.caplin {
		e.logger.Crit(caplinEnabledLog)
		return nil, errCaplinEnabled
	}
	e.engineLogSpamer.RecordRequest()

	decodedPayloadId, err := decodePayloadID(payloadId)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV1", "payloadId", decodedPayloadId)

	response, err := e.getPayload(ctx, decodedPayloadId, clparams.BellatrixVersion)
	if err != nil {
		return nil, err
	}

	return response.ExecutionPayload, nil
}

// Same as [GetPayloadV1] with addition of blockValue
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/shanghai.md#silaEngine_getpayloadv2
func (e *EngineServer) GetPayloadV2(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error) {
	decodedPayloadId, err := decodePayloadID(payloadID)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV2", "payloadId", decodedPayloadId)
	return e.getPayload(ctx, decodedPayloadId, clparams.CapellaVersion)
}

// Same as [GetPayloadV2], with addition of blobsBundle containing valid blobs, commitments, proofs
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/cancun.md#silaEngine_getpayloadv3
func (e *EngineServer) GetPayloadV3(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error) {
	decodedPayloadId, err := decodePayloadID(payloadID)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV3", "payloadId", decodedPayloadId)
	return e.getPayload(ctx, decodedPayloadId, clparams.SilaDenebVersion)
}

// Same as [GetPayloadV3], but returning ExecutionPayloadV4 (= ExecutionPayloadV3 + requests)
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/prague.md#silaEngine_getpayloadv4
func (e *EngineServer) GetPayloadV4(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error) {
	decodedPayloadId, err := decodePayloadID(payloadID)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV4", "payloadId", decodedPayloadId)
	return e.getPayload(ctx, decodedPayloadId, clparams.ElectraVersion)
}

// Same as [GetPayloadV4], but returning BlobsBundleV2 instead of BlobsBundleV1
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/osaka.md#silaEngine_getpayloadv5
func (e *EngineServer) GetPayloadV5(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error) {
	decodedPayloadId, err := decodePayloadID(payloadID)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV5", "payloadId", decodedPayloadId)
	return e.getPayload(ctx, decodedPayloadId, clparams.SilaFuluVersion)
}

// Same as [GetPayloadV5], but returning ExecutionPayloadV6
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/amsterdam.md#silaEngine_getpayloadv6
func (e *EngineServer) GetPayloadV6(ctx context.Context, payloadID hexutil.Bytes) (*silaEngine_types.GetPayloadResponse, error) {
	decodedPayloadId, err := decodePayloadID(payloadID)
	if err != nil {
		return nil, err
	}
	e.logger.Info("Received GetPayloadV6", "payloadId", decodedPayloadId)
	return e.getPayload(ctx, decodedPayloadId, clparams.GloasVersion)
}

// Updates the forkchoice state after validating the headBlockHash
// Additionally, builds and returns a unique identifier for an initial version of a payload
// (asynchronously updated with transactions), if payloadAttributes is not nil and passes validation
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/paris.md#silaEngine_forkchoiceupdatedv1
func (e *EngineServer) ForkchoiceUpdatedV1(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error) {
	return e.forkchoiceUpdated(ctx, forkChoiceState, payloadAttributes, clparams.BellatrixVersion)
}

// Same as, and a replacement for, [ForkchoiceUpdatedV1], post SilaShanghai
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/shanghai.md#silaEngine_forkchoiceupdatedv2
func (e *EngineServer) ForkchoiceUpdatedV2(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error) {
	return e.forkchoiceUpdated(ctx, forkChoiceState, payloadAttributes, clparams.CapellaVersion)
}

// Successor of [ForkchoiceUpdatedV2] post SilaCancun, with stricter check on params
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/cancun.md#silaEngine_forkchoiceupdatedv3
func (e *EngineServer) ForkchoiceUpdatedV3(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error) {
	return e.forkchoiceUpdated(ctx, forkChoiceState, payloadAttributes, clparams.SilaDenebVersion)
}

// Successor of [ForkchoiceUpdatedV3] post SilaAmsterdam, with stricter check on params
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/amsterdam.md#silaEngine_forkchoiceupdatedv4
func (e *EngineServer) ForkchoiceUpdatedV4(ctx context.Context, forkChoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes) (*silaEngine_types.ForkChoiceUpdatedResponse, error) {
	return e.forkchoiceUpdated(ctx, forkChoiceState, payloadAttributes, clparams.GloasVersion)
}

// NewPayloadV1 processes new payloads (blocks) from the beacon chain without withdrawals.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/paris.md#silaEngine_newpayloadv1
func (e *EngineServer) NewPayloadV1(ctx context.Context, payload *silaEngine_types.ExecutionPayload) (*silaEngine_types.PayloadStatus, error) {
	return e.newPayload(ctx, payload, nil, nil, nil, clparams.BellatrixVersion)
}

// NewPayloadV2 processes new payloads (blocks) from the beacon chain with withdrawals.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/shanghai.md#silaEngine_newpayloadv2
func (e *EngineServer) NewPayloadV2(ctx context.Context, payload *silaEngine_types.ExecutionPayload) (*silaEngine_types.PayloadStatus, error) {
	return e.newPayload(ctx, payload, nil, nil, nil, clparams.CapellaVersion)
}

// NewPayloadV3 processes new payloads (blocks) from the beacon chain with withdrawals & blob gas.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/cancun.md#silaEngine_newpayloadv3
func (e *EngineServer) NewPayloadV3(ctx context.Context, payload *silaEngine_types.ExecutionPayload,
	expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash) (*silaEngine_types.PayloadStatus, error) {
	return e.newPayload(ctx, payload, expectedBlobHashes, parentBeaconBlockRoot, nil, clparams.SilaDenebVersion)
}

// NewPayloadV4 processes new payloads (blocks) from the beacon chain with withdrawals, blob gas and requests.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/prague.md#silaEngine_newpayloadv4
func (e *EngineServer) NewPayloadV4(ctx context.Context, payload *silaEngine_types.ExecutionPayload,
	expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash, executionRequests []hexutil.Bytes) (*silaEngine_types.PayloadStatus, error) {
	return e.newPayload(ctx, payload, expectedBlobHashes, parentBeaconBlockRoot, executionRequests, clparams.ElectraVersion)
}

// NewPayloadV5 processes new payloads (blocks) from the beacon chain with withdrawals, blob gas, requests and block access list.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/amsterdam.md#silaEngine_newpayloadv5
func (e *EngineServer) NewPayloadV5(ctx context.Context, payload *silaEngine_types.ExecutionPayload,
	expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash, executionRequests []hexutil.Bytes) (*silaEngine_types.PayloadStatus, error) {
	return e.newPayload(ctx, payload, expectedBlobHashes, parentBeaconBlockRoot, executionRequests, clparams.GloasVersion)
}

// Returns an array of execution payload bodies referenced by their block hashes
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/shanghai.md#silaEngine_getpayloadbodiesbyhashv1
func (e *EngineServer) GetPayloadBodiesByHashV1(ctx context.Context, hashes []common.Hash) ([]*silaEngine_types.ExecutionPayloadBody, error) {
	return e.getPayloadBodiesByHash(ctx, hashes)
}

// Returns an array of execution payload bodies referenced by their block hashes,
// including blockAccessList sidecars from DB.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/amsterdam.md#silaEngine_getpayloadbodiesbyhashv2
func (e *EngineServer) GetPayloadBodiesByHashV2(ctx context.Context, hashes []common.Hash) ([]*silaEngine_types.ExecutionPayloadBodyV2, error) {
	if len(hashes) > 1024 {
		return nil, &silaEngine_helpers.TooLargeRequestErr
	}
	e.engineLogSpamer.RecordRequest()
	return e.chainRW.GetPayloadBodiesByHash(ctx, hashes)
}

// Returns an ordered (as per canonical chain) array of execution payload bodies, with corresponding execution block numbers from "start", up to "count"
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/shanghai.md#silaEngine_getpayloadbodiesbyrangev1
func (e *EngineServer) GetPayloadBodiesByRangeV1(ctx context.Context, start, count hexutil.Uint64) ([]*silaEngine_types.ExecutionPayloadBody, error) {
	return e.getPayloadBodiesByRange(ctx, uint64(start), uint64(count))
}

// Returns an ordered (as per canonical chain) array of execution payload bodies, with corresponding execution block numbers from "start", up to "count",
// including blockAccessList sidecars from DB.
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/amsterdam.md#silaEngine_getpayloadbodiesbyrangev2
func (e *EngineServer) GetPayloadBodiesByRangeV2(ctx context.Context, start, count hexutil.Uint64) ([]*silaEngine_types.ExecutionPayloadBodyV2, error) {
	if uint64(start) == 0 || uint64(count) == 0 {
		return nil, &rpc.InvalidParamsError{Message: fmt.Sprintf("invalid start or count, start: %v count: %v", start, count)}
	}
	if uint64(count) > 1024 {
		return nil, &silaEngine_helpers.TooLargeRequestErr
	}
	return e.chainRW.GetPayloadBodiesByRange(ctx, uint64(start), uint64(count))
}

// Returns the node's code and commit details in a slice
// See https://github.com/ethereum/execution-apis/blob/main/src/engine/identification.md#silaEngine_getclientversionv1
func (e *EngineServer) GetClientVersionV1(ctx context.Context, callerVersion *silaEngine_types.ClientVersionV1) ([]silaEngine_types.ClientVersionV1, error) {
	if callerVersion != nil {
		e.logger.Info("[GetClientVersionV1] Received request from " + callerVersion.String())
	}
	return []silaEngine_types.ClientVersionV1{silaEngine_types.LocalClientVersionV1()}, nil
}

func (e *EngineServer) ExchangeCapabilities(fromCl []string) []string {
	e.engineLogSpamer.RecordRequest()
	missingOurs := compareCapabilities(fromCl, ourCapabilities)
	missingCl := compareCapabilities(ourCapabilities, fromCl)

	if len(missingCl) > 0 || len(missingOurs) > 0 {
		e.logger.Debug("ExchangeCapabilities mismatches", "cl_unsupported", missingCl, "erigon_unsupported", missingOurs)
	}

	return ourCapabilities
}

func (e *EngineServer) GetBlobsV1(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV1, error) {
	e.logger.Debug("[GetBlobsV1] Received Request", "hashes", len(blobHashes))
	resp, err := e.getBlobs(ctx, blobHashes, clparams.SilaDenebVersion)
	if err != nil {
		return nil, err
	}
	ret, _ := resp.([]*silaEngine_types.BlobAndProofV1)
	return silaEngine_types.BlobsBundleV1(ret), nil
}

func (e *EngineServer) GetBlobsV2(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV2, error) {
	e.logger.Debug("[GetBlobsV2] Received Request", "hashes", len(blobHashes))
	// GetBlobsV2 was actually introduced in Fusaka,
	// but here we're using the Pectra version to differentiate it from GetBlobsV3.
	resp, err := e.getBlobs(ctx, blobHashes, clparams.ElectraVersion)
	if err != nil {
		return nil, err
	}
	ret, _ := resp.([]*silaEngine_types.BlobAndProofV2)
	return silaEngine_types.BlobsBundleV2(ret), nil
}

func (e *EngineServer) GetBlobsV3(ctx context.Context, blobHashes []common.Hash) (silaEngine_types.BlobsBundleV2, error) {
	e.logger.Debug("[GetBlobsV3] Received Request", "hashes", len(blobHashes))
	resp, err := e.getBlobs(ctx, blobHashes, clparams.SilaFuluVersion)
	if err != nil {
		return nil, err
	}
	ret, _ := resp.([]*silaEngine_types.BlobAndProofV2)
	return silaEngine_types.BlobsBundleV2(ret), nil
}
