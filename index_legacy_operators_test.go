package kql

import "testing"

// Kusto keeps these older spellings as valid operators inside selectors.
// The syntax fixture matrix checks the same family against Microsoft's parser.
func TestIndexLegacyStringOperatorsAcrossAPIs(t *testing.T) {
	for _, op := range []string{"notcontains", "notcontainscs", "containscs", "like", "notlike", "likecs", "notlikecs"} {
		t.Run(op, func(t *testing.T) {
			query := `T | where X.[a ` + op + ` b] == 1`
			if diagnostics := Validate(query); len(diagnostics) != 0 {
				t.Fatalf("reference-valid index rejected: %v", diagnostics)
			}
			for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(t.Context(), query)} {
				if len(result.Errors) != 0 {
					t.Fatalf("reference-valid index rejected: %v", result.Errors)
				}
			}
		})
	}
}
