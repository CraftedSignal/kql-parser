package kql

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

type rootSourceCloneBudgetExpectation struct {
	MaxOutputItems                 int         `json:"max_output_items"`
	ExpectedErrorContains          string      `json:"expected_error_contains"`
	ExpectedOutputUsedAfterFailure int         `json:"expected_output_used_after_failure"`
	RootSource                     *RootSource `json:"root_source"`
}

func TestSemanticRootSourceCloneReservesOutputBudget(t *testing.T) {
	data, err := os.ReadFile("testdata/root_source_clone_budget_expectation.json")
	if err != nil {
		t.Fatal(err)
	}
	var expectation rootSourceCloneBudgetExpectation
	if err := json.Unmarshal(data, &expectation); err != nil {
		t.Fatal(err)
	}
	if expectation.RootSource == nil || expectation.MaxOutputItems < 1 || expectation.ExpectedErrorContains == "" {
		t.Fatal("root-source clone budget expectation is incomplete")
	}

	limits := defaultParseLimits()
	limits.maxOutputItems = expectation.MaxOutputItems
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	metadataBudgetFailure(t, expectation.ExpectedErrorContains, func() {
		semanticFromExtraction(&ParseResult{RootSource: expectation.RootSource}, budget)
	})
	if budget.output != expectation.ExpectedOutputUsedAfterFailure {
		t.Fatalf("output after RootSource clone reservation failure = %d, want %d", budget.output, expectation.ExpectedOutputUsedAfterFailure)
	}
}
