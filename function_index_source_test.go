package kql

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestIndexedTableCallRetainsReferenceAndOpaqueLineage(t *testing.T) {
	for _, source := range []string{`table("T")[0]`, `table("T").[abc]`, `table("T")["a"]`, `table("T")[a[0]]`} {
		t.Run(source, func(t *testing.T) {
			q := source + ` | where X==1`
			for _, p := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(t.Context(), q)} {
				if len(p.Errors) != 0 || !reflect.DeepEqual(p.DataSources, []string{"T"}) || p.Dataflow == nil || p.Dataflow.Complete || len(p.Dataflow.Scopes) == 0 || p.Dataflow.Scopes[0].Mode != "opaque" || p.Dataflow.Scopes[0].Source != source || len(p.Conditions) != 1 || p.Conditions[0].FieldBinding == nil || p.Conditions[0].FieldBinding.Kind != "unknown" {
					b, _ := json.Marshal(p)
					t.Fatalf("unsafe source: %s", b)
				}
			}
			for _, q := range []string{`U | union ` + source, `U | join (` + source + ` | where X==1) on X`} {
				p, a := ExtractConditions(q), AnalyzeQuery(q)
				if len(p.Errors) != 0 || len(a.Errors) != 0 || !reflect.DeepEqual(p.DataSources, []string{"U", "T"}) || !reflect.DeepEqual(a.DataSources, []string{"U", "T"}) || p.Dataflow == nil || p.Dataflow.Complete || a.Dataflow == nil || a.Dataflow.Complete {
					t.Fatalf("unsafe nested source %q: %+v %+v", q, p, a)
				}
				if len(p.Joins) > 0 && (p.Joins[0].Subsearch == nil || p.Joins[0].Subsearch.Dataflow == nil || p.Joins[0].Subsearch.Dataflow.Complete) {
					t.Fatalf("indexed join input reported complete: %+v", p.Joins)
				}
				for _, scope := range p.Dataflow.Scopes {
					if scope.Source == source && scope.Mode != "opaque" {
						t.Fatalf("indexed union input reported complete: %+v", scope)
					}
				}
			}
		})
	}
}

func TestMalformedIndexesRejectedAcrossAPIs(t *testing.T) {
	for _, q := range []string{`DB.[a,b] | where X==1`, `T | where X.[a +]==1`, `T | extend Z=X.[a and]`, `table("T")[a,b] | where X==1`, `table("T")[ ] | where X==1`} {
		for _, p := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(t.Context(), q)} {
			if len(p.Errors) == 0 || len(p.DataSources) != 0 || p.Dataflow != nil {
				t.Fatalf("malformed index accepted: %s: %+v", q, p)
			}
		}
		for _, a := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(t.Context(), q)} {
			if len(a.Errors) == 0 || len(a.DataSources) != 0 || a.Dataflow != nil {
				t.Fatalf("malformed index accepted: %s: %+v", q, a)
			}
		}
	}
	for _, q := range []string{`datatable(x:int)[1,2] | where x==1`, `T | where X==dynamic([1,2])`, `T | where X.[a*]==1`} {
		if errors := Validate(q); len(errors) != 0 {
			t.Fatalf("valid expression rejected: %s: %v", q, errors)
		}
		if p := ExtractConditions(q); len(p.Errors) != 0 {
			t.Fatalf("valid expression rejected: %s: %+v", q, p)
		}
	}
}

func TestIndexedTableCallUncertaintyThroughLets(t *testing.T) {
	for _, q := range []string{
		`let Rows=table("T")[0]; Rows | where X==1`,
		`let Rows=table("T")[0]; let Alias=Rows; Alias | where X==1`,
		`let Rows=materialize(table("T")[0]); Rows | where X==1`,
		`let Rows=table("T")[0]; U | join (Rows | where X==1) on X`,
	} {
		p := ExtractConditions(q)
		if len(p.Errors) != 0 || p.Dataflow == nil || p.Dataflow.Complete {
			t.Fatalf("indexed let source reported complete for %q: %+v", q, p)
		}
		if len(p.Joins) > 0 && (p.Joins[0].Subsearch == nil || p.Joins[0].Subsearch.Dataflow == nil || p.Joins[0].Subsearch.Dataflow.Complete) {
			t.Fatalf("indexed let join source reported complete: %+v", p.Joins)
		}
	}
}

func TestNestedIndexValidationStaysWithinWorkBudget(t *testing.T) {
	expression := `"` + strings.Repeat("x", 30000) + `"`
	for i := 0; i < 14; i++ {
		expression = `a[` + expression + `]`
	}
	query := `T | where X.[` + expression + `]==1`
	if errors := Validate(query); len(errors) != 0 {
		t.Fatalf("valid nested index exceeded limits: %v", errors)
	}
}
