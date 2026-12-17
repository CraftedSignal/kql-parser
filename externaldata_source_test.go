package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// Failures: surrogate inventory, missing/partial schema, delimiter truncation,
// upstream provenance leakage, and source ownership shared across invocations.
const externaldataTestSource = `externaldata(Type:string, Value:string, Source:string)[h'https://example.invalid/ioc.csv']`

func assertExternaldataSource(t *testing.T, r *ParseResult, source string, names, types []string) {
	t.Helper()
	if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete {
		t.Fatalf("source rejected/incomplete: %+v", r)
	}
	if len(r.DataSources) != 0 {
		t.Fatalf("invented physical source: %v", r.DataSources)
	}
	assertExternaldataOwner(t, r, source, names, types)
}

func assertExternaldataOwner(t *testing.T, r *ParseResult, source string, names, types []string) {
	t.Helper()
	flow := r.Dataflow
	var owner *DataflowStage
	for i := range flow.Stages {
		s := &flow.Stages[i]
		if s.Command == "externaldata" {
			if owner != nil {
				t.Fatal("duplicate source owner")
			}
			owner = s
		}
	}
	if owner == nil || owner.Effect != "generate" || owner.PipeStage != -1 || len(owner.Inputs) != 0 || owner.Source != source {
		t.Fatalf("source owner: %+v", owner)
	}
	var output *FieldScope
	for i := range flow.Scopes {
		s := &flow.Scopes[i]
		if s.ID == owner.OutputScopeID {
			output = s
		}
	}
	if output == nil || output.Mode != "closed" || output.ParentID != "" || output.Target != nil || output.Source != "" || len(output.BindingIDs) != len(names) || !reflect.DeepEqual(output.BindingIDs, owner.BindingIDs) {
		t.Fatalf("closed output: %+v", output)
	}
	for i, id := range owner.BindingIDs {
		var found *FieldBinding
		for j := range flow.Bindings {
			if flow.Bindings[j].ID == id {
				found = &flow.Bindings[j]
			}
		}
		if found == nil || found.Field != names[i] || found.DeclaredType != types[i] || found.Kind != "generated" || found.Ordinal != i || found.StageID != owner.ID || found.InputScopeID != "" || found.Expression != "" {
			t.Fatalf("column %d: %+v", i, found)
		}
	}
}

