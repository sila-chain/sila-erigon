// Copyright 2021 The Erigon Authors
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

package direct

import (
	"context"
	"io"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/sila-chain/sila-erigon/node/gointerfaces/remoteproto"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/typesproto"
)

type SilBackendClientDirect struct {
	server remoteproto.ETHBACKENDServer
}

func NewEthBackendClientDirect(server remoteproto.ETHBACKENDServer) *SilBackendClientDirect {
	return &SilBackendClientDirect{server: server}
}

func (s *SilBackendClientDirect) Etherbase(ctx context.Context, in *remoteproto.EtherbaseRequest, opts ...grpc.CallOption) (*remoteproto.EtherbaseReply, error) {
	return s.server.Etherbase(ctx, in)
}

func (s *SilBackendClientDirect) NetVersion(ctx context.Context, in *remoteproto.NetVersionRequest, opts ...grpc.CallOption) (*remoteproto.NetVersionReply, error) {
	return s.server.NetVersion(ctx, in)
}

func (s *SilBackendClientDirect) NetPeerCount(ctx context.Context, in *remoteproto.NetPeerCountRequest, opts ...grpc.CallOption) (*remoteproto.NetPeerCountReply, error) {
	return s.server.NetPeerCount(ctx, in)
}

func (s *SilBackendClientDirect) Version(ctx context.Context, in *emptypb.Empty, opts ...grpc.CallOption) (*typesproto.VersionReply, error) {
	return s.server.Version(ctx, in)
}

func (s *SilBackendClientDirect) Syncing(ctx context.Context, in *emptypb.Empty, opts ...grpc.CallOption) (*remoteproto.SyncingReply, error) {
	return s.server.Syncing(ctx, in)
}

func (s *SilBackendClientDirect) ProtocolVersion(ctx context.Context, in *remoteproto.ProtocolVersionRequest, opts ...grpc.CallOption) (*remoteproto.ProtocolVersionReply, error) {
	return s.server.ProtocolVersion(ctx, in)
}

func (s *SilBackendClientDirect) ClientVersion(ctx context.Context, in *remoteproto.ClientVersionRequest, opts ...grpc.CallOption) (*remoteproto.ClientVersionReply, error) {
	return s.server.ClientVersion(ctx, in)
}

// -- start Subscribe

func (s *SilBackendClientDirect) Subscribe(ctx context.Context, in *remoteproto.SubscribeRequest, opts ...grpc.CallOption) (remoteproto.ETHBACKEND_SubscribeClient, error) {
	ch := make(chan *subscribeReply, 16384)
	streamServer := &SubscribeStreamS{ch: ch, ctx: ctx}
	go func() {
		defer close(ch)
		streamServer.Err(s.server.Subscribe(in, streamServer))
	}()
	return &SubscribeStreamC{ch: ch, ctx: ctx}, nil
}

type subscribeReply struct {
	r   *remoteproto.SubscribeReply
	err error
}
type SubscribeStreamS struct {
	ch  chan *subscribeReply
	ctx context.Context
	grpc.ServerStream
}

func (s *SubscribeStreamS) Send(m *remoteproto.SubscribeReply) error {
	s.ch <- &subscribeReply{r: m}
	return nil
}
func (s *SubscribeStreamS) Context() context.Context { return s.ctx }
func (s *SubscribeStreamS) Err(err error) {
	if err == nil {
		return
	}
	s.ch <- &subscribeReply{err: err}
}

type SubscribeStreamC struct {
	ch  chan *subscribeReply
	ctx context.Context
	grpc.ClientStream
}

