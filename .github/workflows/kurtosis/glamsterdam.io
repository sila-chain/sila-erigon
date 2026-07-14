participants:
  - cl_type: lighthouse
    cl_image: silpandaops/lighthouse:glamsterdam-devnet-5
    el_type: erigon
    el_image: test/erigon:current
    el_log_level: "debug"
    el_extra_params: ["--experimental.bal"]
    supernode: true
    count: 3
global_log_level: 'debug'
network_params:
  preset: minimal
  seconds_per_slot: 6
  genesis_delay: 20
  fulu_fork_epoch: 0
  gloas_fork_epoch: 1
snooper_enabled: true
spamoor_params:
  image: silpandaops/spamoor:master
  spammers:
    - scenario: savm-fuzz
      config: {throughput: 50, payload_seed: "0x0200", funding_gas_limit: 200000}
    - scenario: eoatx
      config: {throughput: 50, gas_limit: 200000, funding_gas_limit: 200000}
    - scenario: deploytx
      config: {throughput: 10, bytecodes: "0x6000", gas_limit: 10000000, funding_gas_limit: 200000}
    - scenario: storagerefundtx
      config: {throughput: 20, slots_per_call: 500, funding_gas_limit: 200000}
    - scenario: setcodetx
      config: {throughput: 20, funding_gas_limit: 200000}
sila_genesis_generator_params:
  image: silpandaops/sila-genesis-generator:5.3.5
additional_services: [spamoor, assertoor]
assertoor_params:
  run_stability_check: false  # re-enable once go-sil2-client supports alpha.8 (#21442)
  run_block_proposal_check: true
  image: silpandaops/assertoor:master-0ad56fb  # switch to release tag when available (#21441)
