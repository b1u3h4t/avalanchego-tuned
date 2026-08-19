// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package gossip

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p"
	"github.com/ava-labs/avalanchego/snow/engine/enginetest"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/snow/validators/validatorstest"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/set"
)

func newTestValidators(t *testing.T, validatorIDs ...ids.NodeID) *p2p.Validators {
	t.Helper()
	valSet := make(map[ids.NodeID]*validators.GetValidatorOutput, len(validatorIDs))
	for _, id := range validatorIDs {
		valSet[id] = &validators.GetValidatorOutput{NodeID: id, Weight: 1}
	}
	return p2p.NewValidators(
		logging.NoLog{},
		constants.PrimaryNetworkID,
		&validatorstest.State{
			GetCurrentHeightF: func(context.Context) (uint64, error) {
				return 1, nil
			},
			GetValidatorSetF: func(context.Context, uint64, ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
				return valSet, nil
			},
		},
		time.Hour,
	)
}

func mustMarshalEmptyPullRequest(t *testing.T) []byte {
	t.Helper()
	bloomSet, err := NewBloomSet[tx](&setDouble{}, BloomSetConfig{})
	require.NoError(t, err)
	bf, salt := bloomSet.BloomFilter()
	b, err := MarshalAppRequest(bf.Marshal(), salt[:])
	require.NoError(t, err)
	return b
}

func TestNewSystem_NonValidatorPullDisabled(t *testing.T) {
	require := require.New(t)
	ctx := t.Context()

	apiNodeID := ids.GenerateTestNodeID()
	validatorID := ids.GenerateTestNodeID()

	sender := &enginetest.SenderStub{
		SentAppRequest: make(chan []byte, 8),
	}
	vset := newTestValidators(t, validatorID)
	network, err := p2p.NewNetwork(logging.NoLog{}, sender, prometheus.NewRegistry(), "", vset)
	require.NoError(err)
	require.NoError(network.Connected(ctx, validatorID, nil))

	bloomSet, err := NewBloomSet[tx](&setDouble{}, BloomSetConfig{})
	require.NoError(err)

	handler, pull, _, err := NewSystem[tx](
		apiNodeID, // not in validator set
		network,
		vset,
		bloomSet,
		marshaller{},
		SystemConfig{
			Log:       logging.NoLog{},
			Registry:  prometheus.NewRegistry(),
			Namespace: "test_eth_tx_gossip",
			PushGossipParams: BranchingFactor{
				Validators:    1,
				NonValidators: 2,
				Peers:         3,
			},
			PushRegossipParams: BranchingFactor{
				Validators: 1,
				Peers:      1,
			},
			AllowNonValidatorPull: false,
		},
	)
	require.NoError(err)

	// Non-validator must not initiate pull (ValidatorGossiper no-op).
	require.NoError(pull.Gossip(ctx))
	select {
	case <-sender.SentAppRequest:
		t.Fatal("expected no pull AppRequest when AllowNonValidatorPull=false")
	default:
	}

	// Non-validator AppRequest must be rejected.
	_, appErr := handler.AppRequest(ctx, apiNodeID, time.Time{}, mustMarshalEmptyPullRequest(t))
	require.ErrorIs(appErr, p2p.ErrNotValidator)

	// Validator AppRequest is accepted.
	_, appErr = handler.AppRequest(ctx, validatorID, time.Time{}, mustMarshalEmptyPullRequest(t))
	require.Nil(appErr)
}

func TestNewSystem_NonValidatorPullEnabled(t *testing.T) {
	require := require.New(t)
	ctx := t.Context()

	apiNodeID := ids.GenerateTestNodeID()
	validatorID := ids.GenerateTestNodeID()

	sender := &enginetest.SenderStub{
		SentAppRequest: make(chan []byte, 8),
	}
	vset := newTestValidators(t, validatorID)
	network, err := p2p.NewNetwork(logging.NoLog{}, sender, prometheus.NewRegistry(), "", vset)
	require.NoError(err)
	require.NoError(network.Connected(ctx, validatorID, nil))

	bloomSet, err := NewBloomSet[tx](&setDouble{}, BloomSetConfig{})
	require.NoError(err)

	handler, pull, push, err := NewSystem[tx](
		apiNodeID, // API / liquidator node
		network,
		vset,
		bloomSet,
		marshaller{},
		SystemConfig{
			Log:       logging.NoLog{},
			Registry:  prometheus.NewRegistry(),
			Namespace: "test_eth_tx_gossip_nv",
			PushGossipParams: BranchingFactor{
				Validators:    1,
				NonValidators: 80,
				Peers:         100,
			},
			PushRegossipParams: BranchingFactor{
				Validators:    1,
				NonValidators: 20,
				Peers:         40,
			},
			AllowNonValidatorPull: true,
		},
	)
	require.NoError(err)
	require.NotNil(push)

	// API node AppRequest must be served (throttled handler, not validator-only).
	_, appErr := handler.AppRequest(ctx, apiNodeID, time.Time{}, mustMarshalEmptyPullRequest(t))
	require.Nil(appErr)

	// Non-validator initiates pull against connected validators.
	require.NoError(pull.Gossip(ctx))
	select {
	case <-sender.SentAppRequest:
		// ok — at least one pull sample (pollSize may be >1)
	case <-time.After(2 * time.Second):
		t.Fatal("expected pull AppRequest when AllowNonValidatorPull=true")
	}
	// Drain any remaining samples from pollSize=3.
	for {
		select {
		case <-sender.SentAppRequest:
		default:
			return
		}
	}
}

func TestNewSystem_AcceptsNonValidatorPushFanout(t *testing.T) {
	require := require.New(t)

	sender := &enginetest.SenderStub{}
	vset := newTestValidators(t)
	network, err := p2p.NewNetwork(logging.NoLog{}, sender, prometheus.NewRegistry(), "", vset)
	require.NoError(err)

	bloomSet, err := NewBloomSet[tx](&setDouble{}, BloomSetConfig{})
	require.NoError(err)

	_, pull, push, err := NewSystem[tx](
		ids.GenerateTestNodeID(),
		network,
		vset,
		bloomSet,
		marshaller{},
		SystemConfig{
			Log:       logging.NoLog{},
			Registry:  prometheus.NewRegistry(),
			Namespace: "test_push_params",
			PushGossipParams: BranchingFactor{
				StakePercentage: 1.0,
				Validators:      200,
				NonValidators:   80,
				Peers:           100,
			},
			PushRegossipParams: BranchingFactor{
				Validators:    50,
				NonValidators: 20,
				Peers:         40,
			},
			AllowNonValidatorPull: true,
		},
	)
	require.NoError(err)
	require.NotNil(push)
	require.NotNil(pull)
	require.NoError((&BranchingFactor{Validators: 200, NonValidators: 80, Peers: 100}).Verify())
}

func TestValidatorGossiper_SkipsNonValidator(t *testing.T) {
	require := require.New(t)
	nodeID := ids.GenerateTestNodeID()
	calls := 0
	g := ValidatorGossiper{
		Gossiper: gossiperFunc(func(context.Context) error {
			calls++
			return nil
		}),
		NodeID:     nodeID,
		Validators: &testValidatorSet{validators: set.Set[ids.NodeID]{}},
	}
	require.NoError(g.Gossip(t.Context()))
	require.Equal(0, calls)
}
