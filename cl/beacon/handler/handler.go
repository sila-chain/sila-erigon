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

package handler

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/go-chi/chi/v5"

	"github.com/sila-chain/sila-erigon/cl/aggregation"
	"github.com/sila-chain/sila-erigon/cl/beacon/beacon_router_configuration"
	"github.com/sila-chain/sila-erigon/cl/beacon/beaconevents"
	"github.com/sila-chain/sila-erigon/cl/beacon/beaconhttp"
	"github.com/sila-chain/sila-erigon/cl/beacon/builder"
	"github.com/sila-chain/sila-erigon/cl/beacon/synced_data"
	"github.com/sila-chain/sila-erigon/cl/clparams"
	"github.com/sila-chain/sila-erigon/cl/cltypes"
	"github.com/sila-chain/sila-erigon/cl/cltypes/solid"
	"github.com/sila-chain/sila-erigon/cl/das"
	"github.com/sila-chain/sila-erigon/cl/persistence/blob_storage"
	"github.com/sila-chain/sila-erigon/cl/persistence/state/historical_states_reader"
	"github.com/sila-chain/sila-erigon/cl/phase1/core/state/lru"
	"github.com/sila-chain/sila-erigon/cl/phase1/execution_client"
	"github.com/sila-chain/sila-erigon/cl/phase1/forkchoice"
	"github.com/sila-chain/sila-erigon/cl/phase1/network/gossip"
	"github.com/sila-chain/sila-erigon/cl/phase1/network/services"
	"github.com/sila-chain/sila-erigon/cl/pool"
	"github.com/sila-chain/sila-erigon/cl/utils/sil_clock"
	"github.com/sila-chain/sila-erigon/cl/validator/attestation_producer"
	"github.com/sila-chain/sila-erigon/cl/validator/committee_subscription"
	"github.com/sila-chain/sila-erigon/cl/validator/sync_contribution_pool"
	"github.com/sila-chain/sila-erigon/cl/validator/validator_params"
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/sila-chain/sila-erigon/db/kv"
	"github.com/sila-chain/sila-erigon/db/snapshotsync"
	"github.com/sila-chain/sila-erigon/db/snapshotsync/freezeblocks"
	"github.com/sila-chain/sila-erigon/execution/engineapi/engine_types"
	"github.com/sila-chain/sila-erigon/node/gointerfaces/sentinelproto"
)

const maxBlobBundleCacheSize = 48 // 8 blocks worth of blobs

// Pre-fulu blob bundle structure to hold the commitment, blob, and KZG proof. (TODO: remove after electra fork)
type BlobBundle struct {
	Commitment common.Bytes48
	Blob       *cltypes.Blob
	KzgProofs  []common.Bytes48
}

// selfBuildPayload holds the execution payload and requests built by the local EL
// during self-build block production. Cached so broadcastBlock can construct the
// SignedExecutionPayloadEnvelope when the validator publishes the signed block.
// [New in Gloas:SIP7732]
type selfBuildPayload struct {
	Payload           *cltypes.Sil1Block
	ExecutionRequests *cltypes.ExecutionRequests
}

