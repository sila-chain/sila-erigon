package features

import (
	"context"

	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/kv/kvcfg"
	"github.com/sila-chain/sila-erigon/db/rawdb"
	"github.com/sila-chain/sila-erigon/db/state/statecfg"
	"github.com/sila-chain/sila-erigon/node/silconfig"
)

func EnableSyncCfg(chainDB kv.RoDB, syncCfg silconfig.Sync) (silconfig.Sync, error) {
	err := chainDB.View(context.Background(), func(tx kv.Tx) (err error) {
		syncCfg.KeepExecutionProofs, _, err = rawdb.ReadDBCommitmentHistoryEnabled(tx)
		if err != nil {
			return err
		}
		if syncCfg.KeepExecutionProofs {
			statecfg.EnableHistoricalCommitment()
		}
		syncCfg.PersistReceiptsCacheV2, err = kvcfg.PersistReceipts.Enabled(tx)
		if err != nil {
			return err
		}
		if syncCfg.PersistReceiptsCacheV2 {
			statecfg.EnableHistoricalRCache()
		}
		return nil
	})
	return syncCfg, err
}
