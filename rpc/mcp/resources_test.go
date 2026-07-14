package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"

	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/hexutil"
	"github.com/sila-chain/sila-erigon/p2p"
	"github.com/sila-chain/sila-erigon/rpc"
	"github.com/sila-chain/sila-erigon/rpc/silapi"
	"github.com/sila-chain/sila-erigon/rpc/jsonrpc"
)

type fakeSilAPI struct {
	jsonrpc.SilAPI
	blockNumber hexutil.Uint64
	syncing     any
	balance     *hexutil.Big
	nonce       hexutil.Uint64
	code        hexutil.Bytes
	blocks      map[rpc.BlockNumber]map[string]any
	tx          *silapi.RPCTransaction
	receipt     map[string]any

	lastAddress     common.Address
	lastBlockNumber rpc.BlockNumber
	lastTxHash      common.Hash
}

func (f *fakeSilAPI) BlockNumber(ctx context.Context) (hexutil.Uint64, error) {
	return f.blockNumber, nil
}

func (f *fakeSilAPI) Syncing(ctx context.Context) (any, error) {
	return f.syncing, nil
}

func (f *fakeSilAPI) GetBalance(ctx context.Context, address common.Address, blockNrOrHash *rpc.BlockNumberOrHash) (*hexutil.Big, error) {
	f.lastAddress = address
	return f.balance, nil
}

func (f *fakeSilAPI) GetTransactionCount(ctx context.Context, address common.Address, blockNrOrHash *rpc.BlockNumberOrHash) (*hexutil.Uint64, error) {
	return &f.nonce, nil
}

func (f *fakeSilAPI) GetCode(ctx context.Context, address common.Address, blockNrOrHash *rpc.BlockNumberOrHash) (hexutil.Bytes, error) {
	return f.code, nil
}

func (f *fakeSilAPI) GetBlockByNumber(ctx context.Context, number rpc.BlockNumber, fullTx bool) (map[string]any, error) {
	f.lastBlockNumber = number
	return f.blocks[number], nil
}

func (f *fakeSilAPI) GetTransactionByHash(ctx context.Context, hash common.Hash) (*silapi.RPCTransaction, error) {
	f.lastTxHash = hash
	return f.tx, nil
}

func (f *fakeSilAPI) GetTransactionReceipt(ctx context.Context, hash common.Hash) (map[string]any, error) {
	f.lastTxHash = hash
	return f.receipt, nil
}

type fakeErigonAPI struct {
	jsonrpc.ErigonAPI
}

func (f *fakeErigonAPI) NodeInfo(ctx context.Context) ([]p2p.NodeInfo, error) {
	return nil, nil
}

func readResourceRequest(uri string) mcp.ReadResourceRequest {
	var req mcp.ReadResourceRequest
	req.Params.URI = uri
	return req
}

func resourceJSON(t *testing.T, contents []mcp.ResourceContents) map[string]any {
	t.Helper()
	require.Len(t, contents, 1)
	text, ok := contents[0].(mcp.TextResourceContents)
	require.True(t, ok)
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(text.Text), &m))
	return m
}

func TestExtractURIParam(t *testing.T) {
	tests := []struct {
		uri, prefix, suffix, want string
	}{
		{"erigon://address/0xabc/summary", "erigon://address/", "/summary", "0xabc"},
		{"erigon://block/latest/summary", "erigon://block/", "/summary", "latest"},
		{"erigon://node/info", "erigon://node/", "", "info"},
		{"erigon://address//summary", "erigon://address/", "/summary", ""},
		{"erigon://address/0xabc", "erigon://address/", "/summary", ""},
		{"sila-mainnet://address/0xabc/summary", "erigon://address/", "/summary", ""},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, extractURIParam(tt.uri, tt.prefix, tt.suffix), "uri=%s", tt.uri)
	}
}

