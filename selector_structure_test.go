package kql

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestSelectorExpressionsUseKustoExpressionSyntax(t *testing.T) {
	invalid := []string{
		`T | where Payload[p ? q] == 1`,
		`T | where Payload[p.] == 1`,
		`T | where Payload[1 2] == 1`,
		`T | where Payload[dynamic([1,])] == 1`,
		`T | where dynamic([1])[p +] == 1`,
		`T | where Payload[p[1 +]] == 1`,
		`T | where Payload[p][q +] == 1`,
		`T | where Payload[p + /*x*/ ] == 1`,
		"T | where Payload[p\nq] == 1",
	}
	for _, query := range invalid {
		t.Run(query, func(t *testing.T) {
			if errs := Validate(query); len(errs) == 0 {
				t.Fatalf("Validate accepted malformed selector %q", query)
			}
			if result := ExtractConditions(query); len(result.Errors) == 0 {
				t.Fatalf("ExtractConditions accepted malformed selector %q", query)
			}
		})
	}
}

func TestSelectorStructurePreservesValidQuotedAndNestedExpressions(t *testing.T) {
	valid := []string{
		`T | where Payload[p + 1] == 1`,
		`T | where Payload[not] == 1`,
		`T | where Payload[p[1]] == 1`,
		`T | where Payload[p == 1] == 1`,
		`T | where Payload[p][q + 1] == 1`,
		`T | where Payload[p + dynamic([1])] == 1`,
		`T | where Payload['special key'] == 1`,
		`T | where ['special field'] == 1`,
		`T | where dynamic([1])[0] == 1`,
		`database("D").['Table Name'] | where X == 1`,
	}
	for _, query := range valid {
		t.Run(query, func(t *testing.T) {
			if errs := Validate(query); len(errs) != 0 {
				t.Fatalf("Validate rejected valid selector %q: %v", query, errs)
			}
		})
	}
}

func TestSelectorStructureChecksFunctionBodies(t *testing.T) {
	query := `let f = (x:string) { T | where Payload[p ? q] == 1 }; T | invoke f()`
	if errs := Validate(query); len(errs) == 0 {
		t.Fatalf("Validate accepted malformed selector in function body %q", query)
	}
}

func TestSelectorStructureBatchUDFFailsClosedAndKeepsUnsupportedDataflow(t *testing.T) {
	invalid := ParseBatch(`let f=(x:long){T | where Payload[p +] == 1}; T | invoke f(1)`)
	if len(invalid.Errors) == 0 && (len(invalid.Results) != 1 || len(invalid.Results[0].Result.Errors) == 0) {
		t.Fatalf("ParseBatch accepted malformed selector in UDF declaration: %+v", invalid)
	}
	valid := ParseBatch(`let f=(x:long){T | where Payload[p + 1] == 1}; T | invoke f(1)`)
	if len(valid.Errors) != 0 || len(valid.Results) != 1 || !legacyInvalidInvokeDiagnostic(valid.Results[0].Result) {
		t.Fatalf("ParseBatch result = %+v, want an incomplete invocation argument diagnostic", valid)
	}
}

func TestSelectorStructureMatchesPinnedReferenceMatrices(t *testing.T) {
	// Captured from Microsoft Kusto.Language 12.4.1 via the generators under
	// tools/kusto-reference-oracle. The UDF matrix is also exercised through
	// both batch APIs because declarations take a separate validation path.
	for _, file := range []string{"testdata/kql_top_selector_oracle.json", "testdata/kql_udf_selector_oracle.json", "testdata/kql_selector_adversarial_oracle.json", "testdata/kql_selector_adversarial_nested_oracle.json"} {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var cases []struct {
				Query string `json:"query"`
				Valid bool   `json:"valid"`
			}
			if err := json.Unmarshal(data, &cases); err != nil {
				t.Fatal(err)
			}
			wantCases := 300
			if strings.Contains(file, "adversarial_oracle") {
				wantCases = 78
			} else if strings.Contains(file, "adversarial_nested") {
				wantCases = 144
			}
			if len(cases) != wantCases {
				t.Fatalf("expected %d pinned oracle cases, got %d", wantCases, len(cases))
			}
			for i, tc := range cases {
				err := Validate(tc.Query)
				if (len(err) == 0) != tc.Valid {
					t.Errorf("case %d: Validate(%q) errors=%v, oracle valid=%v", i, tc.Query, err, tc.Valid)
				}
				if strings.Contains(file, "udf") {
					batchErr := ValidateBatch(tc.Query)
					if (len(batchErr) == 0) != tc.Valid {
						t.Errorf("case %d: ValidateBatch(%q) errors=%v, oracle valid=%v", i, tc.Query, batchErr, tc.Valid)
					}
					parsed := ParseBatch(tc.Query)
					if !tc.Valid && len(parsed.Errors) == 0 && (len(parsed.Results) != 1 || len(parsed.Results[0].Result.Errors) == 0) {
						t.Errorf("case %d: ParseBatch(%q) did not fail closed: %+v", i, tc.Query, parsed)
					}
					if tc.Valid && (len(parsed.Errors) != 0 || len(parsed.Results) != 1 || !legacyInvalidInvokeDiagnostic(parsed.Results[0].Result)) {
						t.Errorf("case %d: ParseBatch(%q) lost the incomplete invocation argument diagnostic: %+v", i, tc.Query, parsed)
					}
				}
			}
		})
	}
}

// These fixtures are selector syntax oracles. Their scalar-only UDF does not
// accept invoke's implicit rowset actual, so extraction must diagnose binding.
func legacyInvalidInvokeDiagnostic(result *ParseResult) bool {
	if result.BindingGraph == nil || result.BindingGraph.Complete || result.Dataflow == nil || result.Dataflow.Complete {
		return false
	}
	var declarationID string
	for _, d := range result.BindingGraph.Declarations {
		if d.Name == "f" || d.Name == "F" {
			declarationID = d.ID
		}
	}
	for _, call := range result.BindingGraph.Invocations {
		if call.DeclarationID != declarationID {
			continue
		}
		if call.Complete || call.Body != nil {
			return false
		}
		for _, d := range call.Diagnostics {
			if d.Code == "unsupported_binding_dataflow" && (d.Message == "implicit invoke input requires a tabular first formal" || d.Message == "function declaration ownership is incomplete") {
				return true
			}
		}
	}
	return false
}
