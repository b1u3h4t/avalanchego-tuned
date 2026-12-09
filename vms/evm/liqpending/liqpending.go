// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package liqpending buffers competitor Aave liquidator mempool txs for frontrun.
// Filled when txs hit GossipEthTxPool (same path as ocrpending).
package liqpending

import (
	"sync"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core/types"
)

const ringCap = 128

var (
	// Classic V3
	eliteLiq = common.HexToAddress("0x4acbf41bd7e7600056a1b415e894f64a400aab23")
	compLiq  = common.HexToAddress("0x3f55d36c8729e0b37c8a5f8aebeb94cd32859bd0")
	// V4
	v4EliteE44 = common.HexToAddress("0xe44eea4c6c2085d590a4a6bea01cf83e87a37be5")
	v4CompD1f6 = common.HexToAddress("0xd1f6ca075b345c3532ee3957f0a32a0a0c881449")
	v4Comp1bfd = common.HexToAddress("0x1bfde6944d14a667b6f506288811da8fcc09812e")
	// Recent V3 winners (2026-09/10)
	compBb9a = common.HexToAddress("0xbb9a3b86da851f5fa7f13dab1a2f06291a774d75")
	comp7777 = common.HexToAddress("0x777e0fc6d730cc42b853dc66e9fa1d8700000000")
	compB5b8 = common.HexToAddress("0xb5b881e4eb800949af7affef038be4c7bc96d1af")
	compB2d3 = common.HexToAddress("0xb2d35561ecc160b71357e1822e83567486f3439a")
	comp5a1f = common.HexToAddress("0x5a1fde2f98912ebc0afd90a627ea042b3cfd406b")
)

// View is the JSON shape returned by eth_pollLiqMempool.
type View struct {
	Hash     common.Hash    `json:"hash"`
	From     common.Address `json:"from"`
	To       common.Address `json:"to"`
	GasPrice *hexutil.Big   `json:"gasPrice"`
	Input    hexutil.Bytes  `json:"input"`
}

type cached struct {
	hash     common.Hash
	from     common.Address
	to       common.Address
	gasPrice *hexutil.Big
	data     []byte
}

var (
	mu   sync.Mutex
	ring []cached
)

func isKnownLiqTo(to common.Address) bool {
	switch to {
	case eliteLiq, compLiq, v4EliteE44, v4CompD1f6, v4Comp1bfd,
		compBb9a, comp7777, compB5b8, compB2d3, comp5a1f:
		return true
	default:
		return false
	}
}

// Note records a competitor liquidator-looking tx when it enters the local mempool.
// Known liquidator `to` addresses are recorded regardless of selector (new faces use
// packed / non-4byte layouts). Selector-only matching is intentionally not used —
// too noisy on Avalanche.
func Note(tx *types.Transaction, from common.Address) {
	if tx == nil {
		return
	}
	toPtr := tx.To()
	if toPtr == nil {
		return
	}
	to := *toPtr
	if !isKnownLiqTo(to) {
		return
	}
	data := tx.Data()
	if len(data) < 4 {
		return
	}

	var gp *hexutil.Big
	if tx.GasPrice() != nil {
		gp = (*hexutil.Big)(tx.GasPrice())
	}
	dataCopy := append([]byte(nil), data...)
	h := tx.Hash()

	mu.Lock()
	defer mu.Unlock()
	for _, c := range ring {
		if c.hash == h {
			return
		}
	}
	ring = append(ring, cached{
		hash:     h,
		from:     from,
		to:       to,
		gasPrice: gp,
		data:     dataCopy,
	})
	if len(ring) > ringCap {
		ring = ring[len(ring)-ringCap:]
	}
}

// PollViews drains the ring (each tx returned at most once).
func PollViews() []View {
	mu.Lock()
	items := ring
	ring = nil
	mu.Unlock()

	out := make([]View, 0, len(items))
	for _, c := range items {
		out = append(out, View{
			Hash:     c.hash,
			From:     c.from,
			To:       c.to,
			GasPrice: c.gasPrice,
			Input:    c.data,
		})
	}
	return out
}
