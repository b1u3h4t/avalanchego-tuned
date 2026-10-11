package liqpending

import (
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
)

func TestNoteEliteAndPoll(t *testing.T) {
	mu.Lock()
	ring = nil
	mu.Unlock()

	to := eliteLiq
	data := make([]byte, 4+32*4)
	data[0], data[1], data[2], data[3] = 0xf8, 0x70, 0x83, 0x4b
	tx := types.NewTransaction(1, to, big.NewInt(0), 500_000, big.NewInt(40e9), data)
	Note(tx, common.HexToAddress("0x0e61d13e4de916929a305d4f740004464e1b4e8e"))
	Note(tx, common.Address{}) // dedupe

	views := PollViews()
	if len(views) != 1 {
		t.Fatalf("want 1 view, got %d", len(views))
	}
	if views[0].To != eliteLiq {
		t.Fatalf("to mismatch")
	}
	if PollViews() != nil && len(PollViews()) != 0 {
		t.Fatalf("ring should be empty after drain")
	}
}

func TestIgnoreRandomTo(t *testing.T) {
	mu.Lock()
	ring = nil
	mu.Unlock()

	to := common.HexToAddress("0x1111111111111111111111111111111111111111")
	data := []byte{0xf8, 0x70, 0x83, 0x4b, 0, 0, 0, 0}
	tx := types.NewTransaction(1, to, big.NewInt(0), 21000, big.NewInt(1e9), data)
	Note(tx, common.Address{})
	if views := PollViews(); len(views) != 0 {
		t.Fatalf("should ignore unknown to, got %d", len(views))
	}
}
