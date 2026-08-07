package ethapi

import (
	"encoding/json"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
)

func TestCallManyResultJSON(t *testing.T) {
	ok := CallManyResult{ReturnData: hexutil.Bytes{0xab, 0xcd}}
	b, err := json.Marshal(ok)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["returnData"]; !ok {
		t.Fatalf("missing returnData in %s", b)
	}
	if _, ok := m["error"]; ok {
		t.Fatalf("error should be omitted when empty: %s", b)
	}

	fail := CallManyResult{Error: "revert"}
	b, err = json.Marshal(fail)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["error"]; !ok {
		t.Fatalf("missing error in %s", b)
	}
}

func TestCallManyEmptyInput(t *testing.T) {
	// Structural: empty calls should be valid JSON array for RPC params shape.
	calls := []TransactionArgs{}
	raw, err := json.Marshal(calls)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "[]" {
		t.Fatalf("got %s", raw)
	}
	_ = common.Address{}
}

func TestCallManyOptionsJSON(t *testing.T) {
	opts := CallManyOptions{PersistState: true}
	b, err := json.Marshal(opts)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["persistState"] != true {
		t.Fatalf("persistState: %v in %s", m["persistState"], b)
	}
}
