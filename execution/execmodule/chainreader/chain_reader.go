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

package chainreader

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/holiman/uint256"

	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/cl/cltypes"
	"github.com/sila-chain/sila-erigon/cl/cltypes/solid"
	"github.com/sila-chain/sila-erigon/cl/utils"
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/hexutil"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/execution/builder"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/engineapi/engine_types"
	"github.com/sila-chain/sila-erigon/execution/execmodule"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/typesproto"
)

type ChainReaderWriterSil1 struct {
	cfg             *chain.Config
	executionModule execmodule.ExecutionModule

	fcuTimeout time.Duration
}

func NewChainReaderSil1(cfg *chain.Config, executionModule execmodule.ExecutionModule, fcuTimeout time.Duration) ChainReaderWriterSil1 {
	return ChainReaderWriterSil1{
		cfg:             cfg,
		executionModule: executionModule,
		fcuTimeout:      fcuTimeout,
	}
}

func (c ChainReaderWriterSil1) Config() *chain.Config {
	return c.cfg
}

func (c ChainReaderWriterSil1) CurrentHeader(ctx context.Context) *types.Header {
	h, err := c.executionModule.CurrentHeader(ctx)
	if err != nil {
		log.Warn("[engine] CurrentHeader", "err", err)
		return nil
	}
	return h
}

func (c ChainReaderWriterSil1) GetHeader(ctx context.Context, hash common.Hash, number uint64) *types.Header {
	h, err := c.executionModule.GetHeader(ctx, &hash, &number)
	if err != nil {
		log.Warn("[engine] GetHeader", "err", err)
		return nil
	}
	return h
}

func (c ChainReaderWriterSil1) GetBlockByHash(ctx context.Context, hash common.Hash) *types.Block {
	header := c.GetHeaderByHash(ctx, hash)
	if header == nil {
		return nil
	}

	number := header.Number.Uint64()
	body, err := c.executionModule.GetBody(ctx, &hash, &number)
	if err != nil {
		log.Warn("[engine] GetBlockByHash", "err", err)
		return nil
	}
	if body == nil {
		return nil
	}
	txs, err := types.DecodeTransactions(body.Transactions)
	if err != nil {
		log.Warn("[engine] GetBlockByHash", "err", err)
		return nil
	}
	return types.NewBlock(header, txs, nil, nil, body.Withdrawals)
}

func (c ChainReaderWriterSil1) GetBlockByNumber(ctx context.Context, number uint64) *types.Block {
	header := c.GetHeaderByNumber(ctx, number)
	if header == nil {
		return nil
	}

	body, err := c.executionModule.GetBody(ctx, nil, &number)
	if err != nil {
		log.Warn("[engine] GetBlockByNumber", "err", err)
		return nil
	}
	if body == nil {
		return nil
	}
	txs, err := types.DecodeTransactions(body.Transactions)
	if err != nil {
		log.Warn("[engine] GetBlockByNumber", "err", err)
		return nil
	}
	return types.NewBlock(header, txs, nil, nil, body.Withdrawals)
}

func (c ChainReaderWriterSil1) GetHeaderByHash(ctx context.Context, hash common.Hash) *types.Header {
	h, err := c.executionModule.GetHeader(ctx, &hash, nil)
	if err != nil {
		log.Warn("[engine] GetHeaderByHash", "err", err)
		return nil
	}
	return h
}

func (c ChainReaderWriterSil1) GetHeaderByNumber(ctx context.Context, number uint64) *types.Header {
	h, err := c.executionModule.GetHeader(ctx, nil, &number)
	if err != nil {
		log.Warn("[engine] GetHeaderByNumber", "err", err)
		return nil
	}
	return h
}

func (c ChainReaderWriterSil1) GetTd(ctx context.Context, hash common.Hash, number uint64) *uint256.Int {
	td, err := c.executionModule.GetTD(ctx, &hash, &number)
	if err != nil {
		log.Warn("[engine] GetTd", "err", err)
		return nil
	}
	return td
}

func (c ChainReaderWriterSil1) GetBodiesByHashes(ctx context.Context, hashes []common.Hash) ([]*types.RawBody, error) {
	return c.executionModule.GetBodiesByHashes(ctx, hashes)
}

func (c ChainReaderWriterSil1) GetBodiesByRange(ctx context.Context, start, count uint64) ([]*types.RawBody, error) {
	return c.executionModule.GetBodiesByRange(ctx, start, count)
}

func (c ChainReaderWriterSil1) GetPayloadBodiesByHash(ctx context.Context, hashes []common.Hash) ([]*engine_types.ExecutionPayloadBodyV2, error) {
	bodies, err := c.executionModule.GetPayloadBodiesByHash(ctx, hashes)
	if err != nil {
		return nil, err
	}
	return convertPayloadBodies(bodies), nil
}