func (c *SubscribeStreamC) Recv() (*remoteproto.SubscribeReply, error) {
	select {
	case m, ok := <-c.ch:
		if !ok || m == nil {
			return nil, io.EOF
		}
		return m.r, m.err
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}

func (c *SubscribeStreamC) Context() context.Context { return c.ctx }

// -- end Subscribe

// -- SubscribeLogs

func (s *SilBackendClientDirect) SubscribeLogs(ctx context.Context, opts ...grpc.CallOption) (remoteproto.ETHBACKEND_SubscribeLogsClient, error) {
	subscribeLogsRequestChan := make(chan *subscribeLogsRequest, 16384)
	subscribeLogsReplyChan := make(chan *subscribeLogsReply, 16384)
	srv := &SubscribeLogsStreamS{
		chSend: subscribeLogsReplyChan,
		chRecv: subscribeLogsRequestChan,
		ctx:    ctx,
	}
	go func() {
		defer close(subscribeLogsRequestChan)
		defer close(subscribeLogsReplyChan)
		srv.Err(s.server.SubscribeLogs(srv))
	}()
	cli := &SubscribeLogsStreamC{
		chSend: subscribeLogsRequestChan,
		chRecv: subscribeLogsReplyChan,
		ctx:    ctx,
	}
	return cli, nil
}

type SubscribeLogsStreamS struct {
	chSend chan *subscribeLogsReply
	chRecv chan *subscribeLogsRequest
	ctx    context.Context
	grpc.ServerStream
}

type subscribeLogsReply struct {
	r   *remoteproto.SubscribeLogsReply
	err error
}

type subscribeLogsRequest struct {
	r   *remoteproto.LogsFilterRequest
	err error
}

func (s *SubscribeLogsStreamS) Send(m *remoteproto.SubscribeLogsReply) error {
	s.chSend <- &subscribeLogsReply{r: m}
	return nil
}

func (s *SubscribeLogsStreamS) Recv() (*remoteproto.LogsFilterRequest, error) {
	select {
	case m, ok := <-s.chRecv:
		if !ok || m == nil {
			return nil, io.EOF
		}
		return m.r, m.err
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func (s *SubscribeLogsStreamS) Err(err error) {
	if err == nil {
		return
	}
	s.chSend <- &subscribeLogsReply{err: err}
}

type SubscribeLogsStreamC struct {
	chSend chan *subscribeLogsRequest
	chRecv chan *subscribeLogsReply
	ctx    context.Context
	grpc.ClientStream
}

func (c *SubscribeLogsStreamC) Send(m *remoteproto.LogsFilterRequest) error {
	c.chSend <- &subscribeLogsRequest{r: m}
	return nil
}

func (c *SubscribeLogsStreamC) Recv() (*remoteproto.SubscribeLogsReply, error) {
	select {
	case m, ok := <-c.chRecv:
		if !ok || m == nil {
			return nil, io.EOF
		}
		return m.r, m.err
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}

// -- end SubscribeLogs

// -- SubscribeReceipts

func (s *SilBackendClientDirect) SubscribeReceipts(ctx context.Context, opts ...grpc.CallOption) (remoteproto.ETHBACKEND_SubscribeReceiptsClient, error) {
	subscribeReceiptsRequestChan := make(chan *subscribeReceiptsRequest, 16384)
	subscribeReceiptsReplyChan := make(chan *subscribeReceiptsReply, 16384)
	srv := &SubscribeReceiptsStreamS{
		chSend: subscribeReceiptsReplyChan,
		chRecv: subscribeReceiptsRequestChan,
		ctx:    ctx,
	}
	go func() {
		defer close(subscribeReceiptsRequestChan)
		defer close(subscribeReceiptsReplyChan)
		srv.Err(s.server.SubscribeReceipts(srv))
	}()
	cli := &SubscribeReceiptsStreamC{
		chSend: subscribeReceiptsRequestChan,
		chRecv: subscribeReceiptsReplyChan,
		ctx:    ctx,
	}
	return cli, nil
}

type SubscribeReceiptsStreamS struct {
	chSend chan *subscribeReceiptsReply
	chRecv chan *subscribeReceiptsRequest
	ctx    context.Context
	grpc.ServerStream
}

type subscribeReceiptsReply struct {
	r   *remoteproto.SubscribeReceiptsReply
	err error
}

type subscribeReceiptsRequest struct {
	r   *remoteproto.ReceiptsFilterRequest
	err error
}

func (s *SubscribeReceiptsStreamS) Send(m *remoteproto.SubscribeReceiptsReply) error {
	s.chSend <- &subscribeReceiptsReply{r: m}
	return nil
}

func (s *SubscribeReceiptsStreamS) Recv() (*remoteproto.ReceiptsFilterRequest, error) {
	select {
	case m, ok := <-s.chRecv:
		if !ok || m == nil {
			return nil, io.EOF
		}
		return m.r, m.err
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func (s *SubscribeReceiptsStreamS) Err(err error) {
	if err == nil {
		return
	}
	s.chSend <- &subscribeReceiptsReply{err: err}
}

type SubscribeReceiptsStreamC struct {
	chSend chan *subscribeReceiptsRequest
	chRecv chan *subscribeReceiptsReply
	ctx    context.Context
	grpc.ClientStream
}

func (c *SubscribeReceiptsStreamC) Send(m *remoteproto.ReceiptsFilterRequest) error {
	c.chSend <- &subscribeReceiptsRequest{r: m}
	return nil
}

func (c *SubscribeReceiptsStreamC) Recv() (*remoteproto.SubscribeReceiptsReply, error) {
	select {
	case m, ok := <-c.chRecv:
		if !ok || m == nil {
			return nil, io.EOF
		}
		return m.r, m.err
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}

// -- end SubscribeReceipts

func (s *SilBackendClientDirect) CanonicalBodyForStorage(ctx context.Context, in *remoteproto.CanonicalBodyForStorageRequest, opts ...grpc.CallOption) (*remoteproto.CanonicalBodyForStorageReply, error) {
	return s.server.CanonicalBodyForStorage(ctx, in)
}

func (s *SilBackendClientDirect) CanonicalHash(ctx context.Context, in *remoteproto.CanonicalHashRequest, opts ...grpc.CallOption) (*remoteproto.CanonicalHashReply, error) {
	return s.server.CanonicalHash(ctx, in)
}

func (s *SilBackendClientDirect) HeaderNumber(ctx context.Context, in *remoteproto.HeaderNumberRequest, opts ...grpc.CallOption) (*remoteproto.HeaderNumberReply, error) {
	return s.server.HeaderNumber(ctx, in)
}

func (s *SilBackendClientDirect) Block(ctx context.Context, in *remoteproto.BlockRequest, opts ...grpc.CallOption) (*remoteproto.BlockReply, error) {
	return s.server.Block(ctx, in)
}

func (s *SilBackendClientDirect) TxnLookup(ctx context.Context, in *remoteproto.TxnLookupRequest, opts ...grpc.CallOption) (*remoteproto.TxnLookupReply, error) {
	return s.server.TxnLookup(ctx, in)
}

func (s *SilBackendClientDirect) NodeInfo(ctx context.Context, in *remoteproto.NodesInfoRequest, opts ...grpc.CallOption) (*remoteproto.NodesInfoReply, error) {
	return s.server.NodeInfo(ctx, in)
}

func (s *SilBackendClientDirect) Peers(ctx context.Context, in *emptypb.Empty, opts ...grpc.CallOption) (*remoteproto.PeersReply, error) {
	return s.server.Peers(ctx, in)
}

func (s *SilBackendClientDirect) AddPeer(ctx context.Context, in *remoteproto.AddPeerRequest, opts ...grpc.CallOption) (*remoteproto.AddPeerReply, error) {
	return s.server.AddPeer(ctx, in)
}

func (s *SilBackendClientDirect) RemovePeer(ctx context.Context, in *remoteproto.RemovePeerRequest, opts ...grpc.CallOption) (*remoteproto.RemovePeerReply, error) {
	return s.server.RemovePeer(ctx, in)
}

func (s *SilBackendClientDirect) AddTrustedPeer(ctx context.Context, in *remoteproto.AddPeerRequest, opts ...grpc.CallOption) (*remoteproto.AddPeerReply, error) {
	return s.server.AddTrustedPeer(ctx, in)
}

func (s *SilBackendClientDirect) RemoveTrustedPeer(ctx context.Context, in *remoteproto.RemovePeerRequest, opts ...grpc.CallOption) (*remoteproto.RemovePeerReply, error) {
	return s.server.RemoveTrustedPeer(ctx, in)
}

func (s *SilBackendClientDirect) SetHead(ctx context.Context, in *remoteproto.SetHeadRequest, opts ...grpc.CallOption) (*remoteproto.SetHeadReply, error) {
	return s.server.SetHead(ctx, in)
}

func (s *SilBackendClientDirect) PendingBlock(ctx context.Context, in *emptypb.Empty, opts ...grpc.CallOption) (*remoteproto.PendingBlockReply, error) {
	return s.server.PendingBlock(ctx, in)
}

func (s *SilBackendClientDirect) BorTxnLookup(ctx context.Context, in *remoteproto.BorTxnLookupRequest, opts ...grpc.CallOption) (*remoteproto.BorTxnLookupReply, error) {
	return s.server.BorTxnLookup(ctx, in)
}

func (s *SilBackendClientDirect) BorEvents(ctx context.Context, in *remoteproto.BorEventsRequest, opts ...grpc.CallOption) (*remoteproto.BorEventsReply, error) {
	return s.server.BorEvents(ctx, in)
}

func (s *SilBackendClientDirect) AAValidation(ctx context.Context, in *remoteproto.AAValidationRequest, opts ...grpc.CallOption) (*remoteproto.AAValidationReply, error) {
	return s.server.AAValidation(ctx, in)
}

func (s *SilBackendClientDirect) BlockForTxNum(ctx context.Context, in *remoteproto.BlockForTxNumRequest, opts ...grpc.CallOption) (*remoteproto.BlockForTxNumResponse, error) {
	return s.server.BlockForTxNum(ctx, in)
}

func (s *SilBackendClientDirect) MinimumBlockAvailable(ctx context.Context, in *emptypb.Empty, opts ...grpc.CallOption) (*remoteproto.MinimumBlockAvailableReply, error) {
	return s.server.MinimumBlockAvailable(ctx, in)
}
