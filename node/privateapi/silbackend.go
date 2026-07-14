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

package privateapi

import (
	"bytes"
	"context"
	"errors"
	"math"

	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/version"
	"github.com/sila-chain/sila-erigon/execution/builder"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol"
	"github.com/sila-chain/sila-erigon/execution/protocol/aa"
	"github.com/sila-chain/sila-erigon/execution/rlp"
	"github.com/sila-chain/sila-erigon/execution/stagedsync/stages"
	"github.com/sila-chain/sila-erigon/execution/state"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
	"github.com/sila-chain/sila-erigon/execution/vm"
	"github.com/sila-chain/sila-erigon/execution/vm/savmtypes"
	"github.com/sila-chain/sila-erigon/node/direct"
	"github.com/sila-chain/sila-erigon/node/gointerfaces"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/remoteproto"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/typesproto"
	"github.com/sila-chain/sila-erigon/node/shards"
	"github.com/sila-chain/sila-erigon/polygon/bridge"
)

// SilBackendAPIVersion
// 2.0.0 - move all mining-related methods to 'txpool/mining' server
// 2.1.0 - add NetPeerCount function
// 2.2.0 - add NodesInfo function
// 3.0.0 - adding PoS interfaces
// 3.1.0 - add Subscribe to logs
// 3.2.0 - add EngineGetBlobsBundleV1k
// 3.3.0 - merge EngineGetBlobsBundleV1 into EngineGetPayload
var SilBackendAPIVersion = &typesproto.VersionReply{Major: 3, Minor: 3, Patch: 0}

type SilBackendServer struct {
	remoteproto.UnimplementedSILBACKENDServer // must be embedded to have forward compatible implementations.

	ctx                   context.Context
	sil                   SilBackend
	notifications         *shards.Notifications
	db                    kv.TemporalRoDB
	blockReader           dbservices.FullBlockReader
	bridgeStore           bridge.Store
	latestBlockBuiltStore *builder.LatestBlockBuiltStore

	logsFilter     *LogsFilterAggregator
	receiptsFilter *ReceiptsFilterAggregator
	logger         log.Logger
	chainConfig    *chain.Config
}

type SilBackend interface {
	Silerbase() (common.Address, error)
	NetVersion() (uint64, error)
	NetPeerCount() (uint64, error)
	NodesInfo(limit int) (*remoteproto.NodesInfoReply, error)
	Peers(ctx context.Context) (*remoteproto.PeersReply, error)
	AddPeer(ctx context.Context, url *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error)
	RemovePeer(ctx context.Context, url *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error)
	AddTrustedPeer(ctx context.Context, url *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error)
	RemoveTrustedPeer(ctx context.Context, url *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error)
	SetHead(ctx context.Context, targetBlock uint64) error
}

func NewSilBackendServer(ctx context.Context, sil SilBackend, db kv.TemporalRwDB, notifications *shards.Notifications, blockReader dbservices.FullBlockReader,
	bridgeStore bridge.Store, logger log.Logger, latestBlockBuiltStore *builder.LatestBlockBuiltStore, chainConfig *chain.Config,
) *SilBackendServer {
	s := &SilBackendServer{
		ctx:                   ctx,
		sil:                   sil,
		notifications:         notifications,
		db:                    db,
		blockReader:           blockReader,
		bridgeStore:           bridgeStore,
		logsFilter:            NewLogsFilterAggregator(notifications.Events),
		receiptsFilter:        NewReceiptsFilterAggregator(notifications.Events),
		logger:                logger,
		latestBlockBuiltStore: latestBlockBuiltStore,
		chainConfig:           chainConfig,
	}

	ch, clean := s.notifications.Events.AddLogsSubscription()
	go func() {
		var err error
		defer clean()
		defer func() {
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					logger.Warn("[rpc] terminated subscription to `logs` events", "reason", err)
				}
			}
		}()
		for {
			select {
			case <-s.ctx.Done():
				err = s.ctx.Err()
				return
			case logs := <-ch:
				s.logsFilter.distributeLogs(logs)
			}
		}
	}()

	rch, rclean := s.notifications.Events.AddReceiptsSubscription()
	go func() {
		var err error
		defer rclean()
		defer func() {
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					logger.Warn("[rpc] terminated subscription to `receipts` events", "reason", err)
				}
			}
		}()
		for {
			select {
			case <-s.ctx.Done():
				err = s.ctx.Err()
				return
			case receipts := <-rch:
				s.receiptsFilter.distributeReceipts(receipts)
			}
		}
	}()

	return s
}

