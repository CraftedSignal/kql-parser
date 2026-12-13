package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Microsoft entity-name rules require bracket quoting for special names;
// project-away/project-keep accept column names, and distinct accepts named
// expressions. The upstream parser distinguishes these from wildcard tokens.
func TestQuotedColumnSelectorsPublic(t *testing.T) {
	for _, tc := range []struct{ source, name string }{
		{`['A B']`, "A B"}, {`["A B"]`, "A B"}, {`['A\u0020B']`, "A B"},
		{`[@'A B']`, "A B"}, {`['A' ' B']`, "A B"}, {"['A' // name\n ' B']", "A B"},
		{`['A.B']`, "A.B"}, {`['A-B']`, "A-B"}, {`['where']`, "where"}, {`['1day']`, "1day"}, {`['表']`, "表"},
	} {
		for _, command := range []string{"project-away", "project-keep", "distinct"} {
			t.Run(command+"/"+tc.source, func(t *testing.T) {
				predicate := tc.source + `==1`
				if command == "project-away" {
					predicate = `Keep==1`
				}
				q := `T | project ` + tc.source + `=src, Keep | ` + command + ` ` + tc.source + ` | where ` + predicate
				if errs := Validate(q); len(errs) > 0 {
					t.Fatalf("Validate: %v", errs)
				}
				for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
					assertQuotedSelectorModel(t, r, command, tc.source, tc.name)
					raw, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					var round ParseResult
					if err = json.Unmarshal(raw, &round); err != nil {
						t.Fatal(err)
					}
					assertQuotedSelectorModel(t, &round, command, tc.source, tc.name)
				}
				for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
					assertQuotedSelectorModel(t, &ParseResult{Conditions: r.Conditions, Dataflow: r.Dataflow, Errors: r.Errors}, command, tc.source, tc.name)
					raw, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					var round SemanticQuery
					if err = json.Unmarshal(raw, &round); err != nil {
						t.Fatal(err)
					}
					assertQuotedSelectorModel(t, &ParseResult{Conditions: round.Conditions, Dataflow: round.Dataflow, Errors: round.Errors}, command, tc.source, tc.name)
				}
			})
		}
	}
}

func assertQuotedSelectorModel(t *testing.T, r *ParseResult, command, source, name string) {
	t.Helper()
	if len(r.Errors) > 0 || r.Dataflow == nil {
		t.Fatalf("missing model/errors: %+v", r)
	}
	var selected *DataflowStage
	for i := range r.Dataflow.Stages {
		if r.Dataflow.Stages[i].Command == command {
			selected = &r.Dataflow.Stages[i]
			break
		}
	}
	if selected == nil || selected.Source != command+" "+source {
		t.Fatalf("authored selector source lost: %+v", r.Dataflow)
	}
	if command == "project-away" {
		if !r.Dataflow.Complete || selected.Effect != "project" {
			t.Fatalf("exact removal incomplete: %+v", r.Dataflow)
		}
		var removed []string
		for _, scope := range r.Dataflow.Scopes {
			if scope.ID == selected.OutputScopeID {
				removed = scope.RemovedFields
			}
		}
		if !reflect.DeepEqual(removed, []string{name}) {
			t.Fatalf("removed=%q, want %q", removed, name)
		}
		if len(r.Conditions) != 1 || r.Conditions[0].Field != "Keep" || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" {
			t.Fatalf("unaffected binding lost: %+v", r.Conditions)
		}
	} else if command == "project-keep" {
		if !r.Dataflow.Complete || selected.Effect != "project" || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" {
			t.Fatalf("keep binding lost: %+v", r)
		}
	} else if r.Dataflow.Complete || selected.Effect != "opaque" || len(r.Dataflow.Diagnostics) == 0 {
		t.Fatalf("opaque %s falsely certified: %+v", command, r.Dataflow)
	}
}

func TestQuotedColumnSelectorsNestedAndMixed(t *testing.T) {
	q := `Logs | join (T | project Key, ['A B']=src, Other | project-away Other,['A B']) on Key`
	for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
		if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil || !reflect.DeepEqual(r.Joins[0].ExposedFields, []string{"Key"}) {
			t.Fatalf("nested removals: %+v", r)
		}
		child := r.Joins[0].Subsearch
		if child.Dataflow == nil || !child.Dataflow.Complete {
			t.Fatalf("child scope lost: %+v", child)
		}
		last := child.Dataflow.Scopes[len(child.Dataflow.Scopes)-1]
		if !reflect.DeepEqual(last.RemovedFields, []string{"Other", "A B"}) {
			t.Fatalf("mixed selectors: %+v", last)
		}
	}
	for _, command := range []string{"project-keep", "distinct"} {
		q := `Logs | join (T | project Key, ['A B']=src | ` + command + ` Key,['A B']) on Key`
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || len(r.Joins) != 1 || (command == "distinct" && len(r.Joins[0].ExposedFields) > 0) || (command == "project-keep" && !reflect.DeepEqual(r.Joins[0].ExposedFields, []string{"A B", "Key"})) {
			t.Fatalf("opaque nested %s: %+v", command, r)
		}
	}
}

func TestQuotedColumnSelectorsBoundaries(t *testing.T) {
	for _, q := range []string{`T | project-away "A B"`, `T | project-keep ['Prefix']*`, `T | distinct ['A B'`, `T | project-away ['A B']()`, `T | project-away ['A B'].X`, `T | project-away ['A B'][0]`} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) == 0 {
				t.Errorf("malformed selector accepted %q: %+v", q, r)
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			if len(r.Errors) == 0 {
				t.Errorf("malformed semantic selector accepted %q: %+v", q, r)
			}
		}
	}
	for _, q := range []string{`T | project A,Keep | project-away A* | where Keep==1`} {
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete {
			t.Fatalf("closed wildcard removal failed: %+v", r)
		}
	}
	literal := ExtractConditions(`T | project A,Keep | project-away ['A*'] | where Keep==1`)
	if len(literal.Errors) > 0 || literal.Dataflow == nil || !literal.Dataflow.Complete || !reflect.DeepEqual(literal.Dataflow.Scopes[2].RemovedFields, []string{"A*"}) {
		t.Fatalf("quoted wildcard text is not exact identity: %+v", literal)
	}
	q := `T | project ['A B']=src | project-away ['A B']`
	limits := defaultParseLimits()
	limits.maxOutputItems = 1
	p, s := extractConditionsContext(context.Background(), q, limits), analyzeQueryContext(context.Background(), q, limits)
	if len(p.Errors) == 0 || len(s.Errors) == 0 || !strings.Contains(strings.Join(p.Errors, " "), "output items") || p.Dataflow != nil || s.Dataflow != nil {
		t.Fatalf("partial output budget: %+v / %+v", p, s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := ExtractConditionsContext(ctx, q); len(r.Errors) == 0 || r.Dataflow != nil {
		t.Fatalf("canceled extraction: %+v", r)
	}
	if r := AnalyzeQueryContext(ctx, q); len(r.Errors) == 0 || r.Dataflow != nil {
		t.Fatalf("canceled analysis: %+v", r)
	}
}
