// Copyright (C) 2026, local liquidator optimization patch for avalanchego v1.14.2.
// Parallel eth_callMany item execution for isolated (persistState=false) batches.

package ethapi

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"

	"github.com/ava-labs/avalanchego/graft/coreth/core"
	"github.com/ava-labs/avalanchego/graft/evm/rpc"
)

type callStateBackend interface {
	StateForCall(context.Context, rpc.BlockNumberOrHash) (*state.StateDB, *types.Header, error)
	ReleaseCallState(*types.Header, *state.StateDB)
}

type callPrefetchBackend interface {
	PrefetchCallState(*state.StateDB, *common.Address, []byte)
}

// callManyItemParallelism caps in-RPC parallelism to avoid oversubscribing hosts.
func callManyItemParallelism(n int) int {
	if n <= 1 {
		return 1
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > n {
		workers = n
	}
	// Cap below GOMAXPROCS: liquidator also opens CALLMANY_PARALLEL RPCs.
	if workers > 8 {
		workers = 8
	}
	if workers < 2 {
		workers = 2
	}
	return workers
}

func fillCallManyResult(out *CallManyResult, res *core.ExecutionResult, callErr error) {
	if callErr != nil {
		out.Error = callErr.Error()
		return
	}
	if len(res.Revert()) > 0 {
		out.Error = newRevertError(res.Revert()).Error()
		return
	}
	if res.Err != nil {
		out.Error = res.Err.Error()
		return
	}
	out.ReturnData = res.Return()
}

func executeCallManyParallel(
	ctx context.Context,
	b Backend,
	blockNrOrHash rpc.BlockNumberOrHash,
	calls []TransactionArgs,
	timeout time.Duration,
	gasCap uint64,
	tipper callStateBackend,
	prefetcher callPrefetchBackend,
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

			stateDB, header, err := tipper.StateForCall(ctx, blockNrOrHash)
			if stateDB == nil || err != nil {
				if err != nil {
					out[i].Error = err.Error()
				} else {
					out[i].Error = "state unavailable"
				}
				return
			}
			defer tipper.ReleaseCallState(header, stateDB)
			if prefetcher != nil {
				prefetcher.PrefetchCallState(stateDB, calls[i].To, calls[i].data())
			}

			snap := stateDB.Snapshot()
			res, callErr := doCall(ctx, b, calls[i], stateDB, header, nil, nil, timeout, gasCap)
			stateDB.RevertToSnapshot(snap)
			if res == nil && callErr == nil {
				out[i].Error = "empty execution result"
				return
			}
			if res != nil {
				fillCallManyResult(&out[i], res, callErr)
				return
			}
			out[i].Error = callErr.Error()
		}(i)
	}

	wg.Wait()
	return out
}