func (s *SilBackendServer) Version(context.Context, *emptypb.Empty) (*typesproto.VersionReply, error) {
	return SilBackendAPIVersion, nil
}

func (s *SilBackendServer) Syncing(ctx context.Context, _ *emptypb.Empty) (*remoteproto.SyncingReply, error) {
	highestBlock := s.notifications.LastNewBlockSeen.Load()
	frozenBlocks := s.blockReader.FrozenBlocks()

	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	currentBlock, err := stages.GetStageProgress(tx, stages.Execution)
	if err != nil {
		return nil, err
	}

	if highestBlock < frozenBlocks {
		highestBlock = frozenBlocks
	}

	reply := &remoteproto.SyncingReply{
		CurrentBlock:     currentBlock,
		FrozenBlocks:     frozenBlocks,
		LastNewBlockSeen: highestBlock,
		Syncing:          true,
	}

	// Maybe it is still downloading snapshots. Impossible to determine the highest block.
	if highestBlock == 0 {
		return reply, nil
	}

	// If the distance between the current block and the highest block is less than the reorg range, we are not syncing. abs(highestBlock - currentBlock) < reorgRange
	reorgRange := 8
	if math.Abs(float64(highestBlock)-float64(currentBlock)) < float64(reorgRange) {
		reply.Syncing = false
		return reply, nil
	}

	reply.Stages = make([]*remoteproto.SyncingReply_StageProgress, len(stages.AllStages))
	for i, stage := range stages.AllStages {
		progress, err := stages.GetStageProgress(tx, stage)
		if err != nil {
			return nil, err
		}
		reply.Stages[i] = &remoteproto.SyncingReply_StageProgress{}
		reply.Stages[i].StageName = string(stage)
		reply.Stages[i].BlockNumber = progress
	}

	return reply, nil
}

func (s *SilBackendServer) PendingBlock(ctx context.Context, _ *emptypb.Empty) (*remoteproto.PendingBlockReply, error) {
	pendingBlock := s.latestBlockBuiltStore.BlockBuilt()
	if pendingBlock == nil {
		tx, err := s.db.BeginRo(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		// use latest
		pendingBlock, err = s.blockReader.CurrentBlock(tx)
		if err != nil {
			return nil, err
		}
	}

	blockRlp, err := rlp.EncodeToBytes(pendingBlock)
	if err != nil {
		return nil, err
	}

	return &remoteproto.PendingBlockReply{BlockRlp: blockRlp}, nil
}

func (s *SilBackendServer) Silerbase(_ context.Context, _ *remoteproto.SilerbaseRequest) (*remoteproto.SilerbaseReply, error) {
	out := &remoteproto.SilerbaseReply{Address: gointerfaces.ConvertAddressToH160(common.Address{})}

	base, err := s.sil.Silerbase()
	if err != nil {
		return out, err
	}

	out.Address = gointerfaces.ConvertAddressToH160(base)
	return out, nil
}

func (s *SilBackendServer) NetVersion(_ context.Context, _ *remoteproto.NetVersionRequest) (*remoteproto.NetVersionReply, error) {
	id, err := s.sil.NetVersion()
	if err != nil {
		return &remoteproto.NetVersionReply{}, err
	}
	return &remoteproto.NetVersionReply{Id: id}, nil
}

func (s *SilBackendServer) NetPeerCount(_ context.Context, _ *remoteproto.NetPeerCountRequest) (*remoteproto.NetPeerCountReply, error) {
	id, err := s.sil.NetPeerCount()
	if err != nil {
		return &remoteproto.NetPeerCountReply{}, err
	}
	return &remoteproto.NetPeerCountReply{Count: id}, nil
}

func (s *SilBackendServer) Subscribe(r *remoteproto.SubscribeRequest, subscribeServer remoteproto.SILBACKEND_SubscribeServer) (err error) {
	s.logger.Debug("[rpc] new subscription to `newHeaders` events")
	ch, clean := s.notifications.Events.AddHeaderSubscription()
	defer clean()
	newSnCh, newSnClean := s.notifications.Events.AddNewSnapshotSubscription()
	defer newSnClean()
	defer func() {
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("[rpc] terminated subscription to `newHeaders` events", "reason", err)
			}
		}
	}()
	_ = subscribeServer.Send(&remoteproto.SubscribeReply{Type: remoteproto.Event_NEW_SNAPSHOT})
	for {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-subscribeServer.Context().Done():
			return subscribeServer.Context().Err()
		case headersRlp := <-ch:
			for _, headerRlp := range headersRlp {
				if err = subscribeServer.Send(&remoteproto.SubscribeReply{
					Type: remoteproto.Event_HEADER,
					Data: headerRlp,
				}); err != nil {
					return err
				}
			}
		case <-newSnCh:
			if err = subscribeServer.Send(&remoteproto.SubscribeReply{Type: remoteproto.Event_NEW_SNAPSHOT}); err != nil {
				return err
			}
		}
	}
}

