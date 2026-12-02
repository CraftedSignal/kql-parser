package kql

import "testing"

func TestSeparatedSingleQuotedSelectorTriviaMatchesReference(t *testing.T) {
	cases := []struct{ name, query, field, expression string }{
		{"standalone bracket-quoted projected column control", `T | project ['column']`, "", ""},
		{"unaliased project expression", `T | project Payload ['key']`, "", ""},
		{"space before static selector in projection", `T | project A=Payload ['key']`, "Payload", `Payload ['key']`},
		{"line comment before static selector in projection", "T | project A=Payload// selector gap\n['key']", "Payload", "Payload// selector gap\n['key']"},
		{"extend assignment", `T | extend A=Payload ['key']`, "Payload", `Payload ['key']`},
		{"extend after line comment", "T | extend A=Payload// selector gap\n['key']", "Payload", "Payload// selector gap\n['key']"},
		{"summarize assignment", `T | summarize A=any(Payload ['key'])`, "any(Payload.key)", ""},
		{"summarize after line comment", "T | summarize A=any(Payload// selector gap\n['key'])", "any(Payload.key)", ""},
		{"function call expression", `T | project A=tolower(Payload ['key'])`, "Payload", `tolower(Payload ['key'])`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if diagnostics := Validate(tc.query); len(diagnostics) != 0 {
				t.Fatalf("reference-valid syntax rejected: %v", diagnostics)
			}
			result := ExtractConditions(tc.query)
			if len(result.Errors) != 0 {
				t.Fatalf("errors = %v", result.Errors)
			}
			if tc.field != "" && (result.ComputedFields["A"] != tc.field || result.ComputedExpressions["A"] != tc.expression) {
				t.Fatalf("computed fields = %#v expressions=%#v; want source field %q and expression %q", result.ComputedFields, result.ComputedExpressions, tc.field, tc.expression)
			}
			if tc.name == "unaliased project expression" && (len(result.ProjectedFields) != 1 || result.ProjectedFields[0] != "Payload.key") {
				t.Fatalf("projected fields = %#v; want [Payload.key]", result.ProjectedFields)
			}
		})
	}
}

func TestBlockCommentBetweenProjectionSelectorBaseAndKeyRemainsInvalid(t *testing.T) {
	for _, query := range []string{
		`T | project A=Payload /* selector gap */ ['key']`,
		`T | where Payload /* selector gap */ ['key'] == 'x'`,
		`T | where Bag /* selector gap */ ["key"] == "x"`,
	} {
		diagnostics := Validate(query)
		if len(diagnostics) == 0 || diagnostics[0] != "block comments are not valid Kusto syntax; use // comments" {
			t.Errorf("Validate(%q) diagnostics = %v", query, diagnostics)
		}
		if result := ExtractConditions(query); len(result.Errors) == 0 {
			t.Errorf("ExtractConditions(%q) accepted invalid selector trivia: %+v", query, result)
		}
	}
}
