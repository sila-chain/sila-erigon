package sync_test

import (
	"testing"

	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/polygon/sync"
)

func TestEventChannelOptions(t *testing.T) {
	sync.NewEventChannel[sync.Event](10, sync.WithEventChannelLogging(log.New(), log.LvlTrace, sync.EventTopicHeimdall.String()))
}
