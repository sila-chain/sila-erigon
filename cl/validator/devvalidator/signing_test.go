package devvalidator

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/cl/clparams/devgenesis"
	"github.com/sila-chain/sila-erigon/cl/fork"
	"github.com/sila-chain/sila-erigon/cl/utils"
	"github.com/sila-chain/sila-erigon/common"
)

// TestForkVersionForEpoch_DevMode verifies that forkVersionForEpoch returns
// the correct (latest active) fork version, not GenesisForkVersion, when
// all forks are activated at epoch 0.
func TestForkVersionForEpoch_DevMode(t *testing.T) {
	cfg := clparams.SilaMainnetBeaconConfig
	// Simulate dev mode: all forks at epoch 0.
	cfg.AltairForkEpoch = 0
	cfg.BellatrixForkEpoch = 0
	cfg.CapellaForkEpoch = 0
	cfg.SilaDenebForkEpoch = 0
	cfg.ElectraForkEpoch = 0
	cfg.SilaFuluForkEpoch = 0

	fv := forkVersionForEpoch(0, &cfg)

	// Must NOT be GenesisForkVersion.
	genesisVersion := common.Bytes4(utils.Uint32ToBytes4(uint32(cfg.GenesisForkVersion)))
	require.NotEqual(t, genesisVersion, fv,
		"dev mode epoch 0 should use the latest fork version, not GenesisForkVersion")

	// Must be SilaFuluForkVersion (the latest fork with epoch <= 0).
	expected := common.Bytes4(utils.Uint32ToBytes4(uint32(cfg.SilaFuluForkVersion)))
	require.Equal(t, expected, fv)
}

// TestForkVersionForEpoch_SilaMainnetProgression verifies that on sila-mainnet config
// (where forks activate at different epochs), the version progresses correctly.
func TestForkVersionForEpoch_SilaMainnetProgression(t *testing.T) {
	cfg := clparams.SilaMainnetBeaconConfig

	// Before Altair → GenesisForkVersion.
	fv := forkVersionForEpoch(0, &cfg)
	require.Equal(t, common.Bytes4(utils.Uint32ToBytes4(uint32(cfg.GenesisForkVersion))), fv)

	// At Altair epoch → AltairForkVersion.
	fv = forkVersionForEpoch(cfg.AltairForkEpoch, &cfg)
	require.Equal(t, common.Bytes4(utils.Uint32ToBytes4(uint32(cfg.AltairForkVersion))), fv)

	// At SilaDeneb epoch → SilaDenebForkVersion.
	fv = forkVersionForEpoch(cfg.SilaDenebForkEpoch, &cfg)
	require.Equal(t, common.Bytes4(utils.Uint32ToBytes4(uint32(cfg.SilaDenebForkVersion))), fv)
}

// TestSigningDomainMatchesGenesis verifies that the domain computed by
// signObject at epoch 0 matches the domain derived from the genesis state's
// Fork.CurrentVersion. This is the core invariant: if these two diverge,
// every block proposal and attestation in dev mode will be rejected.
func TestSigningDomainMatchesGenesis(t *testing.T) {
	cfg := clparams.SilaMainnetBeaconConfig
	cfg.AltairForkEpoch = 0
	cfg.BellatrixForkEpoch = 0
	cfg.CapellaForkEpoch = 0
	cfg.SilaDenebForkEpoch = 0
	cfg.ElectraForkEpoch = 0
	cfg.SilaFuluForkEpoch = 0

	genesisTime := uint64(1000)
	elHash := common.Hash{}

	state, _, err := devgenesis.BuildGenesisState("test", 4, &cfg, genesisTime, elHash)
	require.NoError(t, err)

	gvr := state.GenesisValidatorsRoot()

	// Domain from genesis state's Fork.CurrentVersion.
	stateForkVersion := state.Fork().CurrentVersion
	stateDomain, err := fork.ComputeDomain(
		cfg.DomainBeaconProposer[:], stateForkVersion, gvr,
	)
	require.NoError(t, err)

	// Domain from signing code's forkVersionForEpoch.
	signingForkVersion := forkVersionForEpoch(0, &cfg)
	signingDomain, err := fork.ComputeDomain(
		cfg.DomainBeaconProposer[:], signingForkVersion, gvr,
	)
	require.NoError(t, err)

	require.Equal(t, stateDomain, signingDomain,
		"signing domain must match genesis state domain at epoch 0")
}
