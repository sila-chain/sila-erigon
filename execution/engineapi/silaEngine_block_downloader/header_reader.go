package silaEngine_block_downloader

import (
	"context"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/execution/p2p"
	"github.com/sila-chain/sila-erigon/execution/types"
)

var _ p2p.BbdHeaderReader = (*headerReader)(nil)

type headerReader struct {
	db          kv.RoDB
	blockReader dbservices.HeaderReader
}

func (hr headerReader) HeaderByHash(ctx context.Context, hash common.Hash) (h *types.Header, err error) {
	err = hr.db.View(ctx, func(tx kv.Tx) error {
		h, err = hr.blockReader.HeaderByHash(ctx, tx, hash)
		return err
	})
	return h, err
}
