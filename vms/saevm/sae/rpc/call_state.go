// Copyright (C) 2026, local liquidator optimization for avalanchego v1.15.1 SAE.

package rpc

import (
	"context"
	"errors"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/rpc"

	"github.com/ava-labs/avalanchego/vms/saevm/blocks"
)

// StateForCall returns tip state from the shared pool when querying
// accepted/latest/pending, so eth_callMany can reuse warmed storage caches.
// Historical queries fall back to StateAndHeaderByNumberOrHash.
func (b *backend) StateForCall(ctx context.Context, blockNrOrHash rpc.BlockNumberOrHash) (*state.StateDB, *types.Header, error) {
	if b.tipState == nil {
		return b.StateAndHeaderByNumberOrHash(ctx, blockNrOrHash)
	}
	if blockNr, ok := blockNrOrHash.Number(); ok && isTipBlockNumber(blockNr) {
		if !b.config.ResolvePendingToLastExecuted {
			if blockNr == rpc.PendingBlockNumber {
				return nil, nil, errors.New("state not available for pending block")
			}
		}
		numOrHash := blockNrOrHash
		numOrHash.RequireCanonical = true
		n, _, err := blocks.ResolveRPCNumberOrHash(b, numOrHash)
		if err != nil {
			return nil, nil, err
		}
		bl, err := b.restoreExecutedBlock(ctx, rpc.BlockNumberOrHashWithNumber(rpc.BlockNumber(n))) //#nosec G115
		if err != nil {
			return nil, nil, err
		}
		header := executedHeader(bl)
		stateDb, err := b.tipState.borrow(b, header)
		if err != nil {
			return nil, nil, err
		}
		return stateDb, header, nil
	}
	return b.StateAndHeaderByNumberOrHash(ctx, blockNrOrHash)
}

// isTipBlockNumber reports whether bn should use the tip StateDB pool
// (latest/pending/safe/finalized aliases).
func isTipBlockNumber(bn rpc.BlockNumber) bool {
	switch bn {
	case rpc.LatestBlockNumber, rpc.PendingBlockNumber, rpc.SafeBlockNumber, rpc.FinalizedBlockNumber:
		return true
	default:
		return false
	}
}

// ReleaseCallState returns a tip StateDB to the pool after eth_callMany.
func (b *backend) ReleaseCallState(header *types.Header, stateDb *state.StateDB) {
	if header == nil || stateDb == nil || b.tipState == nil {
		return
	}
	b.tipState.release(header.Root, stateDb)
}

// PrefetchCallState warms Aave/ThinPool accounts before eth_call EVM execution.
func (b *backend) PrefetchCallState(stateDb *state.StateDB, to *common.Address, data []byte) {
	PrefetchCallTarget(stateDb, to, data)
}

// callArgsData returns calldata from TransactionArgs (Input preferred over Data).
func callArgsData(args ethapi.TransactionArgs) []byte {
	if args.Input != nil {
		return *args.Input
	}
	if args.Data != nil {
		return *args.Data
	}
	return nil
}