func TestExternaldataSourceFiniteShapes(t *testing.T) {
	for _, tc := range []struct {
		source       string
		names, types []string
	}{
		{externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"}},
		{`externaldata(['名']:string, ['点.名']:long)["https://example.invalid/a"]`, []string{"名", "点.名"}, []string{"string", "long"}},
		{"externaldata // schema\n(x:long) // URI\n[@'https://example.invalid/a'] // options\nwith(format='csv', ignoreFirstRecord=true)", []string{"x"}, []string{"long"}},
		{`externaldata(x:long)[h@'https://example.invalid/a](),|externaldata', 'https://example.invalid/b['] with(format='csv',ingestionMapping='[{"Column":"x","Properties":{"Path":"$.x"}}]')`, []string{"x"}, []string{"long"}},
		{`externaldata(x:long)[h"https://example.invalid/a", @"https://example.invalid/b"]`, []string{"x"}, []string{"long"}},
	} {
		t.Run(tc.source, func(t *testing.T) {
			assertExternaldataSource(t, ExtractConditions(tc.source), tc.source, tc.names, tc.types)
		})
	}
}

func TestExternaldataSurrogatePhysicalControls(t *testing.T) {
	for _, name := range []string{"ExtDataResult", "DatatableResult"} {
		r := ExtractConditions(name + ` | where EventID==4688`)
		if !reflect.DeepEqual(r.DataSources, []string{name}) || len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || r.Conditions[0].FieldBinding.Kind != "input" {
			t.Fatalf("physical control: %+v", r)
		}
		mixed := ExtractConditions(name + ` | union (` + externaldataTestSource + `)`)
		if len(mixed.Errors) != 0 || !reflect.DeepEqual(mixed.DataSources, []string{name}) {
			t.Fatalf("mixed source: %+v", mixed)
		}
	}
}

func TestExternaldataUnsupportedNeverPublishesSchema(t *testing.T) {
	for _, source := range []string{`externaldata(x:long,x:string)['u']`, `externaldata(x:unknown)['u']`, `externaldata()['u']`, `externaldata(x long)['u']`, `externaldata(x:long)[]`, `externaldata(x:long)['u'] with()`, `externaldata(x:long)['u'] with(format=)`, `externaldata(x:long)['unterminated]`, `externaldata(x:long)[URI]`, `externaldata(x:long)['u'] garbage`} {
		t.Run(source, func(t *testing.T) {
			r := ExtractConditions(source)
			if r.Dataflow != nil {
				for _, b := range r.Dataflow.Bindings {
					if b.Kind == "generated" {
						t.Fatalf("partial schema: %+v", r)
					}
				}
				if r.Dataflow.Complete {
					t.Fatalf("unsupported certified: %+v", r)
				}
			}
			if len(r.Errors) == 0 && (r.Dataflow == nil || len(r.Dataflow.Diagnostics) == 0) {
				t.Fatalf("unsupported lacks diagnostic: %+v", r)
			}
		})
	}
}

func TestExternaldataOwnedComposition(t *testing.T) {
	for _, query := range []string{
		`let X=` + externaldataTestSource + `; X | union X`,
		`T | union (` + externaldataTestSource + ` | where Type=="domain")`,
		`T | join (` + externaldataTestSource + ` | where Type=="domain") on $left.Kind==$right.Type`,
		`let f=(X:(Type:string,Value:string,Source:string)){X | where Type=="domain"}; f((` + externaldataTestSource + `))`,
	} {
		t.Run(query, func(t *testing.T) {
			r := ExtractConditions(query)
			if len(r.Errors) != 0 || r.Dataflow == nil {
				t.Fatalf("composition rejected: %+v", r)
			}
			// Union/join output remains an existing opaque merge boundary;
			// source/child ownership does not imply root merge completeness.
			if strings.HasPrefix(query, "T | union") {
				assertExternaldataOwner(t, r, externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
				if len(r.Conditions) != 1 || r.Conditions[0].Pipeline != 1 || r.Conditions[0].Field != "Type" || r.Conditions[0].Value != "domain" || r.Conditions[0].FieldBinding.Kind != "binding" {
					t.Fatalf("union child predicate ownership: %+v", r.Conditions)
				}
			}
			if strings.HasPrefix(query, "T | join") {
				if len(r.Joins) != 1 || r.Joins[0].Subsearch == nil || len(r.Conditions) != 0 {
					t.Fatalf("join child ownership: %+v", r)
				}
				assertExternaldataSource(t, r.Joins[0].Subsearch, externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
			}
			if strings.HasPrefix(query, "let f") && !r.Dataflow.Complete {
				t.Fatalf("actual graph incomplete: %+v", r)
			}
			for _, s := range r.DataSources {
				if s != "T" {
					t.Fatalf("false physical source: %v", r.DataSources)
				}
			}
			if strings.HasPrefix(query, "let X") {
				if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 2 {
					t.Fatalf("distinct invocation bodies missing: %+v", r.BindingGraph)
				}
				for _, inv := range r.BindingGraph.Invocations {
					assertExternaldataSource(t, inv.Body, externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
				}
				if r.BindingGraph.Invocations[0].Body == r.BindingGraph.Invocations[1].Body {
					t.Fatal("shared invocation body")
				}
			}
		})
	}
	r := ExtractConditions(`externaldata(EventID:long)['u'] | where EventID==4688`)
	if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].SourceField != "" || !r.Conditions[0].IsComputed || GetEventTypeFromConditions(r) != "" {
		t.Fatalf("physical event provenance leaked: %+v", r)
	}
	absent := ExtractConditions(`externaldata(x:long)['u'] | where Upstream==1`)
	if len(absent.Conditions) != 1 || absent.Conditions[0].FieldBinding == nil || absent.Conditions[0].FieldBinding.Kind != "absent" {
		t.Fatalf("closed schema inherited upstream: %+v", absent)
	}
}

func TestExternaldataValidatorRejectsCorruptSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ParseResult)
	}{
		{"false command", func(r *ParseResult) { r.Dataflow.Stages[0].Command = "print" }},
		{"false owner", func(r *ParseResult) { r.Dataflow.Bindings[0].StageID = r.Dataflow.Stages[1].ID }},
		{"input", func(r *ParseResult) {
			r.Dataflow.Stages[0].Inputs = []ScopeReference{{ScopeID: r.Dataflow.Stages[0].OutputScopeID}}
		}},
		{"missing column", func(r *ParseResult) { r.Dataflow.Stages[0].BindingIDs = nil }},
		{"duplicate column", func(r *ParseResult) { r.Dataflow.Bindings[1].Field = "EventID" }},
		{"false type", func(r *ParseResult) { r.Dataflow.Bindings[0].DeclaredType = "unknown" }},
		{"physical hint", func(r *ParseResult) { r.Conditions[0].SourceField = "EventID" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions(`externaldata(EventID:long,label:string)['u'] | where EventID==4688`)
			if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Dataflow.Stages) != 2 {
				t.Fatalf("source prerequisite: %+v", r)
			}
			tc.change(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				value := recover()
				failure, ok := value.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("expected controlled rejection, got %T %v", value, value)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}

func TestExternaldataOptionsContinuationNeighbors(t *testing.T) {
	for _, tail := range []string{"with\n()", "with // options\n(format=)", "with\nformat='csv'", "with // missing options"} {
		source := `externaldata(x:long)['u'] ` + tail
		for _, query := range []string{source, `let X=` + source + `; X | where x==1`} {
			t.Run(query, func(t *testing.T) {
				r := ExtractConditions(query)
				if len(r.Errors) == 0 && (r.Dataflow == nil || r.Dataflow.Complete) {
					t.Fatalf("malformed full options certified: %+v", r)
				}
				queries := []*ParseResult{r}
				if r.BindingGraph != nil {
					for _, inv := range r.BindingGraph.Invocations {
						if inv.Body != nil {
							queries = append(queries, inv.Body)
						}
					}
				}
				for _, q := range queries {
					if q.Dataflow != nil {
						for _, b := range q.Dataflow.Bindings {
							if b.Kind == "generated" {
								t.Fatalf("malformed options published schema: %+v", q)
							}
						}
					}
				}
			})
		}
	}
	source := "externaldata(x:long)[URI] with // unsupported URI\n(format='csv')"
	unused := ExtractConditions(`let X=` + source + `; T`)
	if len(unused.Errors) != 0 || len(unused.LetStatements) != 1 || !reflect.DeepEqual(unused.DataSources, []string{"T"}) {
		t.Fatalf("unsupported declaration discovery lost: %+v", unused)
	}
	reachable := ExtractConditions(`let X=` + source + `; X | where x==1`)
	if len(reachable.Errors) != 0 || reachable.Dataflow == nil || reachable.Dataflow.Complete || reachable.BindingGraph == nil || len(reachable.BindingGraph.Invocations) != 1 || reachable.BindingGraph.Invocations[0].Complete {
		t.Fatalf("unsupported source certification: %+v", reachable)
	}
}
