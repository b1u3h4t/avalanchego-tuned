package ocrpending

import (
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/crypto"
)

func TestIsOcrSelectorForward(t *testing.T) {
	if !isOcrSelector([]byte{0x6f, 0xad, 0xcf, 0x72}) {
		t.Fatal("forward selector should match")
	}
	if !isOcrSelector([]byte{0xa8, 0x7a, 0x20, 0xce}) {
		t.Fatal("updateAnswer selector should match")
	}
	if isOcrSelector([]byte{0x12, 0x34, 0x56, 0x78}) {
		t.Fatal("random selector should not match")
	}
}

func TestNoteAndPollForward(t *testing.T) {
	_ = PollViews() // drain
	key, _ := crypto.GenerateKey()
	to := common.HexToAddress("0xd1da91dcc4ae9d304dd0f3904afa73d60321f691")
	data := append([]byte{0x6f, 0xad, 0xcf, 0x72}, make([]byte, 64)...)
	tx := types.NewTransaction(1, to, big.NewInt(0), 21000, big.NewInt(1e9), data)
	signed, err := types.SignTx(tx, types.NewEIP155Signer(big.NewInt(43114)), key)
	if err != nil {
		t.Fatal(err)
	}
	Note(signed, common.Address{})
	views := PollViews()
	if len(views) != 1 {
		t.Fatalf("want 1 view, got %d", len(views))
	}
	if views[0].To != to {
		t.Fatalf("to mismatch")
	}
	if views[0].Hash != signed.Hash() {
		t.Fatal("hash mismatch")
	}
	// drain empty
	if n := len(PollViews()); n != 0 {
		t.Fatalf("expected empty after drain, got %d", n)
	}
}

func TestNoteIgnoresNonOcr(t *testing.T) {
	_ = PollViews()
	key, _ := crypto.GenerateKey()
	to := common.HexToAddress("0x1111111111111111111111111111111111111111")
	data := append([]byte{0xde, 0xad, 0xbe, 0xef}, make([]byte, 4)...)
	tx := types.NewTransaction(1, to, big.NewInt(0), 21000, big.NewInt(1e9), data)
	signed, _ := types.SignTx(tx, types.NewEIP155Signer(big.NewInt(43114)), key)
	Note(signed, common.Address{})
	if n := len(PollViews()); n != 0 {
		t.Fatalf("non-ocr should not enter ring, got %d", n)
	}
}
