package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestJoinFinalOutputExposure(t *testing.T) {
	cases := []struct {
		query string
		want  []string
	}{
		{`T | project Key, Gone | join kind=inner (U | extend Gone=1 | project Key) on Key`, []string{"Key"}},
		{`T | join (U | project Key, Gone | project-away Gone) on Key`, []string{"Key"}},
		{`T | join (U | project Key, Gone | project-rename Fresh=Gone) on Key`, []string{"Fresh", "Key"}},
		{`T | join (U | project Key, ['Old Name'] | project-rename Fresh=['Old Name']) on Key`, []string{"Fresh", "Key"}},
		{`T | join (U | project Key, ['Old' ' Name'] | project-rename Fresh=['Old' ' Name']) on Key`, []string{"Fresh", "Key"}},
		{`T | join (U | project Key | extend Fresh=1 | extend Fresh=2) on Key`, []string{"Fresh", "Key"}},
		{`T | join (U | summarize N=count() by Key) on Key`, []string{"Key", "N"}},
		{`T | join (U | summarize percentiles(Value,5), percentile_Value_5=percentiles(Value,50,95) by Key) on Key`, []string{"Key", "percentile_Value_5", "percentile_Value_95"}},
		{`T | join (U | project RightKey) on $left.LeftKey == $right.RightKey`, []string{"RightKey"}},
		{`T | join (U | extend Gone=1 | distinct Key) on Key`, nil},
		{`T | join (U) on Key`, nil},
		{`T | join kind=leftsemi (U | project Key, Gone) on Key`, nil},
		{`T | join kind=leftanti (U | project Key, Gone) on Key`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			results := []*ParseResult{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query)}
			for _, r := range results {
				if len(r.Errors) != 0 || len(r.Joins) != 1 {
					t.Fatalf("parse: %+v", r)
				}
				if !reflect.DeepEqual(r.Joins[0].ExposedFields, tc.want) {
					t.Errorf("exposed=%q want=%q", r.Joins[0].ExposedFields, tc.want)
				}
				data, _ := json.Marshal(r)
				var decoded ParseResult
				if err := json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if ClassifyFieldProvenance(&decoded, "Gone") == ProvenanceJoined {
					t.Error("removed/unknown Gone certified joined")
				}
			}
			for _, s := range []*SemanticQuery{AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				data, err := json.Marshal(s)
				if err != nil {
					t.Fatal(err)
				}
				var decoded SemanticQuery
				if err := json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if len(decoded.Joins) != 1 || !reflect.DeepEqual(decoded.Joins[0].ExposedFields, tc.want) {
					t.Errorf("semantic JSON exposures: %+v", decoded.Joins)
				}
				if len(s.Joins) != 1 || !reflect.DeepEqual(s.Joins[0].ExposedFields, tc.want) {
					t.Errorf("semantic exposures: %+v", s.Joins)
				}
			}
		})
	}
}

func TestJoinProvenanceProof(t *testing.T) {
	cases := []struct {
		q, field string
		want     FieldProvenance
	}{
		{`T | project Key, Gone | join (U | extend Gone=1 | project Key) on Key`, "Gone", ProvenanceMain},
		{`T | project Key | join (U | project Key, Gone) on Key`, "Gone", ProvenanceJoined},
		{`T | join (U | project Key, Gone) on Key`, "Gone", ProvenanceAmbiguous},
		{`T | project Key, Gone | join (U | project Key, Gone) on Key`, "Gone", ProvenanceAmbiguous},
		{`T | project Key, Gone | join kind=leftsemi (U | project Key, Gone) on Key`, "Gone", ProvenanceMain},
		{`T | project Key, Gone | join kind=rightsemi (U | project Key, Gone) on Key`, "Gone", ProvenanceJoined},
		{`T | project Key, Gone | join kind=rightanti (U | project Key) on Key`, "Gone", ProvenanceAmbiguous},
		{`T | project Key | join (U | project Key, Gone) on Key | extend Gone=1`, "Gone", ProvenanceAmbiguous},
		{`T | project Key | join (U | project Key, Gone) on Key | project-away Gone`, "Gone", ProvenanceAmbiguous},
		{`T | project Key | join (U | project Key, Gone) on Key | where Gone==1`, "Gone", ProvenanceJoined},
		{`T | extend Gone=1 | join (U | project Key) on Key`, "Gone", ProvenanceMain},
		{`T | project Key | join (U | project Key, Gone) on Key | project-rename Fresh=Gone`, "Gone", ProvenanceAmbiguous},
		{`T | project Key | join (U | project Key, Gone) on Key | join (V | project Key) on Key`, "Gone", ProvenanceAmbiguous},
		{`T | project Key | join kind=rightouter (U | project Key, Gone) on Key`, "Gone", ProvenanceJoined},
		{`T | project Key | join kind=fullouter (U | project Key, Gone) on Key`, "Gone", ProvenanceJoined},
	}
	for _, tc := range cases {
		t.Run(tc.q, func(t *testing.T) {
			for _, r := range []*ParseResult{ExtractConditions(tc.q), ExtractConditionsContext(context.Background(), tc.q)} {
				if len(r.Errors) != 0 {
					t.Fatal(r.Errors)
				}
				if got := ClassifyFieldProvenance(r, tc.field); got != tc.want {
					t.Errorf("got=%s want=%s", got, tc.want)
				}
				data, _ := json.Marshal(r)
				var decoded ParseResult
				_ = json.Unmarshal(data, &decoded)
				if got := ClassifyFieldProvenance(&decoded, tc.field); got != tc.want {
					t.Errorf("JSON got=%s want=%s", got, tc.want)
				}
			}
		})
	}
}

