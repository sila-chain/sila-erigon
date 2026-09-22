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
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/cmd/rpcdaemon/cli"
	"github.com/sila-chain/sila-erigon/cmd/rpcdaemon/cli/httpcfg"
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/crypto"
	"github.com/sila-chain/sila-erigon/common/empty"
	"github.com/sila-chain/sila-erigon/common/hexutil"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/common/math"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/kv/kvcache"
	"github.com/sila-chain/sila-erigon/db/rawdb"
	"github.com/sila-chain/sila-erigon/execution/builder"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_block_downloader"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_helpers"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_logs_spammer"
	"github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_types"
	"github.com/sila-chain/sila-erigon/execution/execmodule"
	"github.com/sila-chain/sila-erigon/execution/execmodule/chainreader"
	"github.com/sila-chain/sila-erigon/execution/protocol/misc"
	"github.com/sila-chain/sila-erigon/execution/protocol/params"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/merge"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/txpoolproto"
	"github.com/sila-chain/sila-erigon/node/shards"
	"github.com/sila-chain/sila-erigon/rpc"
	"github.com/sila-chain/sila-erigon/rpc/jsonrpc"
	"github.com/sila-chain/sila-erigon/rpc/rpchelper"
	"github.com/sila-chain/sila-erigon/txnprovider/txpool"
)

var caplinEnabledLog = "Caplin is enabled, so the engine API cannot be used. for external CL use --externalcl"
var errCaplinEnabled = &rpc.UnsupportedForkError{Message: "caplin is enabled"}

type EngineServer struct {
	blockDownloader *silaEngine_block_downloader.EngineBlockDownloader
	config          *chain.Config
	beaconCfg       atomic.Pointer[clparams.BeaconChainConfig]
	// Block proposing for proof-of-stake
	proposing bool
	// Block consuming for proof-of-stake
	consuming        atomic.Bool
	test             bool
	caplin           bool // we need to send errors for caplin.
	internalCL       bool // true when any embedded CL is active (suppresses "no CL" warning)
	executionService execmodule.ExecutionModule
	txpool           txpoolproto.TxpoolClient // gRPC client, reused by the embedded sil API
	blobGetter       txpool.BlobGetter        // interface for remote or embedded blob retrieval; for embedded it avoids unnecessary gRPC hops

	chainRW chainreader.ChainReaderWriterEth1
	filters *rpchelper.Filters
	events  *shards.Events
	lock    sync.Mutex
	logger  log.Logger

	engineLogSpamer *silaEngine_logs_spammer.EngineLogsSpammer
	maxReorgDepth   uint64
}

func NewEngineServer(
	logger log.Logger,
	config *chain.Config,
	executionService execmodule.ExecutionModule,
	blockDownloader *silaEngine_block_downloader.EngineBlockDownloader,
	caplin bool,
	internalCL bool,
	proposing bool,
	consuming bool,
	txPool txpoolproto.TxpoolClient,
	blobGetter txpool.BlobGetter,
	fcuTimeout time.Duration,
	maxReorgDepth uint64,
) *EngineServer {
	chainRW := chainreader.NewChainReaderEth1(config, executionService, fcuTimeout)
	srv := &EngineServer{
		logger:           logger,
		config:           config,
		executionService: executionService,
		blockDownloader:  blockDownloader,
		chainRW:          chainRW,
		proposing:        proposing,
		caplin:           caplin,
		internalCL:       internalCL,
		engineLogSpamer:  silaEngine_logs_spammer.NewEngineLogsSpammer(logger, config),
		txpool:           txPool,
		blobGetter:       blobGetter,
		maxReorgDepth:    maxReorgDepth,
	}

	srv.consuming.Store(consuming)

	return srv
}

func (e *EngineServer) SetBeaconChainConfig(beaconCfg *clparams.BeaconChainConfig) {
	e.beaconCfg.Store(beaconCfg)
}

func (e *EngineServer) Start(
	ctx context.Context,
	httpConfig *httpcfg.HttpCfg,
	db kv.TemporalRoDB,
	blockReader dbservices.FullBlockReader,
	filters *rpchelper.Filters,
	stateCache kvcache.Cache,
	engine rules.Engine,
	sil rpchelper.ApiBackend,
	mining txpoolproto.MiningClient,
	events *shards.Events,
) error {
	e.filters = filters
	e.events = events
	cli.AuthenticatedEngineRESTHandler = e.SSZRESTHandler()

	var eg errgroup.Group
	if !e.internalCL {
		eg.Go(func() error {
			defer e.logger.Debug("[EngineServer] engine log spammer goroutine terminated")
			e.engineLogSpamer.Start(ctx)
			return nil
		})
	}
	base := jsonrpc.NewBaseApi(filters, stateCache, blockReader, engine, nil, jsonrpc.NewBaseApiConfig(httpConfig))
	silImpl := jsonrpc.NewEthAPI(base, db, sil, e.txpool, mining, jsonrpc.NewEthApiConfig(httpConfig), e.logger)

	apiList := []rpc.API{
		{
			Namespace: "sil",
			Public:    true,
			Service:   jsonrpc.SilAPI(silImpl),
			Version:   "1.0",
		}, {
			Namespace: "engine",
			Public:    true,
			Service:   EngineAPI(e),
			Version:   "1.0",
		}}

	eg.Go(func() error {
		defer e.logger.Debug("[EngineServer] engine rpc server goroutine terminated")
		err := cli.StartRpcServerWithJwtAuthentication(ctx, httpConfig, apiList, e.logger)
		if err != nil && !errors.Is(err, context.Canceled) {
			e.logger.Error("[EngineServer] rpc server background goroutine failed", "err", err)
		}
		return err
	})
	return eg.Wait()
}

func (s *EngineServer) checkWithdrawalsPresence(time uint64, withdrawals types.Withdrawals) error {
	if s.isWithdrawalsPresenceValid(time, withdrawals) {
		return nil
	}
	if !s.config.IsShanghai(time) {
		return &rpc.InvalidParamsError{Message: "withdrawals before SilaShanghai"}
	}
	return &rpc.InvalidParamsError{Message: "missing withdrawals list"}
}

func (s *EngineServer) isWithdrawalsPresenceValid(time uint64, withdrawals types.Withdrawals) bool {
	if !s.config.IsShanghai(time) {
		return withdrawals == nil
	}
	return withdrawals != nil
}

// validatePayloadAttributesPreFCU runs the request-level "wrong version of the
// structure" checks defined by silaEngine_forkchoiceUpdatedV2's Request section.
// These are independent of fork-choice sync state and so MUST run before the
// SYNCING short-circuit, otherwise a CL that sends mismatched-version attrs
// would never see the spec-mandated -38003/-38005.
func (s *EngineServer) validatePayloadAttributesPreFCU(version clparams.StateVersion, payloadAttributes *silaEngine_types.PayloadAttributes) error {
	timestamp := uint64(payloadAttributes.Timestamp)
	if version < clparams.SilaDenebVersion && payloadAttributes.ParentBeaconBlockRoot != nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // V1/V2 attrs MUST NOT carry parentBeaconBlockRoot
	}
	if s.config.IsCancun(timestamp) && version < clparams.SilaDenebVersion { // V1/V2 fcu at a SilaCancun timestamp
		return &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}
	if s.config.IsAmsterdam(timestamp) && version < clparams.GloasVersion { // V3 fcu at an SilaAmsterdam timestamp
		return &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}
	if version >= clparams.CapellaVersion && !s.isWithdrawalsPresenceValid(timestamp, payloadAttributes.Withdrawals) {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // wrong V1/V2 withdrawals presence vs SilaShanghai
	}
	return nil
}

