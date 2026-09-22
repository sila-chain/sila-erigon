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

package execution_client

import "github.com/sila-chain/sila-erigon/execution/engineapi/silaEngine_types"

type PayloadStatus int

const (
	PayloadStatusNone = iota
	PayloadStatusNotValidated
	PayloadStatusInvalidated
	PayloadStatusValidated
)

func newPayloadStatusByEngineStatus(status silaEngine_types.EngineStatus) PayloadStatus {
	switch status {
	case silaEngine_types.SyncingStatus, silaEngine_types.AcceptedStatus:
		return PayloadStatusNotValidated
	case silaEngine_types.InvalidStatus, silaEngine_types.InvalidBlockHashStatus:
		return PayloadStatusInvalidated
	case silaEngine_types.ValidStatus:
		return PayloadStatusValidated
	}
	return PayloadStatusNone
}