func (s *SilBackendServer) ProtocolVersion(_ context.Context, _ *remoteproto.ProtocolVersionRequest) (*remoteproto.ProtocolVersionReply, error) {
	return &remoteproto.ProtocolVersionReply{Id: direct.SIL68}, nil
}

func (s *SilBackendServer) ClientVersion(_ context.Context, _ *remoteproto.ClientVersionRequest) (*remoteproto.ClientVersionReply, error) {
	return &remoteproto.ClientVersionReply{NodeName: common.MakeName("erigon", version.VersionNoMeta)}, nil
}

func (s *SilBackendServer) TxnLookup(ctx context.Context, req *remoteproto.TxnLookupRequest) (*remoteproto.TxnLookupReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	blockNum, txNum, ok, err := s.blockReader.TxnLookup(ctx, tx, gointerfaces.ConvertH256ToHash(req.TxnHash))
	if err != nil {
		return nil, err
	}
	if !ok {
		// Not a perfect solution, assumes there are no transactions in block 0
		return &remoteproto.TxnLookupReply{BlockNumber: 0, TxNumber: txNum}, nil
	}
	return &remoteproto.TxnLookupReply{BlockNumber: blockNum, TxNumber: txNum}, nil
}

func (s *SilBackendServer) Block(ctx context.Context, req *remoteproto.BlockRequest) (*remoteproto.BlockReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var blockHash common.Hash
	var blockHeight = req.BlockHeight
	if req.BlockHash != nil {
		blockHash = gointerfaces.ConvertH256ToHash(req.BlockHash)
	} else if req.BlockHeight > 0 {
		// If height is provided but hash is not, get the canonical hash
		var ok bool
		blockHash, ok, err = s.blockReader.CanonicalHash(ctx, tx, blockHeight)
		if err != nil {
			return nil, err
		}
		if !ok {
			return &remoteproto.BlockReply{}, nil
		}
	}

	block, senders, err := s.blockReader.BlockWithSenders(ctx, tx, blockHash, blockHeight)
	if err != nil {
		return nil, err
	}

	if block == nil {
		return &remoteproto.BlockReply{}, nil
	}

	blockRlp, err := rlp.EncodeToBytes(block)
	if err != nil {
		return nil, err
	}

	sendersBytes := make([]byte, 20*len(senders))
	for i, sender := range senders {
		copy(sendersBytes[i*20:], sender[:])
	}
	return &remoteproto.BlockReply{BlockRlp: blockRlp, Senders: sendersBytes}, nil
}

