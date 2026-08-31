package eth

import (
	"runtime"
	"testing"
)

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
