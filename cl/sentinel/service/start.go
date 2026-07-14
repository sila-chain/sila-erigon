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

package service

import (
	"context"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/sila-chain/sila-erigon/cl/cltypes"
	peerdasstate "github.com/sila-chain/sila-erigon/cl/das/state"
	"github.com/sila-chain/sila-erigon/cl/p2p"
	"github.com/sila-chain/sila-erigon/cl/persistence/blob_storage"
	"github.com/sila-chain/sila-erigon/cl/phase1/forkchoice"
	"github.com/sila-chain/sila-erigon/cl/sentinel"
	"github.com/sila-chain/sila-erigon/cl/utils/sil_clock"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/snapshotsync/freezeblocks"
	"github.com/sila-chain/sila-erigon/node/direct"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/sentinelproto"
	"github.com/sila-chain/sila-erigon/p2p/enode"
)

const AttestationSubnetSubscriptions = 2

type ServerConfig struct {
	Network       string
	Addr          string
	Creds         credentials.TransportCredentials
	InitialStatus *cltypes.Status
}

func createSentinel(
	ctx context.Context,
	cfg *sentinel.SentinelConfig,
	blockReader freezeblocks.BeaconSnapshotReader,
	blobStorage blob_storage.BlobStorage,
	indiciesDB kv.RwDB,
	forkChoiceReader forkchoice.ForkChoiceStorageReader,
	silClock sil_clock.SilaClock,
	dataColumnStorage blob_storage.DataColumnStorage,
	peerDasStateReader peerdasstate.PeerDasStateReader,
	p2p p2p.P2PManager,
	initialStatus *cltypes.Status,
	logger log.Logger) (*sentinel.Sentinel, *enode.LocalNode, error) {
	sent, err := sentinel.New(
		ctx,
		cfg,
		silClock,
		blockReader,
		blobStorage,
		indiciesDB,
		logger,
		forkChoiceReader,
		dataColumnStorage,
		peerDasStateReader,
		p2p,
	)
	if err != nil {
		return nil, nil, err
	}
	// Set initial status BEFORE starting the listener so that peers connecting
	// immediately see a valid Status (fork digest, head, finalized checkpoint)
	// instead of all-zeros which causes them to penalize/ban us.
	if initialStatus != nil {
		sent.SetStatus(initialStatus)
	}
	localNode, err := sent.Start()
	if err != nil {
		return nil, nil, err
	}

	return sent, localNode, nil
}

func StartSentinelService(
	ctx context.Context,
	cfg *sentinel.SentinelConfig,
	blockReader freezeblocks.BeaconSnapshotReader,
	blobStorage blob_storage.BlobStorage,
	indiciesDB kv.RwDB,
	srvCfg *ServerConfig,
	silClock sil_clock.SilaClock,
	forkChoiceReader forkchoice.ForkChoiceStorageReader,
	dataColumnStorage blob_storage.DataColumnStorage,
	PeerDasStateReader peerdasstate.PeerDasStateReader,
	p2p p2p.P2PManager,
	logger log.Logger) (sentinelproto.SentinelClient, *enode.LocalNode, error) {
	sent, localNode, err := createSentinel(
		ctx,
		cfg,
		blockReader,
		blobStorage,
		indiciesDB,
		forkChoiceReader,
		silClock,
		dataColumnStorage,
		PeerDasStateReader,
		p2p,
		srvCfg.InitialStatus,
		logger,
	)
	if err != nil {
		return nil, nil, err
	}
	logger.Info("[Sentinel] Sentinel started", "enr", sent.String())
	server := NewSentinelServer(ctx, sent, logger)
	go StartServe(server, srvCfg, srvCfg.Creds)

	return direct.NewSentinelClientDirect(server), localNode, nil
}

func StartServe(
	server *SentinelServer,
	srvCfg *ServerConfig,
	creds credentials.TransportCredentials,
) {
	lis, err := net.Listen(srvCfg.Network, srvCfg.Addr)
	if err != nil {
		log.Warn("[Sentinel] could not serve service", "reason", err)
		return
	}
	// Create a gRPC server
	gRPCserver := grpc.NewServer(grpc.Creds(creds))
	//go server.ListenToGossip()
	// Regiser our server as a gRPC server
	sentinelproto.RegisterSentinelServer(gRPCserver, server)
	if err := gRPCserver.Serve(lis); err != nil {
		log.Warn("[Sentinel] could not serve service", "reason", err)
	}
}
