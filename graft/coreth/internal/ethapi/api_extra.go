// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package ethapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/rlp"

	"github.com/ava-labs/avalanchego/graft/coreth/core"
	"github.com/ava-labs/avalanchego/graft/coreth/liqpending"
	"github.com/ava-labs/avalanchego/graft/coreth/ocrpending"
	"github.com/ava-labs/avalanchego/graft/coreth/params"
	"github.com/ava-labs/avalanchego/graft/evm/rpc"
)

type DetailedExecutionResult struct {
	UsedGas    uint64        `json:"gas"`        // Total used gas but include the refunded gas
	ErrCode    int           `json:"errCode"`    // EVM error code
	Err        string        `json:"err"`        // Any error encountered during the execution(listed in core/vm/errors.go)
	ReturnData hexutil.Bytes `json:"returnData"` // Data from evm(function result or data supplied with revert opcode)
}

// GetChainConfig returns the chain config.
func (api *BlockChainAPI) GetChainConfig(context.Context) *params.ChainConfig {
	return api.b.ChainConfig()
}

// CallDetailed performs the same call as Call, but returns the full context
func (s *BlockChainAPI) CallDetailed(ctx context.Context, args TransactionArgs, blockNrOrHash rpc.BlockNumberOrHash, overrides *StateOverride) (*DetailedExecutionResult, error) {
	result, err := DoCall(ctx, s.b, args, blockNrOrHash, overrides, nil, s.b.RPCEVMTimeout(), s.b.RPCGasCap())
	if err != nil {
		return nil, err
	}

	reply := &DetailedExecutionResult{
		UsedGas:    result.UsedGas,
		ReturnData: result.ReturnData,
	}
	if result.Err != nil {
		if err, ok := result.Err.(rpc.Error); ok {
			reply.ErrCode = err.ErrorCode()
		}
		reply.Err = result.Err.Error()
	}
	// If the result contains a revert reason, try to unpack and return it.
	if len(result.Revert()) > 0 {
		err := newRevertError(result.Revert())
		reply.ErrCode = err.ErrorCode()
		reply.Err = err.Error()
	}
	return reply, nil
}

// Note: this API is moved directly from ./eth/api.go to ensure that it is available under an API that is enabled by
// default without duplicating the code and serving the same API in the original location as well without creating a
// cyclic import.
//
// BadBlockArgs represents the entries in the list returned when bad blocks are queried.
type BadBlockArgs struct {
	Hash   common.Hash            `json:"hash"`
	Block  map[string]interface{} `json:"block"`
	RLP    string                 `json:"rlp"`
	Reason *core.BadBlockReason   `json:"reason"`
}

// GetBadBlocks returns a list of the last 'bad blocks' that the client has seen on the network
// and returns them as a JSON list of block hashes.
func (s *BlockChainAPI) GetBadBlocks(context.Context) ([]*BadBlockArgs, error) {
	var (
		badBlocks, reasons = s.b.BadBlocks()
		results            = make([]*BadBlockArgs, 0, len(badBlocks))
	)
	for i, block := range badBlocks {
		var (
			blockRlp  string
			blockJSON map[string]interface{}
		)
		if rlpBytes, err := rlp.EncodeToBytes(block); err != nil {
			blockRlp = err.Error() // Hacky, but hey, it works
		} else {
			blockRlp = fmt.Sprintf("%#x", rlpBytes)
		}
		blockJSON = RPCMarshalBlock(block, true, true, s.b.ChainConfig())
		results = append(results, &BadBlockArgs{
			Hash:   block.Hash(),
			RLP:    blockRlp,
			Block:  blockJSON,
			Reason: reasons[i],
		})
	}
	return results, nil
}

// stateQueryBlockNumberAllowed returns a nil error if:
//   - the node is configured to accept any state query (the query window is zero)
//   - the block given has its number within the query window before the last accepted block.
//     This query window is set to [core.TipBufferSize] when running in a non-archive mode.
//
// Otherwise, it returns a non-nil error containing block number information.
func (s *BlockChainAPI) stateQueryBlockNumberAllowed(blockNumOrHash rpc.BlockNumberOrHash) (err error) {
	queryWindow := s.b.HistoricalProofQueryWindow()
	if s.b.IsArchive() && queryWindow == 0 {
		return nil
	}

	lastAcceptedNumber := s.b.LastAcceptedBlock().NumberU64()

	var number uint64
	if blockNumOrHash.BlockNumber != nil {
		number = uint64(blockNumOrHash.BlockNumber.Int64())
	} else if blockHash, ok := blockNumOrHash.Hash(); ok {
		block, err := s.b.BlockByHash(context.Background(), blockHash)
		if err != nil {
			return fmt.Errorf("failed to get block from hash: %w", err)
		} else if block == nil {
			return fmt.Errorf("block from hash %s doesn't exist", blockHash)
		}
		number = block.NumberU64()
	} else {
		return errors.New("block number or hash not provided")
	}

	var oldestAllowed uint64
	if lastAcceptedNumber > queryWindow {
		oldestAllowed = lastAcceptedNumber - queryWindow
	}
	if number >= oldestAllowed {
		return nil
	}
	return fmt.Errorf("block number %d is before the oldest allowed block number %d (window of %d blocks)",
		number, oldestAllowed, queryWindow)
}

// CallManyResult is one eth_callMany item.
type CallManyResult struct {
	ReturnData hexutil.Bytes `json:"returnData,omitempty"`
	Error      string        `json:"error,omitempty"`
}