type ApiHandler struct {
	o   sync.Once
	mux *chi.Mux

	blockReader          freezeblocks.BeaconSnapshotReader
	indiciesDB           kv.RwDB
	netConfig            *clparams.NetworkConfig
	silClock             sil_clock.SilaClock
	beaconChainCfg       *clparams.BeaconChainConfig
	forkchoiceStore      forkchoice.ForkChoiceStorage
	operationsPool       pool.OperationsPool
	syncedData           synced_data.SyncedData
	stateReader          *historical_states_reader.HistoricalStatesReader
	sentinel             sentinelproto.SentinelClient
	blobStoage           blob_storage.BlobStorage
	columnStorage        blob_storage.DataColumnStorage
	caplinSnapshots      caplinBlobSnapshotReader
	caplinStateSnapshots *snapshotsync.CaplinStateSnapshots

	peerDas das.PeerDas
	version string // Node's version

	// pools
	randaoMixesPool sync.Pool

	// caches
	lighthouseInclusionCache sync.Map
	emitters                 *beaconevents.EventEmitter

	routerCfg *beacon_router_configuration.RouterConfiguration
	logger    log.Logger

	// Validator data structures
	validatorParams                    *validator_params.ValidatorParams
	blobBundles                        *lru.Cache[common.Bytes48, BlobBundle] // Keep recent bundled blobs from the execution layer.
	engine                             execution_client.ExecutionEngine
	elClientVersion                    atomic.Pointer[engine_types.ClientVersionV1] // Cached execution client version for default graffiti.
	elClientVersionFetching            atomic.Bool                                  // Guards a single in-flight background elClientVersion fetch.
	syncMessagePool                    sync_contribution_pool.SyncContributionPool
	committeeSub                       *committee_subscription.CommitteeSubscribeMgmt
	attestationProducer                attestation_producer.AttestationDataProducer
	slotWaitedForAttestationProduction *lru.Cache[uint64, struct{}]
	aggregatePool                      aggregation.AggregationPool

	// services
	syncCommitteeMessagesService     services.SyncCommitteeMessagesService
	syncContributionAndProofsService services.SyncContributionService
	aggregateAndProofsService        services.AggregateAndProofService
	attestationService               services.AttestationService
	voluntaryExitService             services.VoluntaryExitService
	blsToExecutionChangeService      services.BLSToExecutionChangeService
	proposerSlashingService          services.ProposerSlashingService
	builderClient                    builder.BuilderClient
	gossipManager                    gossip.Gossip
	enableMemoizedHeadState          bool

	// [New in Gloas:SIP7732]
	epbsPool                   *pool.EpbsPool
	executionPayloadBidService services.ExecutionPayloadBidService
	payloadAttestationService  services.PayloadAttestationService
	proposerPreferencesService services.ProposerPreferencesService
	// selfBuildPayloads caches the execution payload + requests built by the local
	// EL during self-build block production, keyed by the execution block hash.
	// When the validator publishes the signed block, broadcastBlock retrieves the
	// cached data, wraps it into a SignedExecutionPayloadEnvelope, and broadcasts
	// it on the execution_payload gossip topic so the block can reach FULL status.
	selfBuildPayloads *lru.Cache[common.Hash, *selfBuildPayload]
	// selfBuildEnvelopes caches the unsigned ExecutionPayloadEnvelope by slot so
	// the validator client can retrieve it via
	// GET /sil/v1/validator/execution_payload_envelope/{slot}/{builder_index}.
	// Populated during block production alongside selfBuildPayloads.
	// [New in Gloas:SIP7732]
	selfBuildEnvelopes *lru.Cache[uint64, *cltypes.ExecutionPayloadEnvelope]
}

