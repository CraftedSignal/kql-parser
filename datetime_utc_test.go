package kql

import (
	"strings"
	"testing"
)

// Microsoft documents space-separated ISO 8601 UTC datetime literals:
// https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/datetime#iso-8601
func TestDatetimeSpaceUTC(t *testing.T) {
	for _, literal := range []string{
		"datetime(2014-11-08 15:55:55.123456Z)",
		"datetime(2014-11-08 15:55:55Z)",
	} {
		t.Run(literal, func(t *testing.T) {
			query := "T | where Timestamp >= " + literal
			if errs := Validate(query); len(errs) != 0 {
				t.Fatalf("Validate: %v", errs)
			}
			result := ExtractConditions(query)
			if len(result.Errors) != 0 || len(result.Conditions) != 1 {
				t.Fatalf("extraction: %+v", result)
			}
			rhs := result.Conditions[0].RHS
			if rhs == nil || rhs.Kind != OperandTyped || rhs.Source != literal {
				t.Fatalf("RHS = %+v, want typed original source %q", rhs, literal)
			}
			normalized := NormalizeQueryForDebug(query)
			if !strings.Contains(normalized, strings.Replace(literal, " ", "T", 1)) {
				t.Fatalf("UTC suffix lost in %q", normalized)
			}
		})
	}
}

func TestDatetimeSpaceUTCPreservesProtectedText(t *testing.T) {
	query := "T | where Message == \"datetime(2014-11-08 15:55:55Z)\" // datetime(2014-11-08 15:55:55Z)\n| where Timestamp > datetime(2014-11-08 15:55:55Z)"
	want := strings.Replace(query, "Timestamp > datetime(2014-11-08 15:55:55Z)", "Timestamp > datetime(2014-11-08T15:55:55Z)", 1)
	if got := NormalizeQueryForDebug(query); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