// validatePayloadAttributesPostFCU runs the checks the engine API spec defines
// under "Extend point (8)" of silaEngine_forkchoiceUpdatedV1, which the spec gates
// on the head being VALID. They MUST run only after the SYNCING short-circuit,
// so that an unknown head is reported as SYNCING (no -38003/-38005). See the
// hive engine-cancun "Invalid PayloadAttributes, Missing BeaconRoot,
// Syncing=True" tests for the canonical scenario.
func (s *EngineServer) validatePayloadAttributesPostFCU(version clparams.StateVersion, payloadAttributes *silaEngine_types.PayloadAttributes) error {
	timestamp := uint64(payloadAttributes.Timestamp)
	if version >= clparams.SilaDenebVersion && payloadAttributes.ParentBeaconBlockRoot == nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // V3 attrs require parentBeaconBlockRoot (cancun.md point 8.1)
	}
	if !s.config.IsCancun(timestamp) && version >= clparams.SilaDenebVersion { // V3 outside SilaCancun window (cancun.md point 8.2)
		return &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}
	if !s.config.IsAmsterdam(timestamp) && version >= clparams.GloasVersion { // V4 outside SilaAmsterdam window
		return &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}
	if version >= clparams.GloasVersion && payloadAttributes.SlotNumber == nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // SlotNumber required for Glamsterdam (SIP-7843)
	}
	if version >= clparams.GloasVersion && payloadAttributes.TargetGasLimit == nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // TargetGasLimit required for V4 attrs
	}
	if version < clparams.GloasVersion && payloadAttributes.SlotNumber != nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // pre-V4 attrs MUST NOT carry slotNumber
	}
	if version < clparams.GloasVersion && payloadAttributes.TargetGasLimit != nil {
		return &silaEngine_helpers.InvalidPayloadAttributesErr // pre-V4 attrs MUST NOT carry targetGasLimit
	}
	return nil
}

func (s *EngineServer) checkRequestsPresence(version clparams.StateVersion, executionRequests []hexutil.Bytes) error {
	if version < clparams.ElectraVersion {
		if executionRequests != nil {
			return &rpc.InvalidParamsError{Message: "requests in EngineAPI not supported before SilaPrague"}
		}
	} else if executionRequests == nil {
		return &rpc.InvalidParamsError{Message: "missing requests list"}
	}

	return nil
}

