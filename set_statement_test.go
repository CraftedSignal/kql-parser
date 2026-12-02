package kql

import (
	"context"
	"testing"
)

// Microsoft documents set OptionName [= OptionValue]. Microsoft language
// service 12.4.1 accepts the flags below and rejects missing names/values.
// https://learn.microsoft.com/en-us/kusto/query/set-statement
func TestValidateSetStatements(t *testing.T) {
	for _, query := range []string{
		"set notruncation; T",
		"let x = T | sort by ['set'] desc; x",
		"let x = T | sort by bag['set'] desc; x",
		"set notruncation; set deferpartialqueryfailures; T",
		"set notruncation // flag comment\n; T",
		"set notruncation=true; T",
		"set notruncation=false; T",
		"set query_results_cache_max_age=time(5m); T",
	} {
		if errs := Validate(query); len(errs) != 0 {
			t.Errorf("Validate(%q) = %v", query, errs)
		}
		if errs := ValidateContext(context.Background(), query); len(errs) != 0 {
			t.Errorf("ValidateContext(%q) = %v", query, errs)
		}
	}
}

func TestValidateRejectsMalformedSetStatements(t *testing.T) {
	for _, query := range []string{"set ; T", "set notruncation=; T", "set notruncation==true; T", "set notruncation T", "let a=1 set notruncation; T", "set notruncation set deferpartialqueryfailures; T"} {
		if errs := Validate(query); len(errs) == 0 {
			t.Errorf("Validate(%q) accepted malformed set statement", query)
		}
	}
}

func TestExtractConditionsAfterBareSetFlag(t *testing.T) {
	for _, query := range []string{"set notruncation; T | where x == 1", "set notruncation T | where x == 1"} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.Conditions) != 1 {
			t.Fatalf("ExtractConditions(%q): conditions = %#v; errors = %v", query, result.Conditions, result.Errors)
		}
	}
}

func TestExtractConditionsRetainsLegacySetAssignmentRecovery(t *testing.T) {
	result := ExtractConditions("set notruncation==true; T | where x == 1")
	if len(result.Conditions) != 1 {
		t.Fatalf("conditions = %#v; errors = %v", result.Conditions, result.Errors)
	}
}