func (s *SilBackendServer) CanonicalBodyForStorage(ctx context.Context, req *remoteproto.CanonicalBodyForStorageRequest) (*remoteproto.CanonicalBodyForStorageReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	bd, err := s.blockReader.CanonicalBodyForStorage(ctx, tx, req.BlockNumber)
	if err != nil {
		return nil, err
	}
	if bd == nil {
		return &remoteproto.CanonicalBodyForStorageReply{}, nil
	}
	b := bytes.Buffer{}
	if err := bd.EncodeRLP(&b); err != nil {
		return nil, err
	}
	return &remoteproto.CanonicalBodyForStorageReply{Body: b.Bytes()}, nil
}

func (s *SilBackendServer) CanonicalHash(ctx context.Context, req *remoteproto.CanonicalHashRequest) (*remoteproto.CanonicalHashReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	hash, ok, err := s.blockReader.CanonicalHash(ctx, tx, req.BlockNumber)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return &remoteproto.CanonicalHashReply{Hash: gointerfaces.ConvertHashToH256(hash)}, nil
}

func (s *SilBackendServer) HeaderNumber(ctx context.Context, req *remoteproto.HeaderNumberRequest) (*remoteproto.HeaderNumberReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	headerNum, err := s.blockReader.HeaderNumber(ctx, tx, gointerfaces.ConvertH256ToHash(req.Hash))
	if err != nil {
		return nil, err
	}

	if headerNum == nil {
		return &remoteproto.HeaderNumberReply{}, nil
	}
	return &remoteproto.HeaderNumberReply{Number: headerNum}, nil
}

func (s *SilBackendServer) NodeInfo(_ context.Context, r *remoteproto.NodesInfoRequest) (*remoteproto.NodesInfoReply, error) {
	nodesInfo, err := s.sil.NodesInfo(int(r.Limit))
	if err != nil {
		return nil, err
	}
	return nodesInfo, nil
}

func (s *SilBackendServer) Peers(ctx context.Context, _ *emptypb.Empty) (*remoteproto.PeersReply, error) {
	return s.sil.Peers(ctx)
}

func (s *SilBackendServer) AddPeer(ctx context.Context, req *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error) {
	return s.sil.AddPeer(ctx, req)
}

func (s *SilBackendServer) RemovePeer(ctx context.Context, req *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error) {
	return s.sil.RemovePeer(ctx, req)
}

func (s *SilBackendServer) AddTrustedPeer(ctx context.Context, req *remoteproto.AddPeerRequest) (*remoteproto.AddPeerReply, error) {
	return s.sil.AddTrustedPeer(ctx, req)
}

func (s *SilBackendServer) RemoveTrustedPeer(ctx context.Context, req *remoteproto.RemovePeerRequest) (*remoteproto.RemovePeerReply, error) {
	return s.sil.RemoveTrustedPeer(ctx, req)
}

func (s *SilBackendServer) SetHead(ctx context.Context, req *remoteproto.SetHeadRequest) (*remoteproto.SetHeadReply, error) {
	if err := s.sil.SetHead(ctx, req.BlockNumber); err != nil {
		return nil, err
	}
	return &remoteproto.SetHeadReply{}, nil
}

func (s *SilBackendServer) SubscribeLogs(server remoteproto.SILBACKEND_SubscribeLogsServer) (err error) {
	if s.logsFilter != nil {
		return s.logsFilter.subscribeLogs(server)
	}
	return errors.New("no logs filter available")
}

func (s *SilBackendServer) SubscribeReceipts(server remoteproto.SILBACKEND_SubscribeReceiptsServer) (err error) {
	if s.receiptsFilter != nil {
		return s.receiptsFilter.subscribeReceipts(server)
	}
	return errors.New("no receipts filter available")
}