// EngineNewPayload validates and possibly executes payload
func (s *EngineServer) newPayload(ctx context.Context, req *silaEngine_types.ExecutionPayload,
	expectedBlobHashes []common.Hash, parentBeaconBlockRoot *common.Hash, executionRequests []hexutil.Bytes, version clparams.StateVersion,
) (*silaEngine_types.PayloadStatus, error) {
	defer engineNewPayloadDuration.ObserveDuration(time.Now())
	if !s.consuming.Load() {
		return nil, errors.New("engine payload consumption is not enabled")
	}

	if s.caplin {
		s.logger.Crit(caplinEnabledLog)
		return nil, errCaplinEnabled
	}

	s.engineLogSpamer.RecordRequest()
	s.logger.Debug("[NewPayload] processing new request", "blockNum", req.BlockNumber.Uint64(), "blockHash", req.BlockHash, "parentHash", req.ParentHash)
	if len(req.LogsBloom) != types.BloomByteLength {
		return nil, &rpc.InvalidParamsError{Message: fmt.Sprintf("invalid logsBloom length: %d", len(req.LogsBloom))}
	}
	var bloom types.Bloom
	copy(bloom[:], req.LogsBloom)

	txs := make([][]byte, 0, len(req.Transactions))
	for _, transaction := range req.Transactions {
		txs = append(txs, transaction)
	}

	header := types.Header{
		ParentHash:  req.ParentHash,
		Coinbase:    req.FeeRecipient,
		Root:        req.StateRoot,
		Bloom:       bloom,
		BaseFee:     uint256.MustFromBig(req.BaseFeePerGas.ToInt()),
		Extra:       req.ExtraData,
		Number:      *uint256.NewInt(req.BlockNumber.Uint64()),
		GasUsed:     uint64(req.GasUsed),
		GasLimit:    uint64(req.GasLimit),
		Time:        uint64(req.Timestamp),
		MixDigest:   req.PrevRandao,
		UncleHash:   empty.UncleHash,
		Difficulty:  *merge.ProofOfStakeDifficulty,
		Nonce:       merge.ProofOfStakeNonce,
		ReceiptHash: req.ReceiptsRoot,
		TxHash:      types.DeriveSha(types.BinaryTransactions(txs)),
	}

	var withdrawals types.Withdrawals
	if version >= clparams.CapellaVersion {
		withdrawals = req.Withdrawals
	}
	if err := s.checkWithdrawalsPresence(header.Time, withdrawals); err != nil {
		return nil, err
	}
	if withdrawals != nil {
		wh := types.DeriveSha(withdrawals)
		header.WithdrawalsHash = &wh
	}

	var requests types.FlatRequests
	if err := s.checkRequestsPresence(version, executionRequests); err != nil {
		return nil, err
	}
	if version >= clparams.ElectraVersion {
		requests = make(types.FlatRequests, 0)
		lastReqType := -1
		for i, r := range executionRequests {
			if len(r) <= 1 || lastReqType >= 0 && int(r[0]) <= lastReqType {
				return nil, &rpc.InvalidParamsError{Message: fmt.Sprintf("Invalid Request at index %d", i)}
			}
			lastReqType = int(r[0])
			requests = append(requests, types.FlatRequest{Type: r[0], RequestData: r[1:]})
		}
		rh := requests.Hash()
		header.RequestsHash = rh
	}

	if version <= clparams.CapellaVersion {
		if req.BlobGasUsed != nil {
			return nil, &rpc.InvalidParamsError{Message: "Unexpected pre-cancun blobGasUsed"}
		}
		if req.ExcessBlobGas != nil {
			return nil, &rpc.InvalidParamsError{Message: "Unexpected pre-cancun excessBlobGas"}
		}
	}

	if version >= clparams.SilaDenebVersion {
		if req.BlobGasUsed == nil || req.ExcessBlobGas == nil || parentBeaconBlockRoot == nil {
			return nil, &rpc.InvalidParamsError{Message: "blobGasUsed/excessBlobGas/beaconRoot missing"}
		}
		header.BlobGasUsed = (*uint64)(req.BlobGasUsed)
		header.ExcessBlobGas = (*uint64)(req.ExcessBlobGas)
		header.ParentBeaconBlockRoot = parentBeaconBlockRoot
	}

	var blockAccessListBytes []byte
	var err error
	if version >= clparams.GloasVersion && !s.config.IsEIPDisabled(7928) {
		if req.BlockAccessList == nil {
			return nil, &rpc.InvalidParamsError{Message: "blockAccessList missing"}
		}
		bal := *req.BlockAccessList
		// Decode fully validates SIP-7928 structure, ordering and limits; the raw
		// bytes are what we hash and store, so the decoded value itself is discarded.
		if _, err = types.DecodeBlockAccessListBytes(bal); err != nil {
			s.logger.Debug("[NewPayload] failed to decode blockAccessList", "err", err, "raw", hex.EncodeToString(bal))
			// A decodable list that violates SIP-7928 rules is an invalid
			// block; undecodable bytes are a malformed request (-32602).
			if errors.Is(err, types.ErrInvalidBlockAccessList) {
				return &silaEngine_types.PayloadStatus{
					Status:          silaEngine_types.InvalidStatus,
					ValidationError: silaEngine_types.NewStringifiedErrorFromString(err.Error()),
				}, nil
			}
			return nil, &rpc.InvalidParamsError{Message: fmt.Sprintf("undecodable blockAccessList: %v", err)}
		}
		hash := crypto.Keccak256Hash(bal)
		header.BlockAccessListHash = &hash
		blockAccessListBytes = bal
		if req.SlotNumber != nil {
			slotNumber := uint64(*req.SlotNumber)
			header.SlotNumber = &slotNumber
		} else {
			return nil, &rpc.InvalidParamsError{Message: "slotNumber missing"}
		}
	} else if req.BlockAccessList != nil && len(*req.BlockAccessList) > 0 {
		// Reject only a NON-EMPTY block access list pre-SilaAmsterdam. An empty ("0x")
		// param must fall through rather than error here: a pre-fork block that
		// carries a bal-hash header is rejected by the ensuing block-hash mismatch,
		// and erroring on the empty param would pre-empt that expected path.
		return nil, &rpc.InvalidParamsError{Message: "unexpected blockAccessList in pre-SilaAmsterdam payload"}
	}

	if (!s.config.IsCancun(header.Time) && version >= clparams.SilaDenebVersion) ||
		(s.config.IsCancun(header.Time) && version < clparams.SilaDenebVersion) ||
		(!s.config.IsPrague(header.Time) && version >= clparams.ElectraVersion) ||
		(s.config.IsPrague(header.Time) && version < clparams.ElectraVersion) || // osaka has no new newPayload method
		(!s.config.IsAmsterdam(header.Time) && version >= clparams.GloasVersion) ||
		(s.config.IsAmsterdam(header.Time) && version < clparams.GloasVersion) {
		return nil, &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}

	blockHash := req.BlockHash
	if header.Hash() != blockHash {
		s.logger.Error(
			"[NewPayload] invalid block hash",
			"stated", blockHash,
			"actual", header.Hash(),
			"parentBeaconBlockRoot", parentBeaconBlockRoot,
			"requests", executionRequests,
		)
		return &silaEngine_types.PayloadStatus{
			Status:          silaEngine_types.InvalidStatus,
			ValidationError: silaEngine_types.NewStringifiedErrorFromString("invalid block hash"),
		}, nil
	}

	for _, txn := range req.Transactions {
		if types.TypedTransactionMarshalledAsRlpString(txn) {
			s.logger.Warn("[NewPayload] typed txn marshalled as RLP string", "txn", common.Bytes2Hex(txn))
			return &silaEngine_types.PayloadStatus{
				Status:          silaEngine_types.InvalidStatus,
				ValidationError: silaEngine_types.NewStringifiedErrorFromString("typed txn marshalled as RLP string"),
			}, nil
		}
	}

	transactions, err := types.DecodeTransactions(txs)
	if err != nil {
		s.logger.Warn("[NewPayload] failed to decode transactions", "err", err)
		return &silaEngine_types.PayloadStatus{
			Status:          silaEngine_types.InvalidStatus,
			ValidationError: silaEngine_types.NewStringifiedError(err),
		}, nil
	}

	if version >= clparams.SilaDenebVersion {
		err := misc.ValidateBlobs(req.BlobGasUsed.Uint64(), s.config.GetMaxBlobGasPerBlock(header.Time), s.config.GetMaxBlobsPerBlock(header.Time), expectedBlobHashes, &transactions)
		if errors.Is(err, misc.ErrNilBlobHashes) {
			return nil, &rpc.InvalidParamsError{Message: "nil blob hashes array"}
		}
		if errors.Is(err, misc.ErrMaxBlobGasUsed) {
			bad, latestValidHash, _ := s.blockDownloader.IsBadHeader(req.ParentHash)
			if !bad {
				latestValidHash = req.ParentHash
			}
			return &silaEngine_types.PayloadStatus{
				Status:          silaEngine_types.InvalidStatus,
				ValidationError: silaEngine_types.NewStringifiedErrorFromString(err.Error()),
				LatestValidHash: &latestValidHash,
			}, nil
		}
		if errors.Is(err, misc.ErrMismatchBlobHashes) || errors.Is(err, misc.ErrInvalidVersionedHash) {
			return &silaEngine_types.PayloadStatus{
				Status:          silaEngine_types.InvalidStatus,
				ValidationError: silaEngine_types.NewStringifiedErrorFromString(err.Error()),
			}, nil
		}
	}

	possibleStatus, err := s.getQuickPayloadStatusIfPossible(ctx, blockHash, uint64(req.BlockNumber), header.ParentHash, nil, true)
	if err != nil {
		return nil, err
	}
	if possibleStatus != nil {
		s.logger.Debug("[NewPayload] got quick payload status", "payloadStatus", possibleStatus)
		return possibleStatus, nil
	}

	s.lock.Lock()
	defer s.lock.Unlock()

	s.logger.Debug("[NewPayload] sending block", "height", header.Number, "hash", blockHash)
	// Pass `txs` (the binary tx encodings from the CL) through as the Block's
	// binaryTransactions cache so the downstream Block.RawBody() invocation
	// inside InsertBlocks doesn't re-encode every tx
	// via rlp.EncodeToBytes. Both slices reference the same underlying
	// byte buffers from req.Transactions.
	block := types.NewBlockFromStorageWithBinaryTxs(blockHash, &header, transactions, txs, nil /* uncles */, withdrawals)
	payloadStatus, err := s.HandleNewPayload(ctx, "NewPayload", block, expectedBlobHashes, blockAccessListBytes)
	if err != nil {
		if errors.Is(err, rules.ErrInvalidBlock) {
			return &silaEngine_types.PayloadStatus{
				Status:          silaEngine_types.InvalidStatus,
				ValidationError: silaEngine_types.NewStringifiedError(err),
			}, nil
		}
		return nil, err
	}
	s.logger.Debug("[NewPayload] got reply", "payloadStatus", payloadStatus)

	if payloadStatus.CriticalError != nil {
		return nil, payloadStatus.CriticalError
	}

	return payloadStatus, nil
}

