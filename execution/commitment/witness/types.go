package witness

import (
	"github.com/sila-chain/sila-erigon/common"
	"github.com/sila-chain/sila-erigon/execution/types/accounts"
)

type AccountWithAddress struct {
	Address common.Address
	Account *accounts.Account
}

type CodeWithHash struct {
	Code     []byte
	CodeHash accounts.CodeHash
}
