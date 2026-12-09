// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package ocrpending buffers Chainlink OCR2-looking mempool txs for liquidators.
// Avalanche maps eth "pending" blocks to tip (not mempool), and pending-tx filters
// are often empty for remote gossip — this ring is filled when txs hit GossipEthTxPool.
package ocrpending

import (
	"sync"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core/types"
)

const (
	selForward      = uint32(0x6fadcf72)
	selUpdateAnswer = uint32(0xa87a20ce)
	ringCap         = 64
)

// View is the JSON shape returned by eth_pollOcrMempool.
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

func isOcrSelector(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	sel := uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3])
	return sel == selForward || sel == selUpdateAnswer
}

// Note records an OCR-looking tx when it enters the local mempool (gossip or local).
func Note(tx *types.Transaction, from common.Address) {
	if tx == nil {
		return
	}
	data := tx.Data()
	if !isOcrSelector(data) {
		return
	}
	to := common.Address{}
	if tx.To() != nil {
		to = *tx.To()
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