// Check if we can quickly determine the status of a newPayload or forkchoiceUpdated.
func (s *EngineServer) getQuickPayloadStatusIfPossible(ctx context.Context, blockHash common.Hash, blockNumber uint64, parentHash common.Hash, forkchoiceMessage *silaEngine_types.ForkChoiceState, newPayload bool) (*silaEngine_types.PayloadStatus, error) {
	// Determine which prefix to use for logs
	var prefix string
	if newPayload {
		prefix = "NewPayload"
	} else {
		prefix = "ForkChoiceUpdated"
	}
	if s.config.TerminalTotalDifficulty == nil {
		s.logger.Error(fmt.Sprintf("[%s] not a proof-of-stake chain", prefix))
		return nil, errors.New("not a proof-of-stake chain")
	}

	headHash, finalizedHash, safeHash, err := s.chainRW.GetForkChoice(ctx)
	if err != nil {
		return nil, err
	}

	// Some Consensus layer clients sometimes sends us repeated FCUs and make Erigon print a gazillion logs.
	// E.G teku sometimes will end up spamming fcu on the terminal block if it has not synced to that point.
	if forkchoiceMessage != nil &&
		forkchoiceMessage.FinalizedBlockHash == finalizedHash &&
		forkchoiceMessage.HeadHash == headHash &&
		forkchoiceMessage.SafeBlockHash == safeHash {
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.ValidStatus, LatestValidHash: &blockHash}, nil
	}

	header := s.chainRW.GetHeaderByHash(ctx, blockHash)

	// Retrieve parent and total difficulty.
	var parent *types.Header
	var td *uint256.Int
	if newPayload {
		parent = s.chainRW.GetHeaderByHash(ctx, parentHash)
		td = s.chainRW.GetTd(ctx, parentHash, blockNumber-1)
	} else {
		td = s.chainRW.GetTd(ctx, blockHash, blockNumber)
	}

	if td != nil && td.Cmp(s.config.TerminalTotalDifficulty) < 0 {
		s.logger.Warn(fmt.Sprintf("[%s] Beacon Chain request before TTD", prefix), "hash", blockHash)
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.InvalidStatus, LatestValidHash: &common.Hash{}, ValidationError: silaEngine_types.NewStringifiedErrorFromString("Beacon Chain request before TTD")}, nil
	}

	var isCanonical bool
	if header != nil {
		isCanonical, err = s.chainRW.IsCanonicalHash(ctx, blockHash)
	}
	if err != nil {
		return nil, err
	}

	if newPayload && parent != nil && blockNumber != parent.Number.Uint64()+1 {
		s.logger.Warn(fmt.Sprintf("[%s] Invalid block number", prefix), "headerNumber", blockNumber, "parentNumber", parent.Number.Uint64())
		s.blockDownloader.ReportBadHeader(blockHash, parent.Hash(), "invalid block number")
		parentHash := parent.Hash()
		return &silaEngine_types.PayloadStatus{
			Status:          silaEngine_types.InvalidStatus,
			LatestValidHash: &parentHash,
			ValidationError: silaEngine_types.NewStringifiedErrorFromString("invalid block number"),
		}, nil
	}
	// Check if we already determined if the hash is attributed to a previously received invalid header.
	bad, lastValidHash, cachedErr := s.blockDownloader.IsBadHeader(blockHash)
	if bad {
		s.logger.Warn(fmt.Sprintf("[%s] Previously known bad block", prefix), "hash", blockHash)
	} else if newPayload {
		bad, lastValidHash, cachedErr = s.blockDownloader.IsBadHeader(parentHash)
		if bad {
			s.logger.Warn(fmt.Sprintf("[%s] Previously known bad block", prefix), "hash", blockHash, "parentHash", parentHash)
			if cachedErr != "" {
				cachedErr = fmt.Sprintf("ancestor %s rejected: %s", parentHash, cachedErr)
			}
		}
	}
	if bad {
		if cachedErr == "" {
			// An earlier ReportBadHeader stored this block (or an ancestor)
			// without a validation message — the original rejection
			// category was lost. Returning the generic "previously known
			// bad block" string here strips the category that downstream
			// callers (eest's ErigonExceptionMapper, Lighthouse, etc.)
			// rely on to bucket the failure, and rewriting the cache with
			// that fallback permanently degrades the entry. Drop the
			// useless entry and fall through to re-validation so the
			// pipeline re-derives the specific error; the proper string
			// will be re-cached via ReportBadHeader on the BadBlock path
			// below (issues #21363 + #21364 Mode A).
			s.logger.Debug(fmt.Sprintf("[%s] bad-block cache hit has empty validation error; re-validating to re-derive category", prefix), "hash", blockHash)
		} else {
			s.blockDownloader.ReportBadHeader(blockHash, lastValidHash, cachedErr)
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.InvalidStatus, LatestValidHash: &lastValidHash, ValidationError: silaEngine_types.NewStringifiedErrorFromString(cachedErr)}, nil
		}
	}

	currentHeader := s.chainRW.CurrentHeader(ctx)
	// If header is already validated or has a missing parent, you can either return VALID or SYNCING.
	if newPayload {
		if header != nil && isCanonical {
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.ValidStatus, LatestValidHash: &blockHash}, nil
		}
		if shouldWait, _ := waitForResponse(50*time.Millisecond, func() (bool, error) {
			if parent == nil {
				parent = s.chainRW.GetHeaderByHash(ctx, parentHash)
			}
			return parent == nil && s.blockDownloader.Status() == silaEngine_block_downloader.Syncing, nil
		}); shouldWait {
			s.logger.Debug(fmt.Sprintf("[%s] Downloading some other PoS blocks", prefix), "hash", blockHash)
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}
	} else {
		if shouldWait, _ := waitForResponse(50*time.Millisecond, func() (bool, error) {
			return header == nil && s.blockDownloader.Status() == silaEngine_block_downloader.Syncing, nil
		}); shouldWait {
			s.logger.Debug(fmt.Sprintf("[%s] Downloading some other PoS stuff", prefix), "hash", blockHash)
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}

		// For NewPayload: if the block is already canonical and known, return VALID immediately.
		// For FCU: we must always go through HandleForkChoice so the EL head actually moves,
		// even if the requested head is a canonical ancestor (e.g. fork choice head regression).
		if newPayload && currentHeader != nil && header != nil && isCanonical {
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.ValidStatus, LatestValidHash: &blockHash}, nil
		}
	}
	waitingForExecutionReady, err := waitForResponse(500*time.Millisecond, func() (bool, error) {
		isReady, err := s.chainRW.Ready(ctx)
		return !isReady, err
	})
	if err != nil {
		return nil, err
	}
	if waitingForExecutionReady {
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
	}

	return nil, nil
}