// CallManyOptions controls eth_callMany state handling across items.
type CallManyOptions struct {
	// PersistState keeps successful call mutations for subsequent items (no
	// Revert). Used to simulate "apply OCR feed tx, then HF scan" in one RPC.
	// Failed/reverted items are still rolled back via Snapshot.
	PersistState bool `json:"persistState"`
}

// CallMany executes many eth_calls against a single StateDB open.
//
// Default (persistState=false / opts nil): Snapshot/Revert between items so
// originStorage stays warm while each call is isolated — large win for ThinPool
// HF batches that touch overlapping Aave slots.
//
// persistState=true: successful calls keep state mutations so later items see
// prior side effects (e.g. Chainlink transmit then batchGetUnderwaterUsers).
//
// RPC method: eth_callMany
// Optional 3rd arg: CallManyOptions (omitempty for older clients).
func (s *BlockChainAPI) CallMany(ctx context.Context, calls []TransactionArgs, blockNrOrHash *rpc.BlockNumberOrHash, opts *CallManyOptions) ([]CallManyResult, error) {
	if len(calls) == 0 {
		return []CallManyResult{}, nil
	}
	if blockNrOrHash == nil {
		latest := rpc.BlockNumberOrHashWithNumber(rpc.LatestBlockNumber)
		blockNrOrHash = &latest
	}
	persist := opts != nil && opts.PersistState
	timeout := s.b.RPCEVMTimeout()
	gasCap := s.b.RPCGasCap()

	var prefetcher callPrefetchBackend
	if p, ok := s.b.(callPrefetchBackend); ok {
		prefetcher = p
	}

	// Parallel isolated items: each worker borrows its own tip StateDB.
	// Do NOT prefetch on a throwaway parent StateDB (pprof: ~20% CPU double-paid).
	if !persist && len(calls) > 1 {
		if tipper, ok := s.b.(callStateBackend); ok {
			return executeCallManyParallel(ctx, s.b, *blockNrOrHash, calls, timeout, gasCap, tipper, prefetcher), ctx.Err()
		}
	}

	var (
		stateDB *state.StateDB
		header  *types.Header
		err     error
	)
	if tipper, ok := s.b.(interface {
		StateForCall(context.Context, rpc.BlockNumberOrHash) (*state.StateDB, *types.Header, error)
	}); ok {
		stateDB, header, err = tipper.StateForCall(ctx, *blockNrOrHash)
	} else {
		stateDB, header, err = s.b.StateAndHeaderByNumberOrHash(ctx, *blockNrOrHash)
	}
	if stateDB == nil || err != nil {
		return nil, err
	}
	if releaser, ok := s.b.(interface {
		ReleaseCallState(*types.Header, *state.StateDB)
	}); ok {
		defer releaser.ReleaseCallState(header, stateDB)
	}

	out := make([]CallManyResult, len(calls))

	// Sequential path: warm ThinPool/Aave once (shared StateDB). Skip per-user Exist.
	if prefetcher != nil && len(calls) > 0 {
		prefetcher.PrefetchCallState(stateDB, calls[0].To, calls[0].data())
	}
	for i := range calls {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		snap := stateDB.Snapshot()
		res, callErr := doCall(ctx, s.b, calls[i], stateDB, header, nil, nil, timeout, gasCap)
		failed := callErr != nil
		if !failed && res != nil {
			if len(res.Revert()) > 0 || res.Err != nil {
				failed = true
			}
		}
		if !persist || failed {
			stateDB.RevertToSnapshot(snap)
		}
		// persist && !failed: keep mutations for subsequent items

		if callErr != nil {
			out[i].Error = callErr.Error()
			continue
		}
		fillCallManyResult(&out[i], res, nil)
	}
	return out, nil
}

// SimulateAndSendRawTransaction decodes a signed raw tx, eth_calls it against tip
// (same state rules as eth_call), and only submits to the txpool if simulation succeeds.
// Cuts one RTT vs separate eth_call + eth_sendRawTransaction for liquidators.
//
// RPC method: eth_simulateAndSendRawTransaction
func (s *TransactionAPI) SimulateAndSendRawTransaction(ctx context.Context, input hexutil.Bytes) (common.Hash, error) {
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
	args := TransactionArgs{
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
	res, err := DoCall(ctx, s.b, args, latest, nil, nil, s.b.RPCEVMTimeout(), s.b.RPCGasCap())
	if err != nil {
		return common.Hash{}, fmt.Errorf("simulation failed: %w", err)
	}
	if len(res.Revert()) > 0 {
		return common.Hash{}, newRevertError(res.Revert())
	}
	if res.Err != nil {
		return common.Hash{}, fmt.Errorf("simulation failed: %w", res.Err)
	}
	return SubmitTransaction(ctx, s.b, tx)
}

// PollOcrMempool drains OCR2-looking txs observed entering the local mempool
// via gossip (forward/updateAnswer). Use this instead of eth_getBlockByNumber("pending")
// on Avalanche — "pending" is aliased to tip and will not show unconfirmed txs.
//
// RPC method: eth_pollOcrMempool
func (s *TransactionAPI) PollOcrMempool(context.Context) []ocrpending.View {
	return ocrpending.PollViews()
}

// PollLiqMempool drains competitor Aave liquidator txs observed entering the local
// mempool via gossip (elite 0x4acb / COMP 0x5f30 contracts). Used for gas+1 frontrun.
//
// RPC method: eth_pollLiqMempool
func (s *TransactionAPI) PollLiqMempool(context.Context) []liqpending.View {
	return liqpending.PollViews()
}

