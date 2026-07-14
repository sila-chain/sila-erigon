package gossip

import (
	"github.com/sila-chain/sila-erigon/common"
)

type GossipTopic struct {
	ForkDigest common.Bytes4
	Name       string
	CodecStr   string
}