func NewApiHandler(
	logger log.Logger,
	netConfig *clparams.NetworkConfig,
	silClock sil_clock.SilaClock,
	beaconChainConfig *clparams.BeaconChainConfig,
	indiciesDB kv.RwDB,
	forkchoiceStore forkchoice.ForkChoiceStorage,
	operationsPool pool.OperationsPool,
	rcsn freezeblocks.BeaconSnapshotReader,
	syncedData synced_data.SyncedData,
	stateReader *historical_states_reader.HistoricalStatesReader,
	sentinel sentinelproto.SentinelClient,
	version string,
	routerCfg *beacon_router_configuration.RouterConfiguration,
	emitters *beaconevents.EventEmitter,
	blobStoage blob_storage.BlobStorage,
	columnStorage blob_storage.DataColumnStorage,
	caplinSnapshots *freezeblocks.CaplinSnapshots,
	validatorParams *validator_params.ValidatorParams,
	attestationProducer attestation_producer.AttestationDataProducer,
	engine execution_client.ExecutionEngine,
	syncMessagePool sync_contribution_pool.SyncContributionPool,
	committeeSub *committee_subscription.CommitteeSubscribeMgmt,
	aggregatePool aggregation.AggregationPool,
	syncCommitteeMessagesService services.SyncCommitteeMessagesService,
	syncContributionAndProofs services.SyncContributionService,
	aggregateAndProofs services.AggregateAndProofService,
	attestationService services.AttestationService,
	voluntaryExitService services.VoluntaryExitService,
	blsToExecutionChangeService services.BLSToExecutionChangeService,
	proposerSlashingService services.ProposerSlashingService,
	builderClient builder.BuilderClient,
	caplinStateSnapshots *snapshotsync.CaplinStateSnapshots,
	gossipManager gossip.Gossip,
	enableMemoizedHeadState bool,
	peerDas das.PeerDas,
	epbsPool *pool.EpbsPool,
	executionPayloadBidService services.ExecutionPayloadBidService,
	payloadAttestationService services.PayloadAttestationService,
	proposerPreferencesService services.ProposerPreferencesService,
) *ApiHandler {
	blobBundles, err := lru.New[common.Bytes48, BlobBundle]("blobs", maxBlobBundleCacheSize)
	if err != nil {
		panic(err)
	}
	var blobSnapshots caplinBlobSnapshotReader
	if caplinSnapshots != nil {
		blobSnapshots = caplinSnapshots
	}

	slotWaitedForAttestationProduction, err := lru.New[uint64, struct{}]("slotWaitedForAttestationProduction", 1024)
	if err != nil {
		panic(err)
	}
	selfBuildPayloads, err := lru.New[common.Hash, *selfBuildPayload]("selfBuildPayloads", 4)
	if err != nil {
		panic(err)
	}
	selfBuildEnvelopes, err := lru.New[uint64, *cltypes.ExecutionPayloadEnvelope]("selfBuildEnvelopes", 4)
	if err != nil {
		panic(err)
	}
	return &ApiHandler{
		logger:                             logger,
		validatorParams:                    validatorParams,
		o:                                  sync.Once{},
		netConfig:                          netConfig,
		silClock:                           silClock,
		beaconChainCfg:                     beaconChainConfig,
		indiciesDB:                         indiciesDB,
		forkchoiceStore:                    forkchoiceStore,
		operationsPool:                     operationsPool,
		blockReader:                        rcsn,
		syncedData:                         syncedData,
		stateReader:                        stateReader,
		caplinStateSnapshots:               caplinStateSnapshots,
		peerDas:                            peerDas,
		slotWaitedForAttestationProduction: slotWaitedForAttestationProduction,
		randaoMixesPool: sync.Pool{New: func() any {
			return solid.NewHashVector(int(beaconChainConfig.EpochsPerHistoricalVector))
		}},
		sentinel:                         sentinel,
		version:                          version,
		routerCfg:                        routerCfg,
		emitters:                         emitters,
		blobStoage:                       blobStoage,
		columnStorage:                    columnStorage,
		caplinSnapshots:                  blobSnapshots,
		attestationProducer:              attestationProducer,
		blobBundles:                      blobBundles,
		engine:                           engine,
		syncMessagePool:                  syncMessagePool,
		committeeSub:                     committeeSub,
		aggregatePool:                    aggregatePool,
		syncCommitteeMessagesService:     syncCommitteeMessagesService,
		syncContributionAndProofsService: syncContributionAndProofs,
		aggregateAndProofsService:        aggregateAndProofs,
		attestationService:               attestationService,
		voluntaryExitService:             voluntaryExitService,
		blsToExecutionChangeService:      blsToExecutionChangeService,
		proposerSlashingService:          proposerSlashingService,
		builderClient:                    builderClient,
		gossipManager:                    gossipManager,
		enableMemoizedHeadState:          enableMemoizedHeadState,
		epbsPool:                         epbsPool,
		executionPayloadBidService:       executionPayloadBidService,
		payloadAttestationService:        payloadAttestationService,
		proposerPreferencesService:       proposerPreferencesService,
		selfBuildPayloads:                selfBuildPayloads,
		selfBuildEnvelopes:               selfBuildEnvelopes,
	}
}