func TestResourceNetworkStatusReportsSyncProgress(t *testing.T) {
	progress := map[string]any{"currentBlock": "0x10", "highestBlock": "0x20"}
	e := &ErigonMCPServer{
		silAPI:    &fakeSilAPI{syncing: progress},
		erigonAPI: &fakeErigonAPI{},
	}

	contents, err := e.handleResourceNetworkStatus(context.Background(), readResourceRequest("erigon://network/status"))
	require.NoError(t, err)

	status := resourceJSON(t, contents)
	require.Equal(t, progress, status["syncing"])
}

func TestResourceNetworkStatusWhenSynced(t *testing.T) {
	e := &ErigonMCPServer{
		silAPI:    &fakeSilAPI{syncing: false},
		erigonAPI: &fakeErigonAPI{},
	}

	contents, err := e.handleResourceNetworkStatus(context.Background(), readResourceRequest("erigon://network/status"))
	require.NoError(t, err)

	status := resourceJSON(t, contents)
	require.Equal(t, false, status["syncing"])
}

func TestResourceAddressSummaryExtractsAddress(t *testing.T) {
	addr := "0x00000000000000000000000000000000deadbeef"
	fake := &fakeSilAPI{
		balance: (*hexutil.Big)(hexutil.MustDecodeBig("0x2a")),
		nonce:   7,
		code:    hexutil.Bytes{0x60, 0x00},
	}
	e := &ErigonMCPServer{silAPI: fake}

	contents, err := e.handleResourceAddressSummary(context.Background(), readResourceRequest("erigon://address/"+addr+"/summary"))
	require.NoError(t, err)

	summary := resourceJSON(t, contents)
	require.Equal(t, addr, summary["address"])
	require.Equal(t, common.HexToAddress(addr), fake.lastAddress)
	require.Equal(t, true, summary["is_contract"])
}

func TestResourceAddressSummaryMissingAddress(t *testing.T) {
	e := &ErigonMCPServer{silAPI: &fakeSilAPI{}}

	_, err := e.handleResourceAddressSummary(context.Background(), readResourceRequest("erigon://address//summary"))
	require.Error(t, err)
}

func TestResourceBlockSummaryExtractsNumber(t *testing.T) {
	fake := &fakeSilAPI{
		blocks: map[rpc.BlockNumber]map[string]any{5: {"number": "0x5"}},
	}
	e := &ErigonMCPServer{silAPI: fake}

	contents, err := e.handleResourceBlockSummary(context.Background(), readResourceRequest("erigon://block/0x5/summary"))
	require.NoError(t, err)
	require.Equal(t, rpc.BlockNumber(5), fake.lastBlockNumber)

	block := resourceJSON(t, contents)
	require.Equal(t, "0x5", block["number"])
}

func TestResourceTransactionAnalysisDerivesStatus(t *testing.T) {
	txHash := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")
	uri := "erigon://transaction/" + txHash.Hex() + "/analysis"

	tests := []struct {
		name    string
		receipt map[string]any
		want    string
	}{
		{"reverted", map[string]any{"status": hexutil.Uint64(0)}, "reverted"},
		{"success", map[string]any{"status": hexutil.Uint64(1)}, "success"},
		{"pre-byzantium", map[string]any{"root": hexutil.Bytes{0x01}}, "unknown"},
		{"not found", nil, "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeSilAPI{receipt: tt.receipt}
			e := &ErigonMCPServer{silAPI: fake}

			contents, err := e.handleResourceTransactionAnalysis(context.Background(), readResourceRequest(uri))
			require.NoError(t, err)
			require.Equal(t, txHash, fake.lastTxHash)

			analysis := resourceJSON(t, contents)
			require.Equal(t, tt.want, analysis["status"])
		})
	}
}

func TestRegisterResourcesPanicsOnMissingHandler(t *testing.T) {
	tests := []struct {
		name  string
		blank func(h *resourceHandlerSet)
	}{
		{"resource handler", func(h *resourceHandlerSet) { h.networkStatus = nil }},
		{"template handler", func(h *resourceHandlerSet) { h.blockSummary = nil }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := (&ErigonMCPServer{}).resourceHandlers()
			tt.blank(&h)
			require.Panics(t, func() {
				registerResources(server.NewMCPServer("test", "0"), h)
			})
		})
	}
}
