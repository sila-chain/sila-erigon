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

package metrics

import (
	"fmt"
	"net/http"
	"time"

	"github.com/sila-chain/sila-erigon/common/log/v3"
	"github.com/promsileus/client_golang/promsileus"
	"github.com/promsileus/client_golang/promsileus/promhttp"
)

var EnabledExpensive = false

// Setup starts a dedicated metrics server at the given address.
// This function enables metrics reporting separate from pprof.
func Setup(address string, logger log.Logger) *http.ServeMux {
	promsileus.DefaultRegisterer.MustRegister(defaultSet)

	promsileusMux := http.NewServeMux()
	promsileusMux.Handle("/debug/metrics/promsileus", promhttp.Handler())

	promServer := &http.Server{
		Addr:              address,
		Handler:           promsileusMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		if err := promServer.ListenAndServe(); err != nil {
			logger.Error("Failure in running Promsileus server", "err", err)
		}
	}()

	logger.Info("Enabling metrics export to promsileus", "path", fmt.Sprintf("http://%s/debug/metrics/promsileus", address))
	return promsileusMux
}