func (c ChainReaderWriterSil1) GetPayloadBodiesByRange(ctx context.Context, start, count uint64) ([]*engine_types.ExecutionPayloadBodyV2, error) {
	bodies, err := c.executionModule.GetPayloadBodiesByRange(ctx, start, count)
	if err != nil {
		return nil, err
	}
	return convertPayloadBodies(bodies), nil
}

func convertPayloadBodies(bodies []*execmodule.PayloadBody) []*engine_types.ExecutionPayloadBodyV2 {
	result := make([]*engine_types.ExecutionPayloadBodyV2, len(bodies))
	for i, body := range bodies {
		if body == nil {
			continue
		}
		txs := make([]hexutil.Bytes, len(body.Transactions))
		for j, tx := range body.Transactions {
			txs[j] = tx
		}
		result[i] = &engine_types.ExecutionPayloadBodyV2{
			Transactions:    txs,
			Withdrawals:     body.Withdrawals,
			BlockAccessList: body.BlockAccessList,
		}
	}
	return result
}

func (c ChainReaderWriterSil1) Ready(ctx context.Context) (bool, error) {
	return c.executionModule.Ready(ctx)
}

func (c ChainReaderWriterSil1) HeaderNumber(ctx context.Context, hash common.Hash) (*uint64, error) {
	return c.executionModule.GetHeaderHashNumber(ctx, hash)
}

func (c ChainReaderWriterSil1) IsCanonicalHash(ctx context.Context, hash common.Hash) (bool, error) {
	return c.executionModule.IsCanonicalHash(ctx, hash)
}

func (c ChainReaderWriterSil1) FrozenBlocks(ctx context.Context) (uint64, bool) {
	frozen, hasGap, err := c.executionModule.FrozenBlocks(ctx)
	if err != nil {
		panic(err)
	}
	return frozen, hasGap
}

func (c ChainReaderWriterSil1) InsertBlocks(ctx context.Context, blocks []*types.Block, bals [][]byte) error {
	rawBlocks := blocksToRaw(blocks, bals)
	status, err := c.executionModule.InsertBlocks(ctx, rawBlocks)
	if err != nil {
		return err
	}
	if status != execmodule.ExecutionStatusSuccess {
		return fmt.Errorf("InsertBlocks: invalid code received from execution module: %s", status)
	}
	return nil
}

func (c ChainReaderWriterSil1) InsertBlock(ctx context.Context, block *types.Block, bal []byte) error {
	return c.InsertBlocks(ctx, []*types.Block{block}, [][]byte{bal})
}

func blocksToRaw(blocks []*types.Block, bals [][]byte) []*types.RawBlock {
	raw := make([]*types.RawBlock, len(blocks))
	for i, b := range blocks {
		rb := &types.RawBlock{Header: b.Header(), Body: b.RawBody()}
		if i < len(bals) {
			rb.BlockAccessList = bals[i]
		}
		raw[i] = rb
	}
	return raw
}

func (c ChainReaderWriterSil1) ValidateChain(ctx context.Context, hash common.Hash, number uint64) (execmodule.ExecutionStatus, *string, common.Hash, error) {
	result, err := c.executionModule.ValidateChain(ctx, hash, number)
	if err != nil {
		return 0, nil, common.Hash{}, err
	}
	var validationError *string
	if len(result.ValidationError) > 0 {
		validationError = &result.ValidationError
	}
	return result.ValidationStatus, validationError, result.LatestValidHash, nil
}

func (c ChainReaderWriterSil1) UpdateForkChoice(ctx context.Context, headHash, safeHash, finalizeHash common.Hash, timeoutOverride ...uint64) (execmodule.ExecutionStatus, *string, common.Hash, error) {
	// Apply timeout via context so the native UpdateForkChoice returns Busy on deadline exceeded.
	timeout := c.fcuTimeout
	if len(timeoutOverride) > 0 {
		timeout = time.Duration(timeoutOverride[0]) * time.Millisecond
	}
	callCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	result, err := c.executionModule.UpdateForkChoice(callCtx, headHash, safeHash, finalizeHash)
	if err != nil {
		return 0, nil, common.Hash{}, err
	}
	var validationError *string
	if len(result.ValidationError) > 0 {
		validationError = &result.ValidationError
	}
	return result.Status, validationError, result.LatestValidHash, nil
}

