// Copyright (C) 2026, local liquidator optimization for avalanchego v1.15.1 SAE.
// Shared tip StateDB pool: multi-root LRU so tip switches do not flush warm caches.

package rpc

import (
	"runtime"
	"sync"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"

	"github.com/ava-labs/avalanchego/vms/saevm/saedb"
)

const (
	// defaultTipStatePoolSize is the global max idle StateDBs across all tip roots.
	defaultTipStatePoolSize = 64
	// defaultTipRootLRU retains this many recent tip roots (MRU eviction).
	defaultTipRootLRU = 8
)

// tipStatePoolSizeForHost scales idle pooled StateDBs to CPU count (12-core ≈ 48).
func tipStatePoolSizeForHost() int {
	n := runtime.NumCPU() * 4
	if n < 16 {
		return 16
	}
	if n > defaultTipStatePoolSize {
		return defaultTipStatePoolSize
	}
	return n
}

// tipRootBucket holds idle StateDBs for one state root.
type tipRootBucket struct {
	root common.Hash
	idle []*state.StateDB
}

// tipStatePool lends tip StateDBs so parallel eth_calls can accumulate storage
// cache (originStorage) across borrows. Multiple recent tip roots are kept in
// an LRU so a tip advance does not discard the previous root's warm caches.
//
// Only eth_callMany / StateForCall use this pool. Tx submission and block
// production never borrow from it.
type tipStatePool struct {
	mu       sync.Mutex
	buckets  []*tipRootBucket // index 0 = LRU, last = MRU
	maxRoots int
	maxIdle  int // global idle budget across all roots
	idleN    int // current total idle count
	tracked  map[*state.StateDB]common.Hash
}

func newTipStatePool(maxIdle, maxRoots int) *tipStatePool {
	if maxIdle <= 0 {
		maxIdle = defaultTipStatePoolSize
	}
	if maxRoots <= 0 {
		maxRoots = defaultTipRootLRU
	}
	return &tipStatePool{
		maxIdle:  maxIdle,
		maxRoots: maxRoots,
		tracked:  make(map[*state.StateDB]common.Hash),
	}
}

func (p *tipStatePool) touchLocked(idx int) *tipRootBucket {
	b := p.buckets[idx]
	if idx == len(p.buckets)-1 {
		return b
	}
	copy(p.buckets[idx:], p.buckets[idx+1:])
	p.buckets[len(p.buckets)-1] = b
	return b
}

func (p *tipStatePool) getOrCreateLocked(root common.Hash) *tipRootBucket {
	for i, b := range p.buckets {
		if b.root == root {
			return p.touchLocked(i)
		}
	}
	b := &tipRootBucket{root: root}
	p.buckets = append(p.buckets, b)
	for len(p.buckets) > p.maxRoots {
		old := p.buckets[0]
		p.idleN -= len(old.idle)
		p.buckets = p.buckets[1:]
	}
	return b
}

func (p *tipStatePool) findLocked(root common.Hash) *tipRootBucket {
	for _, b := range p.buckets {
		if b.root == root {
			return b
		}
	}
	return nil
}

func (p *tipStatePool) borrow(opener saedb.StateDBOpener, header *types.Header) (*state.StateDB, error) {
	root := header.Root
	p.mu.Lock()
	b := p.getOrCreateLocked(root)
	if n := len(b.idle); n > 0 {
		s := b.idle[n-1]
		b.idle = b.idle[:n-1]
		p.idleN--
		p.tracked[s] = root
		p.mu.Unlock()
		return s, nil
	}
	p.mu.Unlock()

	s, err := opener.StateDB(root)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.tracked[s] = root
	p.mu.Unlock()
	return s, nil
}

func (p *tipStatePool) release(root common.Hash, s *state.StateDB) {
	if s == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	trackedRoot, ok := p.tracked[s]
	if !ok {
		return
	}
	delete(p.tracked, s)
	if trackedRoot != root {
		return
	}
	b := p.findLocked(root)
	if b == nil || p.idleN >= p.maxIdle {
		return
	}
	b.idle = append(b.idle, s)
	p.idleN++
}
