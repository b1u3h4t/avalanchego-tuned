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

const (
	// Elite liquidator (0x4acb…) selector commonly seen on Avalanche.
	selElite = uint32(0xf870834b)
	// Competitor 0x5f30 liquidator selector.
	selComp5f30 = uint32(0xc35d5cb3)
	ringCap     = 128
)

var (
	eliteLiq = common.HexToAddress("0x4acbf41bd7e7600056a1b415e894f64a400aab23")
	compLiq  = common.HexToAddress("0x3f55d36c8729e0b37c8a5f8aebeb94cd32859bd0")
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

func isLiqSelector(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	sel := uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3])
	return sel == selElite || sel == selComp5f30
}

func isKnownLiqTo(to common.Address) bool {
	return to == eliteLiq || to == compLiq
}

// Note records a competitor liquidator-looking tx when it enters the local mempool.
func Note(tx *types.Transaction, from common.Address) {
	if tx == nil {
		return
	}
	toPtr := tx.To()
	if toPtr == nil {
		return
	}
	to := *toPtr
	data := tx.Data()
	if !isKnownLiqTo(to) && !isLiqSelector(data) {
		return
	}
	// Require selector match when to is known, or known to when selector matches
	// (avoid random contracts that collide on selector alone).
	if isKnownLiqTo(to) {
		if len(data) < 4 {
			return
		}
	} else if !isLiqSelector(data) {
		return
	} else {
		// selector-only without known to — skip (too noisy)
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