func (c ChainReaderWriterSil1) GetForkChoice(ctx context.Context) (headHash, finalizedHash, safeHash common.Hash, err error) {
	state, err := c.executionModule.GetForkChoice(ctx)
	if err != nil {
		log.Warn("[engine] GetForkChoice", "err", err)
		return
	}
	return state.HeadHash, state.FinalizedHash, state.SafeHash, nil
}

func (c ChainReaderWriterSil1) HasBlock(ctx context.Context, hash common.Hash) (bool, error) {
	return c.executionModule.HasBlock(ctx, &hash, nil)
}

func (c ChainReaderWriterSil1) AssembleBlock(baseHash common.Hash, attributes *engine_types.PayloadAttributes) (id uint64, err error) {
	params := &builder.Parameters{
		ParentHash:            baseHash,
		Timestamp:             uint64(attributes.Timestamp),
		PrevRandao:            attributes.PrevRandao,
		SuggestedFeeRecipient: attributes.SuggestedFeeRecipient,
		Withdrawals:           attributes.Withdrawals,
		SlotNumber:            (*uint64)(attributes.SlotNumber),
		TargetGasLimit:        (*uint64)(attributes.TargetGasLimit),
		ParentBeaconBlockRoot: attributes.ParentBeaconBlockRoot,
	}
	result, err := c.executionModule.AssembleBlock(context.Background(), params)
	if err != nil {
		return 0, err
	}
	if result.Busy {
		return 0, errors.New("execution data is still syncing")
	}
	return result.PayloadID, nil
}

func (c ChainReaderWriterSil1) GetAssembledBlock(id uint64) (*cltypes.Sil1Block, *engine_types.BlobsBundle, *typesproto.RequestsBundle, *big.Int, error) {
	result, err := c.executionModule.GetAssembledBlock(context.Background(), id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if result.Busy {
		return nil, nil, nil, nil, errors.New("execution data is still syncing")
	}
	if result.Block == nil {
		return nil, nil, nil, nil, nil
	}

	br := result.Block
	block := br.Block
	header := block.Header()

	// Encode transactions
	encodedTxs, err := types.MarshalTransactionsBinary(block.Transactions())
	if err != nil {
		return nil, nil, nil, nil, err
	}

	// Build CL Sil1Block
	extraData := solid.NewExtraData()
	extraData.SetBytes(header.Extra)
	blockHash := block.Hash()

	// BaseFeePerGas in cltypes.Sil1Block is stored as little-endian bytes in a common.Hash.
	var baseFeeLE common.Hash
	if header.BaseFee != nil {
		be := header.BaseFee.Bytes32() // big-endian [32]byte
		copy(baseFeeLE[:], be[:])
		utils.ReverseBytes(&baseFeeLE) // convert to little-endian
	}

	sil1Block := &cltypes.Sil1Block{
		ParentHash:    header.ParentHash,
		FeeRecipient:  header.Coinbase,
		StateRoot:     header.Root,
		ReceiptsRoot:  header.ReceiptHash,
		LogsBloom:     header.Bloom,
		BlockNumber:   header.Number.Uint64(),
		GasLimit:      header.GasLimit,
		GasUsed:       header.GasUsed,
		Time:          header.Time,
		Extra:         extraData,
		PrevRandao:    header.MixDigest,
		Transactions:  solid.NewTransactionsSSZFromTransactions(encodedTxs),
		BlockHash:     blockHash,
		BaseFeePerGas: baseFeeLE,
	}
	if header.ExcessBlobGas != nil {
		sil1Block.ExcessBlobGas = *header.ExcessBlobGas
	}
	if header.BlobGasUsed != nil {
		sil1Block.BlobGasUsed = *header.BlobGasUsed
	}

	// Withdrawals
	withdrawals := solid.NewStaticListSSZ[*cltypes.Withdrawal](int(clparams.SilaMainnetBeaconConfig.MaxWithdrawalsPerPayload), 44)
	for _, w := range block.Withdrawals() {
		withdrawals.Append(&cltypes.Withdrawal{
			Amount:    w.Amount,
			Address:   w.Address,
			Index:     w.Index,
			Validator: w.Validator,
		})
	}
	sil1Block.Withdrawals = withdrawals

	// Blob bundle
	blobsBundle, err := engine_types.BlobsBundleFromTransactions(block.Transactions())
	if err != nil {
		return nil, nil, nil, nil, err
	}

	// Requests bundle
	var requestsBundle *typesproto.RequestsBundle
	if br.Requests != nil {
		requestsBundle = &typesproto.RequestsBundle{}
		for _, r := range br.Requests {
			requestsBundle.Requests = append(requestsBundle.Requests, r.Encode())
		}
	}

	blockValue := result.BlockValue.ToBig()

	return sil1Block, blobsBundle, requestsBundle, blockValue, nil
}
