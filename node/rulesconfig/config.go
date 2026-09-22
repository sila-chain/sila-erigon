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

package rulesconfig

import (
	"context"
	"sync"

	"github.com/davecgh/go-spew/spew"

	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/dbservices"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/kv/dbcfg"
	"github.com/sila-chain/sila-erigon/execution/chain"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/aura"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/silash"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/silash/silashcfg"
	"github.com/sila-chain/sila-erigon/execution/protocol/rules/merge"
	"github.com/sila-chain/sila-erigon/node"
	"github.com/sila-chain/sila-erigon/node/nodecfg"
	"github.com/sila-chain/sila-erigon/polygon/bor"
	"github.com/sila-chain/sila-erigon/polygon/bor/borabi"
	"github.com/sila-chain/sila-erigon/polygon/bor/borcfg"
	"github.com/sila-chain/sila-erigon/polygon/bridge"
	"github.com/sila-chain/sila-erigon/polygon/heimdall"
)

// L2EngineFunc builds an L2 stack's rules engine for a chain configured
// with that stack's L2Config. Registered by the L2 package at init time and
// consulted by CreateRulesEngine before the built-in type switch.
type L2EngineFunc func(ctx context.Context, chainConfig *chain.Config, logger log.Logger) rules.Engine

var (
	l2EnginesMu sync.RWMutex
	l2Engines   = map[string]L2EngineFunc{}
)

// RegisterL2Engine registers an L2 stack's rules-engine constructor under its
// L2Config.Name(). Panics on an empty name, a nil constructor, or a name that
// is already registered — all programming errors caught at init time.
func RegisterL2Engine(name string, newEngine L2EngineFunc) {
	if name == "" {
		panic("rulesconfig: RegisterL2Engine: empty name")
	}
	if newEngine == nil {
		panic("rulesconfig: RegisterL2Engine: nil constructor for " + name)
	}
	l2EnginesMu.Lock()
	defer l2EnginesMu.Unlock()
	if _, exists := l2Engines[name]; exists {
		panic("L2 rules engine already registered: " + name)
	}
	l2Engines[name] = newEngine
}

func unregisterL2Engine(name string) {
	l2EnginesMu.Lock()
	defer l2EnginesMu.Unlock()
	delete(l2Engines, name)
}

func l2Engine(name string) (L2EngineFunc, bool) {
	l2EnginesMu.RLock()
	defer l2EnginesMu.RUnlock()
	newEngine, ok := l2Engines[name]
	return newEngine, ok
}

func CreateRulesEngine(ctx context.Context, nodeConfig *nodecfg.Config, chainConfig *chain.Config, config any, noVerify bool,
	withoutHeimdall bool, blockReader dbservices.FullBlockReader, readonly bool,
	logger log.Logger, polygonBridge *bridge.Service, heimdallService *heimdall.Service,
) rules.Engine {
	var eng rules.Engine

	if chainConfig.L2 != nil {
		newEngine, ok := l2Engine(chainConfig.L2.Name())
		if !ok {
			panic("no L2 rules engine registered for: " + chainConfig.L2.Name())
		}
		// An L2 engine owns its complete behavior; the merge (PoS) wrap below
		// is for L1-family engines even when the L2 chain config carries a
		// terminal total difficulty.
		return newEngine(ctx, chainConfig, logger)
	}
	switch consensusCfg := config.(type) {
	case *silashcfg.Config:
		switch consensusCfg.PowMode {
		case silashcfg.ModeFake:
			logger.Warn("Ethash used in fake mode")
			eng = silash.NewFaker()
		case silashcfg.ModeTest:
			logger.Warn("Ethash used in test mode")
			eng = silash.NewTester(noVerify)
		case silashcfg.ModeShared:
			logger.Warn("Ethash used in shared mode")
			eng = silash.NewShared()
		default:
			eng = silash.New(silashcfg.Config{
				CachesInMem:      consensusCfg.CachesInMem,
				CachesLockMmap:   consensusCfg.CachesLockMmap,
				DatasetDir:       consensusCfg.DatasetDir,
				DatasetsInMem:    consensusCfg.DatasetsInMem,
				DatasetsOnDisk:   consensusCfg.DatasetsOnDisk,
				DatasetsLockMmap: consensusCfg.DatasetsLockMmap,
			}, noVerify)
		}
	case *chain.AuRaConfig:
		if chainConfig.Aura != nil {
			var err error
			var db kv.RwDB

			db, err = node.OpenDatabase(ctx, nodeConfig, dbcfg.ConsensusDB, "aura", readonly, logger)

			if err != nil {
				panic(err)
			}

			eng, err = aura.NewAuRa(chainConfig.Aura, db)
			if err != nil {
				panic(err)
			}
		}
	case *borcfg.BorConfig:
		// If Matic bor consensus is requested, set it up
		// In order to pass the sila transaction tests, we need to set the burn contract which is in the bor config
		// Then, bor != nil will also be enabled for silash. Only enable Bor for real if there is a validator contract present.
		if chainConfig.Bor != nil && consensusCfg.ValidatorContract != "" {
			stateReceiver := bor.NewStateReceiver(consensusCfg.StateReceiverContractAddress())
			spanner := bor.NewChainSpanner(borabi.ValidatorSetContractABI(), chainConfig, withoutHeimdall, logger)
			eng = bor.New(chainConfig, blockReader, spanner, stateReceiver, logger, polygonBridge, heimdallService)
		}
	}

	if eng == nil {
		panic("unknown config" + spew.Sdump(config))
	}

	if chainConfig.TerminalTotalDifficulty == nil {
		return eng
	} else {
		return merge.New(eng) // the Merge
	}
}

func CreateRulesEngineBareBones(ctx context.Context, chainConfig *chain.Config, logger log.Logger) rules.Engine {
	var consensusConfig any

	if chainConfig.Aura != nil {
		consensusConfig = chainConfig.Aura
	} else if chainConfig.Bor != nil {
		consensusConfig = chainConfig.Bor
	} else if chainConfig.L2 != nil {
		consensusConfig = chainConfig.L2
	} else {
		var silashCfg silashcfg.Config
		silashCfg.PowMode = silashcfg.ModeFake
		consensusConfig = &silashCfg
	}

	return CreateRulesEngine(ctx, &nodecfg.Config{}, chainConfig, consensusConfig, true, /* noVerify */
		true /* withoutHeimdall */, nil /* blockReader */, false /* readonly */, logger, nil, nil)
}
