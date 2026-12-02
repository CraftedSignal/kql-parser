package kql

import "testing"

func TestSelectorComputedMetadataSkipsCommentAndLiteralKeys(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		expression string
		field      string
	}{
		{
			name:       "string base with line comment",
			query:      "T | project A='abc'[ // bogus\n P]",
			expression: "'abc'[ // bogus\n P]",
			field:      "P",
		},
		{
			name:       "string base with spaced function selector",
			query:      `T | project A='abc'[strlen (P)]`,
			expression: `'abc'[strlen (P)]`,
			field:      "P",
		},
		{
			name:       "string base with commented function selector",
			query:      "T | project A='abc'[strlen// comment\n(P)]",
			expression: "'abc'[strlen// comment\n(P)]",
			field:      "P",
		},
		{
			name:       "string base with spaced tostring selector",
			query:      `T | project A='abc'[tostring (P)]`,
			expression: `'abc'[tostring (P)]`,
			field:      "P",
		},
		{
			name:       "dynamic base with line comment",
			query:      "T | project A=dynamic([1])[ // bogus\n P]",
			expression: "dynamic([1])[ // bogus\n P]",
			field:      "P",
		},
		{
			name:       "line comment between column base and selector",
			query:      "T | project A=Payload// comment\n[P]",
			expression: "Payload// comment\n[P]",
			field:      "Payload",
		},
		{
			name:       "string literal key does not mask later dependency",
			query:      `T | project A='abc'["x"] + Q`,
			expression: `'abc'["x"] + Q`,
			field:      "Q",
		},
		{
			name:       "column base with string key",
			query:      `T | project A=Payload['key']`,
			expression: `Payload['key']`,
			field:      "Payload",
		},
		{
			name:       "column base with numeric key",
			query:      `T | project A=Payload[0]`,
			expression: `Payload[0]`,
			field:      "Payload",
		},
		{
			name:       "column base with chained literal keys",
			query:      `T | project A=Payload['key'][0]`,
			expression: `Payload['key'][0]`,
			field:      "Payload",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			if len(result.Errors) != 0 {
				t.Fatalf("errors = %v", result.Errors)
			}
			if got := result.ComputedExpressions["A"]; got != tc.expression {
				t.Errorf("authored expression = %q, want %q", got, tc.expression)
			}
			if got, present := result.ComputedFields["A"]; !present || got != tc.field {
				t.Errorf("computed source field = %q (present=%t), want %q; expression=%q", got, present, tc.field, result.ComputedExpressions["A"])
			}
		})
	}

	query := `T | project A=Payload['key'] | where A=='x'`
	result := ExtractConditions(query)
	if len(result.Errors) != 0 || result.Dataflow == nil || result.ComputedFields["A"] != "Payload" || result.ComputedExpressions["A"] != `Payload['key']` {
		t.Fatalf("downstream selector provenance: fields=%#v expressions=%#v flow=%+v errors=%v", result.ComputedFields, result.ComputedExpressions, result.Dataflow, result.Errors)
	}
	if len(result.Conditions) != 1 || result.Conditions[0].SourceField != "Payload" {
		t.Fatalf("downstream condition source = %+v, want Payload", result.Conditions)
	}
	if len(result.Dataflow.Bindings) != 1 || result.Dataflow.Bindings[0].Expression != `Payload['key']` {
		t.Fatalf("downstream dataflow binding = %+v", result.Dataflow.Bindings)
	}
}

func TestSelectorComputedMetadataKeepsQuotedColumnNamesConservative(t *testing.T) {
	// These are accepted by the pinned Kusto oracle, but source-field metadata
	// currently recognizes only simple identifiers. Keep the result unknown
	// rather than decoding a quoted name as a literal or function name.
	for _, query := range []string{
		`T | project A=['P Name']`,
		`T | project A='abc'[strlen(['P Name'])]`,
		`T | project A='abc'[['P Name']]`,
	} {
		t.Run(query, func(t *testing.T) {
			result := ExtractConditions(query)
			if len(result.Errors) != 0 {
				t.Fatalf("valid quoted selector rejected: %v", result.Errors)
			}
			if got := result.ComputedFields["A"]; got != "" {
				t.Errorf("quoted column source = %q, want conservative unknown", got)
			}
		})
	}
}

func TestSelectorComputedMetadataDoesNotAcceptBlockCommentTrivia(t *testing.T) {
	diagnostics := Validate(`T | project A=Payload /* comment */ ['key']`)
	if len(diagnostics) == 0 {
		t.Fatal("block-comment selector unexpectedly passed Kusto syntax validation")
	}
}
