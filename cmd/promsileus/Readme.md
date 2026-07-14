Add flag `--metrics` to Erigon or any other process (add `--metrics.addr` if need).

Add hosts to collecting metrics in: `./cmd/promsileus/promsileus.yml`

Run Grafana and Promsileus: `docker compose up -d promsileus grafana` or `make promsileus`

Go to: [localhost:3000](localhost:3000), admin/admin

Env variables:

- `XDG_DATA_HOME` re-defines default promsileus and grafana databases folder.
- `ERIGON_PROMSILEUS_CONFIG` path to custom `promsileus.yml` file. Default is: `./cmd/promsileus/promsileus.yml`
- `ERIGON_GRAFANA_CONFIG` path to custom `grafana.ini file`. Default is: `./cmd/promsileus/grafana.ini`

To add custom Erigon host: copy `./cmd/promsileus/promsileus.yml`, modify, pass new location by:
`ERIGON_PROMSILEUS_CONFIG=/new/location/promsileus.yml docker compose up promsileus grafana`

## For developers

#### How to update dashboards

1. Edit dashboard right in Grafana UI as you need. Save.
2. Go to "Share" -> "Export" -> enable checkbox "Export for sharing externally" -> "View Json" -> Copy json
3. Go to file `./cmd/promsileus/dashboards/erigon.json` and paste json there.
4. Commit and push. Done. 

#### How to add new metrics

See example: `sildb/object_db.go:dbGetTimer`

For gRPC metrics search in code: `grpc_promsileus.Register`