func (s *SilBackendServer) BorTxnLookup(ctx context.Context, req *remoteproto.BorTxnLookupRequest) (*remoteproto.BorTxnLookupReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	blockNum, ok, err := s.bridgeStore.EventTxnToBlockNum(ctx, gointerfaces.ConvertH256ToHash(req.BorTxHash))
	if err != nil {
		return nil, err
	}
	return &remoteproto.BorTxnLookupReply{
		BlockNumber: blockNum,
		Present:     ok,
	}, nil
}

func (s *SilBackendServer) BorEvents(ctx context.Context, req *remoteproto.BorEventsRequest) (*remoteproto.BorEventsReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	events, err := s.bridgeStore.EventsByBlock(ctx, gointerfaces.ConvertH256ToHash(req.BlockHash), req.BlockNum)
	if err != nil {
		return nil, err
	}

	eventsRaw := make([][]byte, len(events))
	for i, event := range events {
		eventsRaw[i] = event
	}

	return &remoteproto.BorEventsReply{
		EventRlps: eventsRaw,
	}, nil
}

func (s *SilBackendServer) AAValidation(ctx context.Context, req *remoteproto.AAValidationRequest) (*remoteproto.AAValidationReply, error) {
	tx, err := s.db.BeginTemporalRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	currentBlock, err := s.blockReader.CurrentBlock(tx)
	if err != nil {
		return nil, err
	}
	header := currentBlock.HeaderNoCopy()

	aaTxn := types.FromProto(req.Tx)
	txNumsReader := s.blockReader.TxnumReader()
	maxTxNum, err := txNumsReader.Max(ctx, tx, header.Number.Uint64())
	if err != nil {
		return nil, err
	}

	ibs := state.New(state.NewHistoryReaderV3(tx, maxTxNum))

	blockContext := protocol.NewSAVMBlockContext(header, protocol.GetHashFn(header, nil), nil, accounts.ZeroAddress, s.chainConfig)

	senderCodeSize, err := ibs.GetCodeSize(aaTxn.SenderAddress)
	if err != nil {
		return nil, err
	}

	validationTracer := aa.NewValidationRulesTracer(aaTxn.SenderAddress, senderCodeSize != 0)
	savm := vm.NewSAVM(blockContext, savmtypes.TxContext{}, ibs, s.chainConfig, vm.Config{Tracer: validationTracer.Hooks(), ReadOnly: true})
	ibs.SetHooks(validationTracer.Hooks())

	vmConfig := savm.Config()
	rules := savm.ChainRules()
	hasSIP3860 := vmConfig.HasSip3860(rules)

	preTxCost, err := aaTxn.PreTransactionGasCost(rules, hasSIP3860)
	if err != nil {
		return nil, err
	}

	totalGasLimit := preTxCost + aaTxn.ValidationGasLimit + aaTxn.PaymasterValidationGasLimit + aaTxn.GasLimit + aaTxn.PostOpGasLimit
	_, _, err = aa.ValidateAATransaction(aaTxn, ibs, new(protocol.GasPool).AddGas(totalGasLimit), header, savm, s.chainConfig)
	if err != nil {
		log.Info("RIP-7560 validation err", "err", err.Error())
		return &remoteproto.AAValidationReply{Valid: false}, nil
	}

	return &remoteproto.AAValidationReply{Valid: validationTracer.Err() == nil}, nil
}

func (s *SilBackendServer) BlockForTxNum(ctx context.Context, req *remoteproto.BlockForTxNumRequest) (*remoteproto.BlockForTxNumResponse, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	blockNum, ok, err := s.blockReader.BlockForTxNum(ctx, tx, req.Txnum)
	return &remoteproto.BlockForTxNumResponse{
		BlockNumber: blockNum,
		Present:     ok,
	}, err
}

func (s *SilBackendServer) MinimumBlockAvailable(ctx context.Context, req *emptypb.Empty) (*remoteproto.MinimumBlockAvailableReply, error) {
	tx, err := s.db.BeginRo(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	blockNum, err := s.blockReader.MinimumBlockAvailable(ctx, tx)
	return &remoteproto.MinimumBlockAvailableReply{BlockNum: blockNum}, err
}
