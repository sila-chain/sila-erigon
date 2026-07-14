package handlers

import (
	"testing"

	"github.com/sila-chain/sila-erigon/cl/clparams/initial_state"
	"github.com/sila-chain/sila-erigon/cl/utils/sil_clock"
	chainspec "github.com/sila-chain/sila-erigon/execution/chain/spec"
	"github.com/stretchr/testify/require"
)

func getSilClock(t *testing.T) sil_clock.SilaClock {
	s, err := initial_state.GetGenesisState(chainspec.SilaMainnetChainID)
	require.NoError(t, err)
	return sil_clock.NewSilaClock(s.GenesisTime(), s.GenesisValidatorsRoot(), s.BeaconConfig())
}
