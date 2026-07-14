package graph

import (
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/rpc/jsonrpc"
	"github.com/sila-chain/sila-erigon/rpc/rpchelper"
)

// This file will not be regenerated automatically.
//
// It serves as dependency injection for your app, add any dependencies you require here.

type Resolver struct {
	GraphQLAPI  jsonrpc.GraphQLAPI
	db          kv.RoDB
	filters     *rpchelper.Filters
	blockReader dbservices.FullBlockReader
}