// EngineGetPayload retrieves previously assembled payload (Validators only)
func (s *EngineServer) getPayload(ctx context.Context, payloadId uint64, version clparams.StateVersion) (*silaEngine_types.GetPayloadResponse, error) {
	if s.caplin {
		s.logger.Crit("[NewPayload] caplin is enabled")
		return nil, errCaplinEnabled
	}
	s.engineLogSpamer.RecordRequest()

	if !s.proposing {
		return nil, errors.New("execution layer not running as a proposer. enable proposer by taking out the --proposer.disable flag on startup")
	}

	if s.config.TerminalTotalDifficulty == nil {
		return nil, errors.New("not a proof-of-stake chain")
	}

	s.logger.Debug("[GetPayload] acquiring lock")
	s.lock.Lock()
	defer s.lock.Unlock()
	s.logger.Debug("[GetPayload] lock acquired")
	var assembled execmodule.AssembledBlockResult
	var err error

	execBusy, err := waitForResponse(time.Duration(s.config.SecondsPerSlot())*time.Second, func() (bool, error) {
		assembled, err = s.executionService.GetAssembledBlock(ctx, payloadId)
		if err != nil {
			return false, err
		}
		return assembled.Busy, nil
	})

	if err != nil {
		return nil, err
	}
	if execBusy {
		s.logger.Warn("Cannot build payload, execution is busy", "payloadId", payloadId)
		return nil, &silaEngine_helpers.UnknownPayloadErr
	}
	if assembled.Block == nil {
		s.logger.Warn("Payload not stored", "payloadId", payloadId)
		return nil, &silaEngine_helpers.UnknownPayloadErr
	}

	br := assembled.Block
	block := br.Block
	header := block.Header()

	if header == nil {
		s.logger.Warn("Payload build failed (nil header)", "payloadId", payloadId)
		return nil, &silaEngine_helpers.UnknownPayloadErr
	}

	ts := header.Time
	if (!s.config.IsCancun(ts) && version >= clparams.SilaDenebVersion) ||
		(s.config.IsCancun(ts) && version < clparams.SilaDenebVersion) ||
		(!s.config.IsPrague(ts) && version >= clparams.ElectraVersion) ||
		(s.config.IsPrague(ts) && version < clparams.ElectraVersion) ||
		(!s.config.IsOsaka(ts) && version >= clparams.SilaFuluVersion) ||
		(s.config.IsOsaka(ts) && version < clparams.SilaFuluVersion) ||
		(!s.config.IsAmsterdam(ts) && version >= clparams.GloasVersion) ||
		(s.config.IsAmsterdam(ts) && version < clparams.GloasVersion) {
		return nil, &rpc.UnsupportedForkError{Message: "Unsupported fork"}
	}

	payload, err := assembledBlockToPayloadResponse(br, assembled.BlockValue, version)
	if err != nil {
		return nil, err
	}

	if version == clparams.SilaFuluVersion {
		if payload.BlobsBundle == nil {
			payload.BlobsBundle = &silaEngine_types.BlobsBundle{
				Commitments: make([]hexutil.Bytes, 0),
				Blobs:       make([]hexutil.Bytes, 0),
				Proofs:      make([]hexutil.Bytes, 0),
			}
		}
		if len(payload.BlobsBundle.Commitments) != len(payload.BlobsBundle.Blobs) || len(payload.BlobsBundle.Proofs) != len(payload.BlobsBundle.Blobs)*int(params.CellsPerExtBlob) {
			return nil, fmt.Errorf("built invalid blobsBundle len(blobs)=%d len(commitments)=%d len(proofs)=%d", len(payload.BlobsBundle.Blobs), len(payload.BlobsBundle.Commitments), len(payload.BlobsBundle.Proofs))
		}
	}
	return payload, nil
}

// engineForkChoiceUpdated either states new block head or request the assembling of a new block
func (s *EngineServer) forkchoiceUpdated(ctx context.Context, forkchoiceState *silaEngine_types.ForkChoiceState, payloadAttributes *silaEngine_types.PayloadAttributes, version clparams.StateVersion,
) (*silaEngine_types.ForkChoiceUpdatedResponse, error) {
	defer engineForkchoiceUpdatedDuration.ObserveDuration(time.Now())
	if !s.consuming.Load() {
		return nil, errors.New("engine payload consumption is not enabled")
	}

	if s.caplin {
		s.logger.Crit("[NewPayload] caplin is enabled")
		return nil, errCaplinEnabled
	}

	s.engineLogSpamer.RecordRequest()
	newReqLogInfoArgs := []any{"head", forkchoiceState.HeadHash}
	if payloadAttributes != nil {
		newReqLogInfoArgs = append(newReqLogInfoArgs, "parentBeaconBlockRoot", payloadAttributes.ParentBeaconBlockRoot)
	}

	s.logger.Debug("[ForkChoiceUpdated] processing new request", newReqLogInfoArgs...)
	status, err := s.getQuickPayloadStatusIfPossible(ctx, forkchoiceState.HeadHash, 0, common.Hash{}, forkchoiceState, false)
	if err != nil {
		return nil, err
	}
	s.lock.Lock()
	defer s.lock.Unlock()

	if status == nil {
		fcuStart := time.Now()
		s.logger.Debug("[ForkChoiceUpdated] calling HandleForkChoice", "head", forkchoiceState.HeadHash)
		status, err = s.HandleForkChoice(ctx, "ForkChoiceUpdated", forkchoiceState)
		s.logger.Debug("[ForkChoiceUpdated] HandleForkChoice done", "elapsed", time.Since(fcuStart))
		if err != nil {
			if errors.Is(err, rules.ErrInvalidBlock) {
				return &silaEngine_types.ForkChoiceUpdatedResponse{
					PayloadStatus: &silaEngine_types.PayloadStatus{
						Status:          silaEngine_types.InvalidStatus,
						ValidationError: silaEngine_types.NewStringifiedError(err),
					},
				}, nil
			}
			return nil, err
		}
		s.logger.Debug("[ForkChoiceUpdated] HandleForkChoice done", "status", status.Status)

		if status.CriticalError != nil {
			return nil, status.CriticalError
		}
	} else {
		s.logger.Debug("[ForkChoiceUpdated] got quick payload status", "status", status.Status)
	}

	// silaEngine_forkchoiceUpdatedV2's Request section makes the "wrong version of
	// structure" rule independent of fork-choice sync state, so run those
	// checks before the SYNCING short-circuit below. The remaining attribute
	// checks live under "Extend point (8)" of silaEngine_forkchoiceUpdatedV1,
	// which the spec gates on the head being VALID — those run after the
	// short-circuit so a SYNCING head is not turned into -38003/-38005.
	if payloadAttributes != nil {
		if err := s.validatePayloadAttributesPreFCU(version, payloadAttributes); err != nil {
			return nil, err
		}
	}

	// No need for payload building
	if payloadAttributes == nil || status.Status != silaEngine_types.ValidStatus {
		return &silaEngine_types.ForkChoiceUpdatedResponse{PayloadStatus: status}, nil
	}

	if err := s.validatePayloadAttributesPostFCU(version, payloadAttributes); err != nil {
		return nil, err
	}

	timestamp := uint64(payloadAttributes.Timestamp)

	if !s.proposing {
		return nil, errors.New("execution layer not running as a proposer. enable proposer by taking out the --proposer.disable flag on startup")
	}

	headHeader := s.chainRW.GetHeaderByHash(ctx, forkchoiceState.HeadHash)
	if headHeader == nil && s.filters != nil {
		if sd := s.filters.LatestSD(); sd != nil {
			if overlay := sd.BlockOverlay(); overlay != nil {
				headHeader, _ = rawdb.ReadHeaderByHash(overlay, forkchoiceState.HeadHash)
			}
		}
	}
	if headHeader == nil {
		return nil, fmt.Errorf("head header not found for hash %x", forkchoiceState.HeadHash)
	}

	if headHeader.Time >= timestamp {
		s.logger.Debug("[ForkChoiceUpdated] payload time lte head time", "head", headHeader.Time, "payload", timestamp)
		return nil, &silaEngine_helpers.InvalidPayloadAttributesErr
	}

	assembleParams := &builder.Parameters{
		ParentHash:            forkchoiceState.HeadHash,
		Timestamp:             timestamp,
		PrevRandao:            payloadAttributes.PrevRandao,
		SuggestedFeeRecipient: payloadAttributes.SuggestedFeeRecipient,
	}

	if version >= clparams.CapellaVersion {
		assembleParams.Withdrawals = payloadAttributes.Withdrawals
	}

	if version >= clparams.SilaDenebVersion {
		assembleParams.ParentBeaconBlockRoot = payloadAttributes.ParentBeaconBlockRoot
	}

	if version >= clparams.GloasVersion {
		assembleParams.SlotNumber = (*uint64)(payloadAttributes.SlotNumber)
		assembleParams.TargetGasLimit = (*uint64)(payloadAttributes.TargetGasLimit)
	}

	var assembled execmodule.AssembleBlockResult
	// Wait for the execution service to be ready to assemble a block. Wait a full slot duration (12 seconds) to ensure that the execution service is not busy.
	// Blocks are important and 0.5 seconds is not enough to wait for the execution service to be ready.
	execBusy, err := waitForResponse(time.Duration(s.config.SecondsPerSlot())*time.Second, func() (bool, error) {
		assembled, err = s.executionService.AssembleBlock(ctx, assembleParams)
		if err != nil {
			return false, err
		}
		return assembled.Busy, nil
	})
	if err != nil {
		return nil, err
	}
	if execBusy {
		s.logger.Warn("[ForkChoiceUpdated] Execution Service busy, could not fulfil Assemble Block request", "parentHash", forkchoiceState.HeadHash)
		return &silaEngine_types.ForkChoiceUpdatedResponse{PayloadStatus: &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, PayloadId: nil}, nil
	}
	return &silaEngine_types.ForkChoiceUpdatedResponse{
		PayloadStatus: &silaEngine_types.PayloadStatus{
			Status:          silaEngine_types.ValidStatus,
			LatestValidHash: &forkchoiceState.HeadHash,
		},
		PayloadId: silaEngine_types.ConvertPayloadId(assembled.PayloadID),
	}, nil
}

