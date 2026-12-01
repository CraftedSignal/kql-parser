package kql

import (
	"encoding/json"
	"os"
	"testing"
)

// The same fixtures are checked against the pinned Kusto semantic binder by
// tools/kusto-reference-oracle. These assertions compare our public inventories.
func TestKustoReferenceSourceBindings(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_bindings.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name    string   `json:"name"`
			Query   string   `json:"query"`
			Sources []string `json:"sources"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no reference binding cases")
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) { assertShortSourceAPIs(t, tc.Query, tc.Sources) })
	}
}
