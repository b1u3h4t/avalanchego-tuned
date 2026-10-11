// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/rpc"

	"github.com/ava-labs/avalanchego/vms/saevm/liqpending"
	"github.com/ava-labs/avalanchego/vms/saevm/ocrpending"
)

// CallManyResult is one eth_callMany item.
type CallManyResult struct {
	ReturnData hexutil.Bytes `json:"returnData,omitempty"`
	Error      string        `json:"error,omitempty"`
}

// CallManyOptions controls eth_callMany state handling across items.
type CallManyOptions struct {
	// PersistState keeps successful call mutations for subsequent items.
	PersistState bool `json:"persistState"`
}

// CallMany executes many eth_calls against tip StateDB(s).
//
// Default (persistState=false): parallel workers each borrow a pooled tip
// StateDB so originStorage stays warm across items and RPCs.
// persistState=true: sequential on one borrowed StateDB, keeping successful
// mutations for subsequent items.
//
// RPC method: eth_callMany
func (c *customAPI) CallMany(ctx context.Context, calls []ethapi.TransactionArgs, blockNrOrHash *rpc.BlockNumberOrHash, opts *CallManyOptions) ([]CallManyResult, error) {
	if len(calls) == 0 {
		return []CallManyResult{}, nil
	}
	if blockNrOrHash == nil {
		latest := rpc.BlockNumberOrHashWithNumber(rpc.LatestBlockNumber)
		blockNrOrHash = &latest
	}
	persist := opts != nil && opts.PersistState
	timeout := c.b.RPCEVMTimeout()
	gasCap := c.b.RPCGasCap()

	// Parallel isolated items: each worker borrows its own tip StateDB.
	if !persist && len(calls) > 1 {
		return executeCallManyParallel(ctx, c.b, *blockNrOrHash, calls, timeout, gasCap), ctx.Err()
	}

	stateDB, header, err := c.b.StateForCall(ctx, *blockNrOrHash)
	if stateDB == nil || err != nil {
		return nil, err
	}
	defer c.b.ReleaseCallState(header, stateDB)

	out := make([]CallManyResult, len(calls))
	if len(calls) > 0 {
		c.b.PrefetchCallState(stateDB, calls[0].To, callArgsData(calls[0]))
	}
	for i := range calls {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		snap := stateDB.Snapshot()
		res, callErr := doCallOnState(ctx, c.b, calls[i], stateDB, header, timeout, gasCap)
		failed := callErr != nil
		if !failed && res != nil {
			if len(res.Revert()) > 0 || res.Err != nil {
				failed = true
			}
		}
		if !persist || failed {
			stateDB.RevertToSnapshot(snap)
		}
		if callErr != nil {
			out[i].Error = callErr.Error()
			continue
		}
		fillCallManyResult(&out[i], res)
	}
	return out, nil
}

func fillCallManyResult(out *CallManyResult, res *core.ExecutionResult) {
	if res == nil {
		out.Error = "empty execution result"
		return
	}
	if len(res.Revert()) > 0 {
		out.Error = ethapi.NewRevertError(res.Revert()).Error()
		return
	}
	if res.Err != nil {
		out.Error = res.Err.Error()
		return
	}
	out.ReturnData = res.Return()
}

// doCallOnState mirrors libevm internal ethapi.doCall against an already-open StateDB.
func doCallOnState(
	ctx context.Context,
	b *backend,
	args ethapi.TransactionArgs,
	stateDB *state.StateDB,
	header *types.Header,
	timeout time.Duration,
	globalGasCap uint64,
) (*core.ExecutionResult, error) {
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	blockCtx := core.NewEVMBlockContext(header, b.ChainContext(), &header.Coinbase)
	msg, err := args.ToMessage(globalGasCap, blockCtx.BaseFee)
	if err != nil {
		return nil, err
	}
	evm := b.GetEVM(ctx, msg, stateDB, header, &vm.Config{NoBaseFee: true}, &blockCtx)

	go func() {
		<-ctx.Done()
		evm.Cancel()
	}()

	gp := new(core.GasPool).AddGas(math.MaxUint64)
	result, err := core.ApplyMessage(evm, msg, gp)
	if err := stateDB.Error(); err != nil {
		return nil, err
	}
	if evm.Cancelled() {
		return nil, fmt.Errorf("execution aborted (timeout = %v)", timeout)
	}
	if err != nil {
		return result, fmt.Errorf("err: %w (supplied gas %d)", err, msg.GasLimit)
	}
	return result, nil
}

// SimulateAndSendRawTransaction decodes a signed raw tx, eth_calls it against tip,
// and only submits to the txpool if simulation succeeds.
//
// RPC method: eth_simulateAndSendRawTransaction
func (c *customAPI) SimulateAndSendRawTransaction(ctx context.Context, input hexutil.Bytes) (common.Hash, error) {
	tx := new(types.Transaction)
	if err := tx.UnmarshalBinary(input); err != nil {
		return common.Hash{}, err
	}
	from, err := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
	if err != nil {
		return common.Hash{}, fmt.Errorf("invalid sender: %w", err)
	}
	to := tx.To()
	gas := hexutil.Uint64(tx.Gas())
	value := (*hexutil.Big)(tx.Value())
	nonce := hexutil.Uint64(tx.Nonce())
	data := hexutil.Bytes(tx.Data())
	args := ethapi.TransactionArgs{
		From:  &from,
		To:    to,
		Gas:   &gas,
		Value: value,
		Nonce: &nonce,
		Data:  &data,
	}
	if tx.GasPrice() != nil {
		gp := (*hexutil.Big)(tx.GasPrice())
		args.GasPrice = gp
	}
	latest := rpc.BlockNumberOrHashWithNumber(rpc.LatestBlockNumber)
	res, err := ethapi.DoCall(ctx, c.b, args, latest, nil, nil, c.b.RPCEVMTimeout(), c.b.RPCGasCap())
	if err != nil {
		return common.Hash{}, fmt.Errorf("simulation failed: %w", err)
	}
	if len(res.Revert()) > 0 {
		return common.Hash{}, ethapi.NewRevertError(res.Revert())
	}
	if res.Err != nil {
		return common.Hash{}, fmt.Errorf("simulation failed: %w", res.Err)
	}
	if err := c.b.SendTx(ctx, tx); err != nil {
		return common.Hash{}, err
	}
	return tx.Hash(), nil
}

// PollOcrMempool drains OCR2-looking txs observed entering the local mempool.
//
// RPC method: eth_pollOcrMempool
func (c *customAPI) PollOcrMempool(context.Context) []ocrpending.View {
	return ocrpending.PollViews()
}

// PollLiqMempool drains competitor Aave liquidator txs observed entering the local mempool.
//
// RPC method: eth_pollLiqMempool
func (c *customAPI) PollLiqMempool(context.Context) []liqpending.View {
	return liqpending.PollViews()
}