func (s *EngineServer) getPayloadBodiesByHash(ctx context.Context, request []common.Hash) ([]*silaEngine_types.ExecutionPayloadBody, error) {
	if len(request) > 1024 {
		return nil, &silaEngine_helpers.TooLargeRequestErr
	}
	s.engineLogSpamer.RecordRequest()

	bodies, err := s.chainRW.GetBodiesByHashes(ctx, request)
	if err != nil {
		return nil, err
	}

	resp := make([]*silaEngine_types.ExecutionPayloadBody, len(bodies))
	for i, body := range bodies {
		resp[i] = extractPayloadBodyFromBody(body)
	}
	return resp, nil
}

func extractPayloadBodyFromBody(body *types.RawBody) *silaEngine_types.ExecutionPayloadBody {
	if body == nil {
		return nil
	}

	bdTxs := make([]hexutil.Bytes, len(body.Transactions))
	for idx := range body.Transactions {
		bdTxs[idx] = body.Transactions[idx]
	}

	ret := &silaEngine_types.ExecutionPayloadBody{Transactions: bdTxs, Withdrawals: body.Withdrawals}
	return ret
}

func (s *EngineServer) getPayloadBodiesByRange(ctx context.Context, start, count uint64) ([]*silaEngine_types.ExecutionPayloadBody, error) {
	if start == 0 || count == 0 {
		return nil, &rpc.InvalidParamsError{Message: fmt.Sprintf("invalid start or count, start: %v count: %v", start, count)}
	}
	if count > 1024 {
		return nil, &silaEngine_helpers.TooLargeRequestErr
	}
	bodies, err := s.chainRW.GetBodiesByRange(ctx, start, count)
	if err != nil {
		return nil, err
	}

	resp := make([]*silaEngine_types.ExecutionPayloadBody, len(bodies))
	for idx, body := range bodies {
		resp[idx] = extractPayloadBodyFromBody(body)
	}
	return resp, nil
}

func compareCapabilities(from []string, to []string) []string {
	result := make([]string, 0)
	for _, f := range from {
		if !slices.Contains(to, f) {
			result = append(result, f)
		}
	}

	return result
}

