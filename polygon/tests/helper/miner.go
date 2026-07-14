package helper

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/c2h5oh/datasize"

	"github.com/sila-chain/sila-erigon/cmd/utils"
	"github.com/sila-chain/sila-erigon/common/crypto"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/datadir"
	"github.com/sila-chain/sila-erigon/db/downloader/downloadsrcfg"
	"github.com/sila-chain/sila-erigon/db/version"
	"github.com/sila-chain/sila-erigon/execution/builder/buildsrcfg"
	"github.com/sila-chain/sila-erigon/execution/types"
	"github.com/sila-chain/sila-erigon/node"
	"github.com/sila-chain/sila-erigon/node/direct"
	"github.com/sila-chain/sila-erigon/node/sil"
	"github.com/sila-chain/sila-erigon/node/silconfig"
	"github.com/sila-chain/sila-erigon/node/nodecfg"
	"github.com/sila-chain/sila-erigon/p2p"
	"github.com/sila-chain/sila-erigon/p2p/nat"
	"github.com/sila-chain/sila-erigon/polygon/bor/borcfg"
	"github.com/sila-chain/sila-erigon/rpc/rpccfg"
	"github.com/sila-chain/sila-erigon/txnprovider/txpool/txpoolcfg"
)

// InitGenesis initializes genesis file from json with sprint size and chain name as configurable inputs
func InitGenesis(fileLocation string, sprintSize uint64, chainName string) types.Genesis {
	// sprint size = 8 in genesis
	genesisData, err := os.ReadFile(fileLocation)
	if err != nil {
		panic(err)
	}

	genesis := &types.Genesis{}
	if err := json.Unmarshal(genesisData, genesis); err != nil {
		panic(err)
	}

	genesis.Config.ChainName = chainName

	if genesis.Config.BorJSON != nil {
		borConfig := &borcfg.BorConfig{}
		err = json.Unmarshal(genesis.Config.BorJSON, borConfig)
		if err != nil {
			panic(fmt.Sprintf("Could not parse 'bor' config for %s: %v", fileLocation, err))
		}

		borConfig.Sprint["0"] = sprintSize
		genesis.Config.Bor = borConfig
	}

	return *genesis
}

// InitMiner initializes a node with the given genesis file and config
func InitMiner(
	ctx context.Context,
	logger log.Logger,
	dirName string,
	genesis *types.Genesis,
	privKey *ecdsa.PrivateKey,
	withoutHeimdall bool,
) (_ *node.Node, _ *sil.Sila, err error) {
	// Define the basic configurations for the Sila node

	nodeCfg := &nodecfg.Config{
		Name:    "erigon",
		Version: version.VersionNoMeta,
		Dirs:    datadir.New(dirName),
		P2P: p2p.Config{
			ListenAddr:      ":0",
			ProtocolVersion: []uint{direct.SIL68},
			NoDiscovery:     true,
			NoDial:          true,
			MaxPeers:        1,
			MaxPendingPeers: 1,
			PrivateKey:      privKey,
			NAT:             nat.Any(),
		},

		// These are set to prevent disk and page size churn which can be excessive
		// when running multiple nodes
		// MdbxGrowthStep impacts disk usage, MdbxDBSizeLimit impacts page file usage
		MdbxGrowthStep:  4 * datasize.MB,
		MdbxDBSizeLimit: 64 * datasize.MB,
		HTTPTimeouts:    rpccfg.DefaultHTTPTimeouts,
	}

	stack, err := node.New(ctx, nodeCfg, logger)
	if err != nil {
		return nil, nil, err
	}

	downloadRate, err := utils.GetStringFlagRateLimit("16mb")
	if err != nil {
		return
	}

	uploadRate, err := utils.GetStringFlagRateLimit("4mb")
	if err != nil {
		return
	}

	torrentLogLevel, err := downloadsrcfg.Int2LogLevel(3)
	if err != nil {
		return nil, nil, err
	}

	downloaderConfig, err := downloadsrcfg.New(
		ctx,
		datadir.New(dirName),
		nodeCfg.Version,
		torrentLogLevel,
		0,
		utils.TorrentConnsPerFileFlag.Value,
		[]string{},
		"",
		utils.DbWriteMapFlag.Value,
		downloadsrcfg.NewCfgOpts{
			DownloadRateLimit: downloadRate.TorrentRateLimit(),
			UploadRateLimit:   uploadRate.TorrentRateLimit(),
		},
	)
	if err != nil {
		return nil, nil, err
	}

	silCfg := &silconfig.Config{
		Dirs:      datadir.New(dirName),
		Genesis:   genesis,
		NetworkID: genesis.Config.ChainID.Uint64(),
		TxPool:    txpoolcfg.DefaultConfig,
		GPO:       silconfig.Defaults.GPO,
		Builder: buildsrcfg.BuilderConfig{
			Silerbase:  crypto.PubkeyToAddress(privKey.PublicKey),
			GasLimit:   &genesis.GasLimit,
			EnabledPOS: true,
		},
		Sync:            silconfig.Defaults.Sync,
		Downloader:      downloaderConfig,
		WithoutHeimdall: withoutHeimdall,
		RPCGasCap:       50000000,
		RPCTxFeeCap:     1, // 1 siler
		Snapshot:        silconfig.BlocksFreezing{NoDownloader: true, ChainName: genesis.Config.ChainName},
		StateStream:     true,
	}
	silCfg.TxPool.DBDir = nodeCfg.Dirs.TxPool
	silCfg.TxPool.CommitEvery = 15 * time.Second
	silCfg.Downloader.ClientConfig.ListenPort = 0
	silCfg.TxPool.AccountSlots = 1000000
	silCfg.TxPool.PendingSubPoolLimit = 1000000

	silBackend, err := sil.New(ctx, stack, silCfg, logger, nil)
	if err != nil {
		return nil, nil, err
	}

	err = silBackend.Init(stack, silCfg, silCfg.Genesis.Config)
	if err != nil {
		return nil, nil, err
	}

	return stack, silBackend, err
}