func (a *ApiHandler) Init() {
	a.o.Do(func() {
		a.init()
	})
}
func (a *ApiHandler) init() {
	r := chi.NewRouter()
	a.mux = r

	r.Get("/", a.GetSilV1NodeHealth)

	if a.routerCfg.Lighthouse {
		r.Route("/lighthouse", func(r chi.Router) {
			r.Get("/validator_inclusion/{epoch}/global", beaconhttp.HandleEndpointFunc(a.GetLighthouseValidatorInclusionGlobal))
			r.Get("/validator_inclusion/{epoch}/{validator_id}", beaconhttp.HandleEndpointFunc(a.GetLighthouseValidatorInclusion))
		})
	}
	r.Route("/sil", func(r chi.Router) {
		r.Route("/v1", func(r chi.Router) {
			if a.routerCfg.Builder {
				r.Get("/builder/states/{state_id}/expected_withdrawals", beaconhttp.HandleEndpointFunc(a.GetSil1V1BuilderStatesExpectedWithdrawals))
			}
			if a.routerCfg.Events {
				r.Get("/events", a.EventSourceGetV1Events)
			}
			if a.routerCfg.Node {
				r.Route("/node", func(r chi.Router) {
					r.Get("/health", a.GetSilV1NodeHealth)
					r.Get("/version", beaconhttp.HandleEndpointFunc(a.GetSilV1NodeVersion))
					r.Get("/peer_count", beaconhttp.HandleEndpointFunc(a.GetSilV1NodePeerCount))
					r.Get("/peers", beaconhttp.HandleEndpointFunc(a.GetSilV1NodePeersInfos))
					r.Get("/peers/{peer_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1NodePeerInfos))
					r.Get("/identity", beaconhttp.HandleEndpointFunc(a.GetSilV1NodeIdentity))
					r.Get("/syncing", beaconhttp.HandleEndpointFunc(a.GetSilV1NodeSyncing))
				})
			}

			if a.routerCfg.Debug {
				r.Get("/debug/fork_choice", a.GetSilV1DebugBeaconForkChoice)
				r.Get("/debug/beacon/data_column_sidecars/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1DebugBeaconDataColumnSidecars))
			}
			if a.routerCfg.Config {
				r.Route("/config", func(r chi.Router) {
					r.Get("/spec", beaconhttp.HandleEndpointFunc(a.getSpec))
					r.Get("/deposit_contract", beaconhttp.HandleEndpointFunc(a.getDepositContract))
					r.Get("/fork_schedule", beaconhttp.HandleEndpointFunc(a.getForkSchedule))
				})
			}
			if a.routerCfg.Beacon {
				r.Route("/beacon", func(r chi.Router) {
					if a.routerCfg.Builder {
						r.Post("/blinded_blocks", beaconhttp.HandleEndpointFunc(a.PostSilV1BlindedBlocks))
					}
					r.Get("/blobs/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlobs))
					r.Route("/rewards", func(r chi.Router) {
						r.Post("/sync_committee/{block_id}", beaconhttp.HandleEndpointFunc(a.PostSilV1BeaconRewardsSyncCommittees))
						r.Get("/blocks/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconRewardsBlocks))
						r.Post("/attestations/{epoch}", beaconhttp.HandleEndpointFunc(a.PostSilV1BeaconRewardsAttestations))
					})
					r.Route("/headers", func(r chi.Router) {
						r.Get("/", beaconhttp.HandleEndpointFunc(a.getHeaders))
						r.Get("/{block_id}", beaconhttp.HandleEndpointFunc(a.getHeader))
					})
					r.Route("/blocks", func(r chi.Router) {
						r.Post("/", beaconhttp.HandleEndpointFunc(a.PostSilV1BeaconBlocks))
						r.Get("/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlock))
						r.Get("/{block_id}/attestations", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlockAttestations))
						r.Get("/{block_id}/root", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlockRoot))
					})
					r.Get("/genesis", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconGenesis))
					r.Get("/blinded_blocks/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BlindedBlock))
					r.Route("/pool", func(r chi.Router) {
						r.Get("/voluntary_exits", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolVoluntaryExits))
						r.Post("/voluntary_exits", a.PostSilV1BeaconPoolVoluntaryExits)
						r.Get("/attester_slashings", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolAttesterSlashings))
						r.Post("/attester_slashings", a.PostSilV1BeaconPoolAttesterSlashings)
						r.Get("/proposer_slashings", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolProposerSlashings))
						r.Post("/proposer_slashings", a.PostSilV1BeaconPoolProposerSlashings)
						r.Get("/bls_to_execution_changes", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolBLSExecutionChanges))
						r.Post("/bls_to_execution_changes", a.PostSilV1BeaconPoolBlsToExecutionChanges)
						r.Get("/attestations", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolAttestations))
						r.Post("/attestations", a.PostSilV1BeaconPoolAttestations) // deprecate after electra fork
						r.Post("/sync_committees", a.PostSilV1BeaconPoolSyncCommittees)
						// [New in Gloas:SIP7732]
						r.Get("/payload_attestations", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolPayloadAttestations))
						r.Post("/payload_attestations", a.PostSilV1BeaconPoolPayloadAttestations)
						r.Get("/proposer_preferences", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolProposerPreferences))
						r.Post("/proposer_preferences", a.PostSilV1BeaconPoolProposerPreferences)
					})
					r.Route("/light_client", func(r chi.Router) {
						r.Get("/bootstrap/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconLightClientBootstrap))
						r.Get("/optimistic_update", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconLightClientOptimisticUpdate))
						r.Get("/finality_update", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconLightClientFinalityUpdate))
						r.Get("/updates", a.GetSilV1BeaconLightClientUpdates)
					})
					r.Get("/blob_sidecars/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlobSidecars))
					// [New in Gloas:SIP7732]
					r.Get("/execution_payload_envelope/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconExecutionPayloadEnvelope))
					r.Get("/execution_payload_envelopes/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconExecutionPayloadEnvelope))
					r.Post("/execution_payload_envelope", a.PostSilV1BeaconExecutionPayloadEnvelope)
					r.Post("/execution_payload_envelopes", a.PostSilV1BeaconExecutionPayloadEnvelope)
					r.Post("/execution_payload_bid", a.PostSilV1BeaconExecutionPayloadBid)
					r.Route("/states", func(r chi.Router) {
						r.Route("/{state_id}", func(r chi.Router) {
							r.Get("/randao", beaconhttp.HandleEndpointFunc(a.getRandao))
							r.Get("/committees", beaconhttp.HandleEndpointFunc(a.getCommittees))
							r.Get("/sync_committees", beaconhttp.HandleEndpointFunc(a.getSyncCommittees)) // otterscan
							r.Get("/finality_checkpoints", beaconhttp.HandleEndpointFunc(a.getFinalityCheckpoints))
							r.Get("/root", beaconhttp.HandleEndpointFunc(a.getStateRoot))
							r.Get("/fork", beaconhttp.HandleEndpointFunc(a.getStateFork))
							r.Get("/validators", a.GetSilV1BeaconStatesValidators)
							r.Post("/validators", a.PostSilV1BeaconStatesValidators)
							r.Get("/validator_balances", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconValidatorsBalances))
							r.Post("/validator_balances", beaconhttp.HandleEndpointFunc(a.PostSilV1BeaconValidatorsBalances))
							r.Get("/validators/{validator_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconStatesValidator))
							r.Get("/validator_identities", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorIdentities))
							r.Get("/pending_consolidations", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconStatesPendingConsolidations))
							r.Get("/pending_deposits", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconStatesPendingDeposits))
							r.Get("/pending_partial_withdrawals", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconStatesPendingPartialWithdrawals))
							r.Get("/proposer_lookahead", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconStatesProposerLookahead))
						})
					})
				})
			}
			if a.routerCfg.Validator {
				r.Route("/validator", func(r chi.Router) {
					r.Route("/duties", func(r chi.Router) {
						r.Post("/attester/{epoch}", beaconhttp.HandleEndpointFunc(a.getAttesterDuties))
						r.Get("/proposer/{epoch}", beaconhttp.HandleEndpointFunc(a.getDutiesProposer))
						r.Post("/sync/{epoch}", beaconhttp.HandleEndpointFunc(a.getSyncDuties))
						// [New in Gloas:SIP7732]
						r.Post("/ptc/{epoch}", beaconhttp.HandleEndpointFunc(a.PostSilV1ValidatorDutiesPtc))
					})
					r.Get("/blinded_blocks/{slot}", http.NotFound) // deprecated
					r.Get("/attestation_data", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorAttestationData))
					r.Get("/aggregate_attestation", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorAggregateAttestation)) // deprecated
					r.Post("/aggregate_and_proofs", a.PostSilV1ValidatorAggregatesAndProof)
					r.Post("/beacon_committee_subscriptions", a.PostSilV1ValidatorBeaconCommitteeSubscription)
					r.Post("/sync_committee_subscriptions", a.PostSilV1ValidatorSyncCommitteeSubscriptions)
					r.Get("/sync_committee_contribution", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorSyncCommitteeContribution))
					r.Post("/contribution_and_proofs", a.PostSilV1ValidatorContributionsAndProofs)
					r.Post("/prepare_beacon_proposer", a.PostSilV1ValidatorPrepareBeaconProposal)
					r.Post("/liveness/{epoch}", beaconhttp.HandleEndpointFunc(a.liveness))
					// [New in Gloas:SIP7732]
					r.Get("/payload_attestation_data/{slot}", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorPayloadAttestationData))
					r.Post("/proposer_preferences", a.PostSilV1ValidatorProposerPreferences)
					r.Get("/execution_payload_bid/{slot}/{builder_index}", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorExecutionPayloadBid))
					r.Get("/execution_payload_envelope/{slot}/{builder_index}", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorExecutionPayloadEnvelope))
					r.Get("/execution_payload_envelopes/{slot}", beaconhttp.HandleEndpointFunc(a.GetSilV1ValidatorExecutionPayloadEnvelopeBySlot))
					if a.routerCfg.Builder {
						r.Post("/register_validator", beaconhttp.HandleEndpointFunc(a.PostSilV1BuilderRegisterValidator))
					}
				})
			}

		})
		r.Route("/v2", func(r chi.Router) {
			if a.routerCfg.Debug {
				r.Route("/debug", func(r chi.Router) {
					r.Route("/beacon", func(r chi.Router) {
						r.Get("/states/{state_id}", beaconhttp.HandleEndpointFunc(a.getFullState))
						r.Get("/heads", beaconhttp.HandleEndpointFunc(a.GetSilV2DebugBeaconHeads))
					})
				})
			}
			if a.routerCfg.Beacon {
				r.Route("/beacon", func(r chi.Router) {
					r.Route("/blocks", func(r chi.Router) {
						r.Post("/", beaconhttp.HandleEndpointFunc(a.PostSilV2BeaconBlocks))
						r.Get("/{block_id}", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlock))
						r.Get("/{block_id}/attestations", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconBlockAttestations))
					})
					r.Route("/pool", func(r chi.Router) {
						r.Get("/attestations", beaconhttp.HandleEndpointFunc(a.GetSilV2BeaconPoolAttestations))
						r.Post("/attestations", a.PostSilV2BeaconPoolAttestations)
						r.Get("/attester_slashings", beaconhttp.HandleEndpointFunc(a.GetSilV1BeaconPoolAttesterSlashings)) // reuse
						r.Post("/attester_slashings", a.PostSilV1BeaconPoolAttesterSlashings)                              // resue
					})
					if a.routerCfg.Builder {
						r.Post("/blinded_blocks", beaconhttp.HandleEndpointFunc(a.PostSilV2BlindedBlocks))
					}
				})
			}
			if a.routerCfg.Validator {
				r.Route("/validator", func(r chi.Router) {
					r.Route("/duties", func(r chi.Router) {
						r.Get("/proposer/{epoch}", beaconhttp.HandleEndpointFunc(a.getDutiesProposerV2))
					})
					r.Get("/blocks/{slot}", beaconhttp.HandleEndpointFunc(a.GetSilV3ValidatorBlock)) // deprecate
					r.Get("/aggregate_attestation", beaconhttp.HandleEndpointFunc(a.GetSilV2ValidatorAggregateAttestation))
					r.Post("/aggregate_and_proofs", a.PostSilV1ValidatorAggregatesAndProof) // reuse
				})
			}
		})
		if a.routerCfg.Validator {
			r.Get("/v3/validator/blocks/{slot}", beaconhttp.HandleEndpointFunc(a.GetSilV3ValidatorBlock))
			r.Get("/v4/validator/blocks/{slot}", beaconhttp.HandleEndpointFunc(a.GetSilV3ValidatorBlock))
		}
	})
}

func (a *ApiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.o.Do(func() {
		a.init()
	})
	a.mux.ServeHTTP(w, r)
}

func (a *ApiHandler) getHead() (common.Hash, uint64, int, error) {
	if a.enableMemoizedHeadState {
		if a.syncedData.Syncing() {
			return common.Hash{}, 0, http.StatusServiceUnavailable, errors.New("beacon node is syncing")
		}
		return a.syncedData.HeadRoot(), a.syncedData.HeadSlot(), 0, nil
	}
	blockRoot, blockSlot, err := a.forkchoiceStore.GetHead(nil)
	if err != nil {
		return common.Hash{}, 0, http.StatusInternalServerError, err
	}
	return blockRoot, blockSlot, 0, nil
}
