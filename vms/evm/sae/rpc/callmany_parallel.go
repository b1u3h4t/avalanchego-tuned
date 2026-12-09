// Copyright (C) 2026, local liquidator optimization for avalanchego v1.15.1 SAE.
// Parallel eth_callMany item execution for isolated (persistState=false) batches.

package rpc

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/rpc"
)

// callManyItemParallelism caps in-RPC parallelism to avoid oversubscribing hosts.
func callManyItemParallelism(n int) int {
	if n <= 1 {
		return 1
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > n {
		workers = n
	}
	// Cap below GOMAXPROCS: liquidator also opens multiple callMany RPCs.
	if workers > 8 {
		workers = 8
	}
	if workers < 2 {
		workers = 2
	}
	return workers
}

func executeCallManyParallel(
	ctx context.Context,
	b *backend,
	blockNrOrHash rpc.BlockNumberOrHash,
	calls []ethapi.TransactionArgs,
	timeout time.Duration,
	gasCap uint64,
) []CallManyResult {
	out := make([]CallManyResult, len(calls))
	workers := callManyItemParallelism(len(calls))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	for i := range calls {
		if err := ctx.Err(); err != nil {
			break
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if err := ctx.Err(); err != nil {
				out[i].Error = err.Error()
				return
			}

			stateDB, header, err := b.StateForCall(ctx, blockNrOrHash)
			if stateDB == nil || err != nil {
				if err != nil {
					out[i].Error = err.Error()
				} else {
					out[i].Error = "state unavailable"
				}
				return
			}
			defer b.ReleaseCallState(header, stateDB)
			b.PrefetchCallState(stateDB, calls[i].To, callArgsData(calls[i]))

			snap := stateDB.Snapshot()
			res, callErr := doCallOnState(ctx, b, calls[i], stateDB, header, timeout, gasCap)
			stateDB.RevertToSnapshot(snap)
			if res == nil && callErr == nil {
				out[i].Error = "empty execution result"
				return
			}
			if callErr != nil && res == nil {
				out[i].Error = callErr.Error()
				return
			}
			if callErr != nil {
				out[i].Error = callErr.Error()
				return
			}
			fillCallManyResult(&out[i], res)
		}(i)
	}

	wg.Wait()
	return out
}