func (e *EngineServer) HandleNewPayload(
	ctx context.Context,
	logPrefix string,
	block *types.Block,
	versionedHashes []common.Hash,
	blockAccessListBytes []byte,
) (*silaEngine_types.PayloadStatus, error) {
	e.engineLogSpamer.RecordRequest()

	header := block.Header()
	headerNumber := header.Number.Uint64()
	headerHash := block.Hash()

	e.logger.Info(fmt.Sprintf("[%s] Handling new payload", logPrefix), "height", headerNumber, "hash", headerHash)

	if headerNumber == 0 {
		return nil, errors.New("new payload cannot be used for genesis")
	}

	currentHeader := e.chainRW.CurrentHeader(ctx)
	var currentHeadNumber *uint64
	if currentHeader != nil {
		currentHeadNumber = new(uint64)
		*currentHeadNumber = currentHeader.Number.Uint64()
	}
	parent := e.chainRW.GetHeader(ctx, header.ParentHash, headerNumber-1)
	if parent == nil {
		e.logger.Debug(fmt.Sprintf("[%s] New payload: need to download parent", logPrefix), "height", headerNumber, "hash", headerHash, "parentHash", header.ParentHash)
		if e.test {
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}

		if !e.blockDownloader.StartDownloading(header.ParentHash, block, silaEngine_block_downloader.NewPayloadTrigger) {
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}

		if currentHeadNumber != nil {
			// wait for the slot duration for full download
			waitTime := time.Duration(e.config.SecondsPerSlot()) * time.Second
			// We try waiting until we finish downloading the PoS blocks if the distance from the head is enough,
			// so that we will perform full validation.
			var respondSyncing bool
			if _, _ = waitForResponse(waitTime, func() (bool, error) {
				status := e.blockDownloader.Status()
				respondSyncing = status != silaEngine_block_downloader.Synced
				// no point in waiting if the downloader is no longer syncing (e.g. it's dropped the download request)
				return status == silaEngine_block_downloader.Syncing, nil
			}); respondSyncing {
				return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
			}
			status, _, latestValidHash, err := e.chainRW.ValidateChain(ctx, headerHash, headerNumber)
			if err != nil {
				missingBlkHash, isMissingChainErr := execmodule.GetBlockHashFromMissingSegmentError(err)
				if isMissingChainErr {
					e.logger.Debug(fmt.Sprintf("[%s] New payload: need to download missing segment", logPrefix), "height", headerNumber, "hash", headerHash, "missingBlkHash", missingBlkHash)
					if e.test {
						return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
					}
					if e.blockDownloader.StartDownloading(missingBlkHash, block, silaEngine_block_downloader.SegmentRecoveryTrigger) {
						e.logger.Warn(fmt.Sprintf("[%s] New payload: need to recover missing segment", logPrefix), "height", headerNumber, "hash", headerHash, "missingBlkHash", missingBlkHash)
					}
					return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
				}
				return nil, err
			}

			if status == execmodule.ExecutionStatusBusy || status == execmodule.ExecutionStatusTooFarAway {
				e.logger.Debug(fmt.Sprintf("[%s] New payload: Client is still syncing", logPrefix))
				return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
			} else {
				return &silaEngine_types.PayloadStatus{Status: silaEngine_types.ValidStatus, LatestValidHash: &latestValidHash}, nil
			}
		} else {
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}
	}

	var bals [][]byte
	if len(blockAccessListBytes) > 0 || block.BlockAccessListHash() != nil {
		bals = [][]byte{blockAccessListBytes}
	}
	if err := e.chainRW.InsertBlocks(ctx, []*types.Block{block}, bals); err != nil {
		if errors.Is(err, types.ErrBlockExceedsMaxRlpSize) {
			return &silaEngine_types.PayloadStatus{
				Status:          silaEngine_types.InvalidStatus,
				ValidationError: silaEngine_types.NewStringifiedError(err),
			}, nil
		}
		return nil, err
	}

	if math.AbsoluteDifference(*currentHeadNumber, headerNumber) >= e.maxReorgDepth {
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.AcceptedStatus}, nil
	}

	e.logger.Debug(fmt.Sprintf("[%s] New payload begin verification", logPrefix))
	status, validationErr, latestValidHash, err := e.chainRW.ValidateChain(ctx, headerHash, headerNumber)
	e.logger.Debug(fmt.Sprintf("[%s] New payload verification ended", logPrefix), "status", status.String(), "err", err)
	if err != nil {
		missingBlkHash, isMissingChainErr := execmodule.GetBlockHashFromMissingSegmentError(err)
		if isMissingChainErr {
			e.logger.Debug(fmt.Sprintf("[%s] New payload: need to download missing segment", logPrefix), "height", headerNumber, "hash", headerHash, "missingBlkHash", missingBlkHash)
			if e.test {
				return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
			}
			if e.blockDownloader.StartDownloading(missingBlkHash, block, silaEngine_block_downloader.SegmentRecoveryTrigger) {
				e.logger.Warn(fmt.Sprintf("[%s] New payload: need to recover missing segment", logPrefix), "height", headerNumber, "hash", headerHash, "missingBlkHash", missingBlkHash)
			}
			return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
		}
		return nil, err
	}

	if status == execmodule.ExecutionStatusBadBlock {
		e.blockDownloader.ReportBadHeader(block.Hash(), latestValidHash, common.Deref(validationErr))
	}

	resp := &silaEngine_types.PayloadStatus{
		Status:          convertGrpcStatusToEngineStatus(status),
		LatestValidHash: &latestValidHash,
	}
	if validationErr != nil {
		resp.ValidationError = silaEngine_types.NewStringifiedErrorFromString(*validationErr)
	}

	return resp, nil
}

func convertGrpcStatusToEngineStatus(status execmodule.ExecutionStatus) silaEngine_types.EngineStatus {
	switch status {
	case execmodule.ExecutionStatusSuccess:
		return silaEngine_types.ValidStatus
	case execmodule.ExecutionStatusMissingSegment:
		return silaEngine_types.AcceptedStatus
	case execmodule.ExecutionStatusTooFarAway:
		return silaEngine_types.AcceptedStatus
	case execmodule.ExecutionStatusBadBlock:
		return silaEngine_types.InvalidStatus
	case execmodule.ExecutionStatusBusy:
		return silaEngine_types.SyncingStatus
	}
	panic(fmt.Sprintf("unhandled execution status: %d", status))
}

// assembledBlockToPayloadResponse converts a native assembled block to an engine-API payload response.
func assembledBlockToPayloadResponse(br *types.BlockWithReceipts, blockValue *uint256.Int, version clparams.StateVersion) (*silaEngine_types.GetPayloadResponse, error) {
	block := br.Block
	header := block.Header()

	encodedTxs, err := types.MarshalTransactionsBinary(block.Transactions())
	if err != nil {
		return nil, err
	}
	txs := make([]hexutil.Bytes, len(encodedTxs))
	for i, tx := range encodedTxs {
		txs[i] = tx
	}

	bloom := header.Bloom
	ep := &silaEngine_types.ExecutionPayload{
		ParentHash:    header.ParentHash,
		FeeRecipient:  header.Coinbase,
		StateRoot:     header.Root,
		ReceiptsRoot:  header.ReceiptHash,
		LogsBloom:     bloom[:],
		PrevRandao:    header.MixDigest,
		BlockNumber:   hexutil.Uint64(header.Number.Uint64()),
		GasLimit:      hexutil.Uint64(header.GasLimit),
		GasUsed:       hexutil.Uint64(header.GasUsed),
		Timestamp:     hexutil.Uint64(header.Time),
		ExtraData:     header.Extra,
		BaseFeePerGas: (*hexutil.Big)(header.BaseFee.ToBig()),
		BlockHash:     block.Hash(),
		Transactions:  txs,
	}
	if block.Withdrawals() != nil {
		ep.Withdrawals = block.Withdrawals()
	}
	if header.BlobGasUsed != nil {
		bgu := hexutil.Uint64(*header.BlobGasUsed)
		ep.BlobGasUsed = &bgu
	}
	if header.ExcessBlobGas != nil {
		ebg := hexutil.Uint64(*header.ExcessBlobGas)
		ep.ExcessBlobGas = &ebg
	}
	if header.SlotNumber != nil {
		sn := hexutil.Uint64(*header.SlotNumber)
		ep.SlotNumber = &sn
	}
	if header.BlockAccessListHash != nil && br.BlockAccessList != nil {
		encoded, encErr := types.EncodeBlockAccessListBytes(br.BlockAccessList)
		if encErr == nil {
			bal := hexutil.Bytes(encoded)
			ep.BlockAccessList = &bal
		}
	}

	blobsBundle, err := silaEngine_types.BlobsBundleFromTransactions(block.Transactions())
	if err != nil {
		return nil, err
	}

	var executionRequests []hexutil.Bytes
	if version >= clparams.ElectraVersion {
		if br.Requests == nil {
			return nil, errors.New("missing execution requests for Electra+ payload")
		}
		executionRequests = make([]hexutil.Bytes, 0, len(br.Requests))
		for _, r := range br.Requests {
			executionRequests = append(executionRequests, r.Encode())
		}
	}

	return &silaEngine_types.GetPayloadResponse{
		ExecutionPayload:  ep,
		BlockValue:        (*hexutil.Big)(blockValue.ToBig()),
		BlobsBundle:       blobsBundle,
		ExecutionRequests: executionRequests,
	}, nil
}

