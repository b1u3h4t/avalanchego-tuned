// Copyright (C) 2026, local liquidator optimization patch for avalanchego v1.14.2.
// Prefetch hot Aave / ThinPool accounts into StateDB before eth_call execution.

package eth

import (
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
)

// Avalanche C-Chain Aave V3 + ThinPool helpers (liquidator node).
var (
	addrAavePoolProvider = common.HexToAddress("0xa97684ead0e402dC232d5A977953DF7ECBaB3CDb")
	addrAavePool         = common.HexToAddress("0x794a61358D6845594F94dc1DB02A252b5b4814aD")
	addrAaveOracle       = common.HexToAddress("0xEBd36016B3eD09D4693Ed4251c67Bd858c3c7C9C")
	addrThinPoolV1       = common.HexToAddress("0xBc33829a6de904993368327BcB9e5fd4ed75004e")
	addrThinPoolV2       = common.HexToAddress("0x3b1a7c7b3ff1cd4469326654287c38f9e740231c")
	addrThinPoolV3       = common.HexToAddress("0x8bddb21e8061f7f2797c1365f01a8f5666362bb9")

	// Known Avalanche Aave V3 underlyings touched by HF scans.
	aaveHotAccounts = []common.Address{
		addrAavePoolProvider,
		addrAavePool,
		addrAaveOracle,
		addrThinPoolV1,
		addrThinPoolV2,
		addrThinPoolV3,
		common.HexToAddress("0xd586E7F844cEa2F87f50152665BCbc2C279D8d70"), // DAI.e
		common.HexToAddress("0x5947BB275c521040051D82396192181b413227A3"), // LINK.e
		common.HexToAddress("0xB97EF9Ef8734C71904D8002F8b6Bc66Dd9c48a6E"), // USDC
		common.HexToAddress("0x50b7545627a5162F82A992c33b87aDc75187B218"), // WBTC.e
		common.HexToAddress("0x49D5c2BdFfac6CE2BFdB6640F4F80f226bc10bAB"), // WETH.e
		common.HexToAddress("0x9702230A8Ea53601f5cD2dc00fDBc13d4dF4A8c7"), // USDt
		common.HexToAddress("0x63a72806098Bd3D9520cC43356dD78afe5D386D9"), // AAVE.e
		common.HexToAddress("0xB31f66AA3C1e785363F0875A1B74E27b85FD66c7"), // WAVAX
		common.HexToAddress("0x2b2C81e08f1Af8835a78Bb2A90AE924ACE0eA4bE"), // sAVAX
		common.HexToAddress("0xD24C2Ad096400B6FBcd2ad8B24E7acBc21A1da64"), // FRAX
		common.HexToAddress("0x5c49b268c9841AFF1Cc3B0a418ff5c3442eE3F3b"), // MAI
		common.HexToAddress("0x152b9d0FdC40C096757F570A51E494bd4b943E50"), // BTC.b
		common.HexToAddress("0x00000000eFE302BEAA2b3e6e1b18D08D69A9012a"), // AUSD
		common.HexToAddress("0xfc421ad3c883bf9e7c4f42dE845C4e4405799e73"), // GHO
		common.HexToAddress("0xc891eb4cbdeff6e073e859e987815ed1505c2acd"), // EURC
		common.HexToAddress("0x5d3a1Ff2b6BaB83b63cd9AD0787074081a52ef34"), // USDe
		common.HexToAddress("0x211Cc4DD073734dA055fbF44a2b4667d5E5fE5d2"), // sUSDe
		common.HexToAddress("0x7BfD4Ca2a6cF3a3fDdD645D10B323031AFe47Ff0"), // wrsETH
	}
)

// SetThinPoolV3 optionally overrides the V3 helper address used for prefetch.
func SetThinPoolV3(addr common.Address) {
	addrThinPoolV3 = addr
}

func isThinPoolCall(to *common.Address) bool {
	if to == nil {
		return false
	}
	a := *to
	return a == addrThinPoolV1 || a == addrThinPoolV2 || a == addrThinPoolV3
}

// prefetchAaveAccounts warms account trie + code for Aave/ThinPool hot contracts.
func prefetchAaveAccounts(statedb *state.StateDB) {
	if statedb == nil {
		return
	}
	for _, addr := range aaveHotAccounts {
		_ = statedb.Exist(addr)
		_ = statedb.GetCode(addr)
	}
}

// PrefetchCallTarget warms the call destination and, for ThinPool HF scans, Aave hot set.
// Exported for use from ethapi via backend hook.
func PrefetchCallTarget(statedb *state.StateDB, to *common.Address, data []byte) {
	if statedb == nil {
		return
	}
	if to != nil {
		_ = statedb.Exist(*to)
		_ = statedb.GetCode(*to)
	}
	if isThinPoolCall(to) {
		prefetchAaveAccounts(statedb)
		prefetchThinPoolUsers(statedb, data)
	}
}

// batchGetUnderwaterUsers(address[],uint256,uint256) selector
var selBatchUnderwater = [4]byte{0xab, 0x94, 0xd0, 0x38}

func prefetchThinPoolUsers(statedb *state.StateDB, data []byte) {
	if len(data) < 4+32 || statedb == nil {
		return
	}
	if data[0] != selBatchUnderwater[0] || data[1] != selBatchUnderwater[1] ||
		data[2] != selBatchUnderwater[2] || data[3] != selBatchUnderwater[3] {
		return
	}
	// ABI args start at data[4]; word0 = offset to address[] from start of args.
	off := bytesToInt(data[4:36])
	abs := 4 + off
	if abs < 4 || abs+32 > len(data) {
		return
	}
	n := bytesToInt(data[abs : abs+32])
	if n > 512 {
		n = 512
	}
	base := abs + 32
	for i := 0; i < n; i++ {
		start := base + i*32
		if start+32 > len(data) {
			break
		}
		var addr common.Address
		copy(addr[:], data[start+12:start+32])
		_ = statedb.Exist(addr)
	}
}

func bytesToInt(b []byte) int {
	n := 0
	for _, x := range b {
		n = (n << 8) | int(x)
	}
	return n
}
