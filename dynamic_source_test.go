package kql

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestIndexedSourcesAreOpaqueAndDoNotLeakMarkers(t *testing.T) {
	for _, source := range []string{
		`DB.[abc]`, `DB.[0]`, `DB.[abc + 1]`, `DB.[a[0]]`, `DB.[x.y]`,
		`DB.[iif(X,1,2)]`, `DB[abc]`, `DB[0]`, `DB[a[0]]`, `['DB'][abc]`, `DB['x']`,
	} {
		t.Run(source, func(t *testing.T) {
			root := source + ` | where X==1`
			for _, r := range []*ParseResult{ExtractConditions(root), ExtractConditionsContext(t.Context(), root)} {
				if len(r.Errors) != 0 || len(r.DataSources) != 0 || r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Scopes) == 0 || r.Dataflow.Scopes[0].Mode != "opaque" || r.Dataflow.Scopes[0].Source != source || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "unknown" {
					data, _ := json.Marshal(r)
					t.Fatalf("unsafe source: %s", data)
				}
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(root), AnalyzeQueryContext(t.Context(), root)} {
				if len(r.Errors) != 0 || len(r.DataSources) != 0 || r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Scopes) == 0 || r.Dataflow.Scopes[0].Mode != "opaque" || r.Dataflow.Scopes[0].Source != source {
					data, _ := json.Marshal(r)
					t.Fatalf("unsafe semantic source: %s", data)
				}
			}
			for _, query := range []string{`T | union ` + source, `T | join (` + source + ` | where X==1) on X`} {
				p, a := ExtractConditions(query), AnalyzeQuery(query)
				for _, sources := range [][]string{p.DataSources, a.DataSources} {
					if len(sources) != 1 || sources[0] != "T" || strings.Contains(strings.Join(sources, " "), "__kql_") {
						t.Fatalf("unsafe inventory %q: %v", query, sources)
					}
				}
				if len(p.Errors) != 0 || len(a.Errors) != 0 || p.Dataflow == nil || p.Dataflow.Complete || a.Dataflow == nil || a.Dataflow.Complete {
					t.Fatalf("unsafe nested flow %q: %+v %+v", query, p, a)
				}
			}
		})
	}
}

func TestIndexedSourceLineageThroughUnionAndLets(t *testing.T) {
	for _, q := range []string{
		`T | union DB[abc] | where X==1`,
		`let Rows=DB[abc]; Rows | where X==1`,
		`let Rows=DB[abc]; let Alias=Rows; Alias | where X==1`,
		`let Rows=materialize(DB[abc]); Rows | where X==1`,
		`let ['Rows']=DB[abc]; ['Rows'] | where X==1`,
		`let Rows=DB[abc]; T | join (Rows | where X==1) on X`,
	} {
		p := ExtractConditions(q)
		if len(p.Errors) != 0 || p.Dataflow == nil || p.Dataflow.Complete {
			t.Fatalf("unresolved source reported complete for %q: %+v", q, p)
		}
		if strings.Contains(q, `union DB[abc]`) {
			found := false
			for _, scope := range p.Dataflow.Scopes {
				if scope.Source == `DB[abc]` {
					found = true
					if scope.Mode != "opaque" {
						t.Fatalf("union input reported as physical table: %+v", scope)
					}
				}
			}
			if !found {
				t.Fatalf("union input missing: %+v", p.Dataflow)
			}
		}
		if strings.Contains(q, `join (Rows`) {
			if len(p.Joins) == 0 || p.Joins[0].Subsearch == nil || p.Joins[0].Subsearch.Dataflow == nil || p.Joins[0].Subsearch.Dataflow.Complete {
				t.Fatalf("nested let source not opaque: %+v", p.Joins)
			}
		}
	}
	// A later let shadows the earlier ambiguous binding.
	q := `let Rows=DB[abc]; let Rows=T; Rows | where X==1`
	p := ExtractConditions(q)
	if len(p.Errors) != 0 || p.Dataflow == nil || !p.Dataflow.Complete {
		t.Fatalf("shadowing changed: %+v", p)
	}
}

func TestIndexedSourceKeepsIndependentAuthoredNames(t *testing.T) {
	for _, query := range []string{`T | union DB[abc], _dyn, DB | where X==1`, `DB[abc] | union _dyn, DB | where X==1`} {
		p := ExtractConditions(query)
		if len(p.Errors) != 0 || p.Dataflow == nil || p.Dataflow.Complete {
			t.Fatalf("invalid flow: %+v", p)
		}
		want := []string{"_dyn", "DB"}
		if strings.HasPrefix(query, "T ") {
			want = append([]string{"T"}, want...)
		}
		if !reflect.DeepEqual(p.DataSources, want) {
			t.Fatalf("authored sources lost: %v, want %v", p.DataSources, want)
		}
	}
	q := `T | where Message == "DB[abc]"`
	p := ExtractConditions(q)
	if len(p.Errors) != 0 || p.Dataflow == nil || !p.Dataflow.Complete || !reflect.DeepEqual(p.DataSources, []string{"T"}) {
		t.Fatalf("literal changed source: %+v", p)
	}
}

func TestEmptyIndexesAreRejectedAcrossPublicAPIs(t *testing.T) {
	for _, q := range []string{`DB.[ ] | where X==1`, `DB[ ] | where X==1`, `T | where X[ ]==1`, `T | union DB.[ ]`} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(t.Context(), q)} {
			if len(r.Errors) == 0 || !strings.Contains(strings.Join(r.Errors, " "), "empty index") || len(r.DataSources) != 0 || r.Dataflow != nil {
				t.Fatalf("empty index accepted for %q: %+v", q, r)
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(t.Context(), q)} {
			if len(r.Errors) == 0 || !strings.Contains(strings.Join(r.Errors, " "), "empty index") || len(r.DataSources) != 0 || r.Dataflow != nil {
				t.Fatalf("empty index accepted for %q: %+v", q, r)
			}
		}
	}
	for _, q := range []string{`datatable(x:int)[ ] | where x==1`, `T | where X==dynamic([])`} {
		if errors := Validate(q); len(errors) != 0 {
			t.Fatalf("valid empty construct rejected: %s: %v", q, errors)
		}
		if r := ExtractConditions(q); len(r.Errors) != 0 {
			t.Fatalf("valid empty construct rejected: %s: %+v", q, r)
		}
	}
}