func (e *EngineServer) HandleForkChoice(
	ctx context.Context,
	logPrefix string,
	forkChoice *silaEngine_types.ForkChoiceState,
) (*silaEngine_types.PayloadStatus, error) {
	e.engineLogSpamer.RecordRequest()

	headerHash := forkChoice.HeadHash

	e.logger.Debug(fmt.Sprintf("[%s] Handling fork choice", logPrefix), "headerHash", headerHash)
	headerNumber, err := e.chainRW.HeaderNumber(ctx, headerHash)
	if err != nil {
		return nil, err
	}

	// We do not have header, download.
	if headerNumber == nil {
		e.logger.Debug(fmt.Sprintf("[%s] Fork choice: need to download header with hash %x", logPrefix, headerHash))
		if !e.test {
			e.blockDownloader.StartDownloading(headerHash, nil, silaEngine_block_downloader.FcuTrigger)
		}
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
	}

	// Header itself may already be in the snapshots, if CL starts off at much earlier state than Erigon
	header := e.chainRW.GetHeader(ctx, headerHash, *headerNumber)
	if header == nil {
		e.logger.Debug(fmt.Sprintf("[%s] Fork choice: need to download header with hash %x", logPrefix, headerHash))
		if !e.test {
			e.blockDownloader.StartDownloading(headerHash, nil, silaEngine_block_downloader.FcuTrigger)
		}

		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
	}

	// Call forkchoice here
	status, validationErr, latestValidHash, err := e.chainRW.UpdateForkChoice(ctx, forkChoice.HeadHash, forkChoice.SafeBlockHash, forkChoice.FinalizedBlockHash)
	if err != nil {
		return nil, err
	}
	if status == execmodule.ExecutionStatusInvalidForkchoice {
		return nil, &silaEngine_helpers.InvalidForkchoiceStateErr
	}
	if status == execmodule.ExecutionStatusReorgTooDeep {
		return nil, &silaEngine_helpers.ReorgTooDeepErr
	}
	if status == execmodule.ExecutionStatusBusy {
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.SyncingStatus}, nil
	}
	if status == execmodule.ExecutionStatusBadBlock {
		return &silaEngine_types.PayloadStatus{Status: silaEngine_types.InvalidStatus, ValidationError: silaEngine_types.NewStringifiedErrorFromString("Invalid chain after execution")}, nil
	}
	payloadStatus := &silaEngine_types.PayloadStatus{
		Status:          convertGrpcStatusToEngineStatus(status),
		LatestValidHash: &latestValidHash,
	}

	if validationErr != nil {
		payloadStatus.ValidationError = silaEngine_types.NewStringifiedErrorFromString(*validationErr)
	}
	return payloadStatus, nil
}

func (e *EngineServer) SetConsuming(consuming bool) {
	e.consuming.Store(consuming)
}

func (e *EngineServer) getBlobs(ctx context.Context, blobHashes []common.Hash, version clparams.StateVersion) (any, error) {
	if len(blobHashes) > 128 {
		return nil, &silaEngine_helpers.TooLargeRequestErr
	}
	if e.blobGetter == nil {
		return nil, txpool.ErrPoolDisabled
	}
	bundles := e.blobGetter.GetBlobs(blobHashes)
	logLine := []string{}

	if len(blobHashes) != len(bundles) {
		log.Warn("[GetBlobs] txpool returned unexpected number of blobs and proofs in response, returning nil blobs list")
		return nil, nil
	}

	switch version {
	case clparams.SilaFuluVersion: // GetBlobsV3
		ret := make([]*silaEngine_types.BlobAndProofV2, len(blobHashes))
		for i, bb := range bundles {
			logHead := fmt.Sprintf("\n%x: ", blobHashes[i])
			if len(bb.Blob) == 0 {
				logLine = append(logLine, logHead, "nil")
			} else if len(bb.Proofs) != int(params.CellsPerExtBlob) {
				logLine = append(logLine, logHead, fmt.Sprintf("pre-Fusaka proofs, len(proof)=%d", len(bb.Proofs)))
			} else {
				ret[i] = &silaEngine_types.BlobAndProofV2{Blob: bb.Blob, CellProofs: make([]hexutil.Bytes, params.CellsPerExtBlob)}
				for c := range params.CellsPerExtBlob {
					ret[i].CellProofs[c] = bb.Proofs[c][:]
				}
				logLine = append(logLine, logHead, fmt.Sprintf("OK, len(blob)=%d", len(bb.Blob)))
			}
		}
		e.logger.Debug("[GetBlobsV3]", "Responses", logLine)
		return ret, nil
	case clparams.ElectraVersion: // GetBlobsV2
		ret := make([]*silaEngine_types.BlobAndProofV2, len(blobHashes))
		for i, bb := range bundles {
			logHead := fmt.Sprintf("\n%x: ", blobHashes[i])
			if len(bb.Blob) == 0 {
				// silaEngine_getBlobsV2 MUST return null in case of any missing or older version blobs
				ret = nil
				logLine = append(logLine, logHead, "nil")
				break
			} else if len(bb.Proofs) != int(params.CellsPerExtBlob) {
				// silaEngine_getBlobsV2 MUST return null in case of any missing or older version blobs
				ret = nil
				logLine = append(logLine, logHead, fmt.Sprintf("pre-Fusaka proofs, len(proof)=%d", len(bb.Proofs)))
				break
			} else {
				ret[i] = &silaEngine_types.BlobAndProofV2{Blob: bb.Blob, CellProofs: make([]hexutil.Bytes, params.CellsPerExtBlob)}
				for c := range params.CellsPerExtBlob {
					ret[i].CellProofs[c] = bb.Proofs[c][:]
				}
				logLine = append(logLine, logHead, fmt.Sprintf("OK, len(blob)=%d", len(bb.Blob)))
			}
		}
		e.logger.Debug("[GetBlobsV2]", "Responses", logLine)
		return ret, nil
	case clparams.SilaDenebVersion: // GetBlobsV1
		ret := make([]*silaEngine_types.BlobAndProofV1, len(blobHashes))
		for i, bb := range bundles {
			logHead := fmt.Sprintf("\n%x: ", blobHashes[i])
			if len(bb.Blob) == 0 {
				logLine = append(logLine, logHead, "nil")
			} else if len(bb.Proofs) != 1 {
				logLine = append(logLine, logHead, fmt.Sprintf("post-Fusaka proofs, len(proof)=%d", len(bb.Proofs)))
			} else {
				ret[i] = &silaEngine_types.BlobAndProofV1{Blob: bb.Blob, Proof: bb.Proofs[0][:]}
				logLine = append(logLine, logHead, fmt.Sprintf("OK, len(blob)=%d len(proof)=%d ", len(bb.Blob), len(bb.Proofs[0])))
			}
		}
		e.logger.Debug("[GetBlobsV1]", "Responses", logLine)
		return ret, nil
	default:
		return nil, nil
	}
}

func waitForResponse(maxWait time.Duration, waitCondnF func() (bool, error)) (bool, error) {
	shouldWait, err := waitCondnF()
	if err != nil || !shouldWait {
		return false, err
	}
	checkInterval := 10 * time.Millisecond
	maxChecks := int64(maxWait) / int64(checkInterval)
	for range maxChecks {
		time.Sleep(checkInterval)
		shouldWait, err = waitCondnF()
		if err != nil || !shouldWait {
			return shouldWait, err
		}
	}
	return true, nil
}
