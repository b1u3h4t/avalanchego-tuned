package rpc

import (
	"runtime"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
)

func TestTipStatePoolMultiRootLRU(t *testing.T) {
	p := newTipStatePool(4, 2)

	r1 := common.HexToHash("0x01")
	r2 := common.HexToHash("0x02")
	r3 := common.HexToHash("0x03")

	s1 := new(state.StateDB)
	s2 := new(state.StateDB)

	p.mu.Lock()
	p.tracked[s1] = r1
	p.getOrCreateLocked(r1)
	p.mu.Unlock()
	p.release(r1, s1)

	p.mu.Lock()
	if got := len(p.findLocked(r1).idle); got != 1 {
		t.Fatalf("r1 idle=%d want 1", got)
	}
	if p.idleN != 1 {
		t.Fatalf("idleN=%d want 1", p.idleN)
	}
	p.mu.Unlock()

	p.mu.Lock()
	p.getOrCreateLocked(r2)
	p.getOrCreateLocked(r3)
	if p.findLocked(r1) != nil {
		t.Fatal("r1 should be LRU-evicted")
	}
	if p.idleN != 0 {
		t.Fatalf("idleN after eviction=%d want 0", p.idleN)
	}
	if p.findLocked(r2) == nil || p.findLocked(r3) == nil {
		t.Fatal("r2 and r3 should remain")
	}
	p.mu.Unlock()

	p.mu.Lock()
	p.tracked[s1] = r1
	p.mu.Unlock()
	p.release(r1, s1)
	p.mu.Lock()
	if p.findLocked(r1) != nil {
		t.Fatal("release must not resurrect evicted root")
	}
	p.mu.Unlock()

	p.mu.Lock()
	p.tracked[s2] = r2
	p.mu.Unlock()
	p.release(r2, s2)
	p.mu.Lock()
	if got := len(p.findLocked(r2).idle); got != 1 {
		t.Fatalf("r2 idle=%d want 1", got)
	}
	b := p.findLocked(r2)
	s := b.idle[0]
	b.idle = b.idle[:0]
	p.idleN--
	p.tracked[s] = r2
	p.mu.Unlock()
	if s != s2 {
		t.Fatal("expected to pop s2")
	}
}

func TestTipStatePoolGlobalIdleCap(t *testing.T) {
	p := newTipStatePool(2, 4)
	r1 := common.HexToHash("0xaa")
	r2 := common.HexToHash("0xbb")

	makeRelease := func(root common.Hash) {
		s := new(state.StateDB)
		p.mu.Lock()
		p.tracked[s] = root
		p.getOrCreateLocked(root)
		p.mu.Unlock()
		p.release(root, s)
	}

	makeRelease(r1)
	makeRelease(r1)
	makeRelease(r2)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.idleN != 2 {
		t.Fatalf("idleN=%d want 2", p.idleN)
	}
	if len(p.findLocked(r1).idle) != 2 {
		t.Fatalf("r1 idle=%d want 2", len(p.findLocked(r1).idle))
	}
	if n := len(p.findLocked(r2).idle); n != 0 {
		t.Fatalf("r2 idle=%d want 0 (global cap)", n)
	}
}

func TestTipStatePoolReleaseMismatch(t *testing.T) {
	p := newTipStatePool(2, 4)
	r1 := common.HexToHash("0x11")
	r2 := common.HexToHash("0x22")
	s := new(state.StateDB)

	p.mu.Lock()
	p.tracked[s] = r1
	p.getOrCreateLocked(r1)
	p.mu.Unlock()

	p.release(r2, s)
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.tracked[s]; ok {
		t.Fatal("tracked should be cleared")
	}
	if len(p.findLocked(r1).idle) != 0 {
		t.Fatal("mismatch release must not idle")
	}
}

func TestTipStatePoolSizeForHost(t *testing.T) {
	got := tipStatePoolSizeForHost()
	if got < 16 || got > defaultTipStatePoolSize {
		t.Fatalf("tipStatePoolSizeForHost()=%d want [16,%d]", got, defaultTipStatePoolSize)
	}
	want := runtime.NumCPU() * 4
	if want < 16 {
		want = 16
	}
	if want > defaultTipStatePoolSize {
		want = defaultTipStatePoolSize
	}
	if got != want {
		t.Fatalf("got %d want %d (NumCPU=%d)", got, want, runtime.NumCPU())
	}
}
