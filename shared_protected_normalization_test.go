package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestLiteralNormalizationRespectsSharedProtectedSpans(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"block comment decoy", `T /* | filter ignored */ | filter X==1`, `T /* | filter ignored */ | where X==1`},
		{"quote in block comment", `T /* " */ | filter X==1`, `T /* " */ | where X==1`},
		{"line comment decoy", "T // | filter ignored\n | filter X==1", "T // | filter ignored\n | where X==1"},
		{"quote in line comment", "T // \"\n | filter X==1", "T // \"\n | where X==1"},
		{"string", `T | where X==" | filter " | filter Y==1`, `T | where X==" | filter " | where Y==1`},
		{"verbatim", `T | where X==@" | filter " | filter Y==1`, `T | where X==@" | filter " | where Y==1`},
		{"multiline", "T | where X==``` | filter ``` | filter Y==1", "T | where X==``` | filter ``` | where Y==1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replaceAllOutsideStrings(tc.input, "| filter ", "| where "); got != tc.want {
				t.Fatalf("normalization = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFilterNormalizationAfterCommentQuotesPreservesSemantics(t *testing.T) {
	for _, query := range []string{`T /* " */ | filter X==1`, "T // \"\n | filter X==1"} {
		for _, value := range []any{ExtractConditions(query), ExtractConditionsContext(context.Background(), query), AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var result ParseResult
			if err = json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Errors) != 0 || result.ExpressionIncomplete || len(result.Conditions) != 1 || result.Conditions[0].Field != "X" || result.Conditions[0].Value != "1" {
				t.Fatalf("comment changed filter semantics: %s", encoded)
			}
			if result.Dataflow == nil || !result.Dataflow.Complete || len(result.Dataflow.Stages) != 1 || result.Dataflow.Stages[0].Source != "filter X==1" {
				t.Fatalf("comment changed authored stage: %s", encoded)
			}
		}
	}
}

func TestSharedProtectionCoversLiteralRewriteFamilies(t *testing.T) {
	for _, tc := range []struct{ old, replacement string }{
		{"| mvexpand ", "| mv-expand "},
		{"| mvapply ", "| mv-apply "},
		{"| filter ", "| where "},
		{"lookup kind=leftouter ", "lookup "},
		{"lookup kind=inner ", "lookup "},
		{"lookup kind=rightouter ", "lookup "},
		{"lookup kind=fullouter ", "lookup "},
		{".[", "["},
	} {
		t.Run(tc.old, func(t *testing.T) {
			input := "T /* " + tc.old + " */ " + tc.old + "X"
			want := "T /* " + tc.old + " */ " + tc.replacement + "X"
			if got := replaceAllOutsideStrings(input, tc.old, tc.replacement); got != want {
				t.Fatalf("normalization = %q, want %q", got, want)
			}
		})
	}
	for _, tc := range []struct{ input, old, replacement, want string }{
		{`a"b" tail`, `a"b"`, "X", `a"b" tail`},
		{`a"aa"aa`, `aa`, "X", `a"aa"X`},
		{`text`, "", "X", `text`},
	} {
		if got := replaceAllOutsideStrings(tc.input, tc.old, tc.replacement); got != tc.want {
			t.Errorf("replace(%q, %q) = %q, want %q", tc.input, tc.old, got, tc.want)
		}
	}
}

func TestSharedProtectionLongCommentAndMultipleEdits(t *testing.T) {
	comment := strings.Repeat("| filter ", 7000)
	input := "T /* " + comment + " */ | filter X==1 | filter Y==2"
	want := "T /* " + comment + " */ | where X==1 | where Y==2"
	if got := replaceAllOutsideStrings(input, "| filter ", "| where "); got != want {
		t.Fatal("long comment or multiple edits changed")
	}
}

func TestSharedProtectionPreservesSourceAcrossMultipleEdits(t *testing.T) {
	query := `T /* " */ | filter X==1 | filter Y==2`
	for _, result := range reservedFieldResults(t, query) {
		if len(result.Errors) != 0 || result.ExpressionIncomplete || len(result.Conditions) != 2 || result.Dataflow == nil || !result.Dataflow.Complete || len(result.Dataflow.Stages) != 2 {
			t.Fatalf("multiple filters lost semantics: %+v", result)
		}
		for i, want := range []struct{ field, source string }{{"X", "filter X==1"}, {"Y", "filter Y==2"}} {
			if result.Conditions[i].Field != want.field || result.Conditions[i].StageID != result.Dataflow.Stages[i].ID || result.Dataflow.Stages[i].Source != want.source {
				t.Fatalf("filter source or ownership changed: %+v", result)
			}
		}
	}
}
