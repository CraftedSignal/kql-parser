package kql

import (
	"strings"
	"testing"
)

func TestQueryParameterCommentsPreserveBatchAndLegacySourceMapping(t *testing.T) {
	comment := "// boundary\n"
	queries := []string{
		"// 雪\n" + "declare " + comment + "query_parameters(p:string='x'); T | where X == p",
		"declare " + comment + "query_parameters(p:string='x'); T | where X == p",
		"declare query_parameters " + comment + "(p:string='x'); T | where X == p",
		"declare query_parameters(" + comment + "p:string='x'); T | where X == p",
		"declare query_parameters(p " + comment + ":string='x'); T | where X == p",
		"declare query_parameters(p: " + comment + "string='x'); T | where X == p",
		"declare query_parameters(p:string " + comment + "='x'); T | where X == p",
		"declare query_parameters(p:string= " + comment + "'x'); T | where X == p",
		"declare query_parameters(p:string='x' " + comment + "); T | where X == p",
		"declare query_parameters(p:string='x', " + comment + "q:long=1); T | where X == p",
		"declare query_parameters(p:string='x', q " + comment + ":long=1); T | where X == p",
		"declare query_parameters(p:string='x', q:long=1) " + comment + "; T | where X == p",
	}
	for _, query := range queries {
		t.Run(strings.ReplaceAll(query, "\n", "/"), func(t *testing.T) {
			if diagnostics := ValidateBatch(query); len(diagnostics) != 0 {
				t.Fatalf("reference-valid batch rejected: %v", diagnostics)
			}
			batch := ParseBatch(query)
			if len(batch.Errors) != 0 || len(batch.Results) != 1 || batch.Results[0].Result == nil {
				t.Fatalf("batch parse failed instead of reaching ambiguity handling: %+v", batch)
			}
			wantStart := strings.Index(query, "T | where")
			if got := batch.Results[0].SourceSpan; got.StartByte != wantStart || query[got.StartByte:got.EndByte] != "T | where X == p" {
				t.Fatalf("batch span lost authored source: %+v (%q)", got, query[got.StartByte:got.EndByte])
			}
			assertQueryParameterAmbiguity(t, batch.Results[0].Result)

			legacy := ExtractConditions(query)
			assertQueryParameterAmbiguity(t, legacy)
		})
	}
}

func assertQueryParameterAmbiguity(t *testing.T, result *ParseResult) {
	t.Helper()
	if result == nil || !containsString(result.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld") || result.Dataflow != nil || !result.ExpressionIncomplete {
		t.Fatalf("query parameter reference was not withheld explicitly: %+v", result)
	}
}

func TestQueryParameterDetectionIgnoresDefinitionsAndLiteralText(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:string='x'); T | where X == 'p'`,
		`declare query_parameters(p:string='x'); T | extend p='x' | where X == 1`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend p='x' | where X == 'p')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (project-away p | where X == 'p')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload.p | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload['p'] | where Z == 'x')`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 || len(batch.Results[0].Result.Errors) != 0 || batch.Results[0].Result.Dataflow == nil {
			t.Fatalf("non-reference query changed behavior: %q: %+v", query, batch)
		}
		span := batch.Results[0].SourceSpan
		if span.StartByte != strings.Index(query, "T |") || query[span.StartByte:span.EndByte] != query[span.StartByte:] {
			t.Fatalf("batch source mapping changed: %q: %+v", query, span)
		}
		if len(batch.Results[0].Result.Dataflow.Stages) == 0 || batch.Results[0].Result.Dataflow.Stages[0].Source == "" {
			t.Fatalf("authored stage source was lost: %q: %+v", query, batch.Results[0].Result.Dataflow)
		}
		legacy := ExtractConditions(query)
		if len(legacy.Errors) != 0 || legacy.Dataflow == nil {
			t.Fatalf("legacy non-reference query changed behavior: %q: %+v", query, legacy)
		}
	}
}

func TestQueryParameterDetectionIgnoresJoinKeyColumns(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:long); T | join U on p`,
		`declare query_parameters(p:long); T | join U on $left.p == $right.p`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 || len(batch.Results[0].Result.Errors) != 0 || len(batch.Results[0].Result.Joins) == 0 || batch.Results[0].Result.Dataflow == nil {
			t.Fatalf("join-key column was treated as a parameter reference: %q: %+v", query, batch)
		}
		legacy := ExtractConditions(query)
		if len(legacy.Errors) != 0 || len(legacy.Joins) == 0 || legacy.Dataflow == nil {
			t.Fatalf("legacy join-key column was treated as a parameter reference: %q: %+v", query, legacy)
		}
	}
}

func TestQueryParameterReferencesInMvApplyInputsAndStagesAreWithheld(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:dynamic); T | mv-apply x=p on (where x == 1)`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=p | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload[p] | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (mv-apply y=p on (where y == 'x'))`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=['p'] | where Z == 'x')`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 {
			t.Fatalf("batch parse failed: %q: %+v", query, batch)
		}
		assertQueryParameterAmbiguity(t, batch.Results[0].Result)
		assertQueryParameterAmbiguity(t, ExtractConditions(query))
	}
}
