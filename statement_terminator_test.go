package kql

import (
	"context"
	"testing"
)

// Syntax expectations cross-checked with Microsoft @kusto/language-service-next
// 12.4.1 (KS005: Expected: ; for missing delimiters), and
// https://learn.microsoft.com/en-us/kusto/query/statements.
func TestValidateRequiresStatementTerminators(t *testing.T) {
	for _, query := range []string{
		"let threshold = 5\nT | where x > threshold",
		"let threshold = 5 let other = 6; T | where x > threshold",
		"let threshold = 5 set notruncation = true; T",
		"set query_take_max_records = 5 T | where x == 1",
		"set query_datetimescope_column = \";\" T",
		"set query_take_max_records = 5 // ;\nT",
		"set query_take_max_records = 5 set notruncation = true; T",
		"let threshold = 5; set query_take_max_records = 5 T | where x > threshold",
	} {
		if errs := Validate(query); len(errs) == 0 {
			t.Errorf("Validate(%q) accepted a missing statement delimiter", query)
		}
		if errs := ValidateContext(context.Background(), query); len(errs) == 0 {
			t.Errorf("ValidateContext(%q) accepted a missing delimiter", query)
		}
	}
}

func TestValidateAcceptsStatementTerminators(t *testing.T) {
	for _, query := range []string{
		"set query_take_max_records = 5; T | where x == 1",
		"let a = \"let b = 2\"; T",
		"let ['a b']=1; T",
		"let a = ```let b = 2\nset notruncation = true```; T",
		"let a = dynamic({\"let\": \"set a=1\"}); T",
		"let f = (a:string) { T | where x==a }; T",
		"T | extend let = 1",
		"let a = 1; let b = 2; T",
		"let f = () { let a = 1; T }; T",
		"set query_take_max_records = 5; // a semicolon in a comment ;\nset notruncation = true; T",
		"let threshold = 5; set query_take_max_records = 5; T | where x > threshold",
	} {
		if errs := Validate(query); len(errs) != 0 {
			t.Errorf("Validate(%q) = %v", query, errs)
		}
	}
}

func TestExtractConditionsStillRecoversMissingStatementTerminator(t *testing.T) {
	result := ExtractConditions("set query_take_max_records = 5 T | where x == 1")
	if len(result.Conditions) != 1 {
		t.Fatalf("conditions = %#v; errors = %v", result.Conditions, result.Errors)
	}
}