func TestJoinProvenanceRejectsUntrustedGraph(t *testing.T) {
	query := `T | project Key | join (U | project Key, Gone) on Key`
	cases := map[string]func(*ParseResult){
		"missing root":     func(r *ParseResult) { r.Dataflow = nil },
		"missing child":    func(r *ParseResult) { r.Joins[0].Subsearch = nil },
		"child error":      func(r *ParseResult) { r.Joins[0].Subsearch.Errors = []string{"recovered"} },
		"child incomplete": func(r *ParseResult) { r.Joins[0].Subsearch.Dataflow.Complete = false },
		"stale exposure":   func(r *ParseResult) { r.Joins[0].ExposedFields = []string{"Forged"} },
		"child cycle":      func(r *ParseResult) { f := r.Joins[0].Subsearch.Dataflow; f.Scopes[1].ParentID = f.Scopes[1].ID },
		"child duplicate":  func(r *ParseResult) { f := r.Joins[0].Subsearch.Dataflow; f.Scopes = append(f.Scopes, f.Scopes[1]) },
		"child dangling":   func(r *ParseResult) { r.Joins[0].Subsearch.Dataflow.Scopes[1].BindingIDs = []string{"missing"} },
		"scope omits binding": func(r *ParseResult) {
			f := r.Joins[0].Subsearch.Dataflow
			f.Scopes[1].BindingIDs = f.Scopes[1].BindingIDs[:1]
		},
		"binding kind":        func(r *ParseResult) { r.Joins[0].Subsearch.Dataflow.Bindings[1].Kind = "alias" },
		"child missing stage": func(r *ParseResult) { r.Joins[0].Subsearch.Dataflow.Stages = nil },
		"malformed rename source": func(r *ParseResult) {
			f := r.Joins[0].Subsearch.Dataflow
			f.Bindings[len(f.Bindings)-1].Expression = "[\"unterminated]"
		},
		"rename source mismatch": func(r *ParseResult) {
			f := r.Joins[0].Subsearch.Dataflow
			f.Scopes[len(f.Scopes)-1].RemovedFields = []string{"Gone"}
		},
		"command effect mismatch": func(r *ParseResult) {
			f := r.Joins[0].Subsearch.Dataflow
			f.Stages[0].Effect = "project"
			f.Scopes[1].Mode = "closed"
		},
		"child stale output":   func(r *ParseResult) { f := r.Joins[0].Subsearch.Dataflow; f.OutputScopeID = f.Scopes[1].ID },
		"root stale output":    func(r *ParseResult) { r.Dataflow.OutputScopeID = r.Dataflow.Scopes[1].ID },
		"root duplicate stage": func(r *ParseResult) { r.Dataflow.Stages = append(r.Dataflow.Stages, r.Dataflow.Stages[0]) },
		"root stage mismatch":  func(r *ParseResult) { r.Joins[0].PipeStage = 999 },
		"oversized":            func(r *ParseResult) { r.Dataflow.Scopes = make([]FieldScope, 65537) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := ExtractConditions(query)
			if name == "rename source mismatch" || name == "malformed rename source" {
				r = ExtractConditions(`T | project Key,Gone | join (U | project Key,Gone,Other | project-rename Fresh=Other) on Key`)
			}
			if name == "command effect mismatch" {
				r = ExtractConditions(`T | project Key,Gone | join (U | where true) on Key`)
			}
			if name == "child stale output" {
				r = ExtractConditions(`T | project Key | join (U | project Key,Gone | project-away Gone) on Key`)
			}
			if name == "scope omits binding" {
				r = ExtractConditions(`T | project Key,Gone | join (U | project Key,Gone) on Key`)
			}
			change(r)
			field := "Gone"
			if name == "stale exposure" {
				field = "Forged"
			}
			if got := ClassifyFieldProvenance(r, field); got != ProvenanceAmbiguous {
				t.Errorf("got %s", got)
			}
			if name != "oversized" {
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err := json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if got := ClassifyFieldProvenance(&decoded, field); got != ProvenanceAmbiguous {
					t.Errorf("JSON got %s", got)
				}
			}
		})
	}
	manual := &ParseResult{Joins: []JoinInfo{{Type: "inner", ExposedFields: []string{"Gone"}}}, ComputedFields: map[string]string{"Gone": "1"}}
	if got := ClassifyFieldProvenance(manual, "Gone"); got != ProvenanceAmbiguous {
		t.Fatal(got)
	}
}

func TestJoinExposureCancellationAndBudget(t *testing.T) {
	const query = `T | project Key | join (U | project Key, Gone) on Key`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, query)} {
		if len(r.Errors) == 0 || len(r.Joins) > 0 {
			t.Fatalf("canceled extraction: %+v", r)
		}
	}
	if r := AnalyzeQueryContext(ctx, query); len(r.Errors) == 0 || len(r.Joins) > 0 {
		t.Fatalf("canceled analysis: %+v", r)
	}
	limits := defaultParseLimits()
	limits.maxMetadataItems = 4
	r := extractConditionsContext(context.Background(), query, limits)
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "metadata") || len(r.Joins) > 0 {
		t.Fatalf("metadata budget: %+v", r)
	}
}
