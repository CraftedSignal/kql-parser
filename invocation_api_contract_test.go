package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const invocationAPIQuery = `let F=(X:(v:long), n:long=2){X | where v>n}; F(T | extend extra=1) | where extra==1`
const invocationActualPath = "/binding_graph/invocations/0/arguments/0/query"

// This projection deliberately shares only the published JSON contract of the
// extraction and semantic APIs. Every assertion below has an authored expected
// owner; serializing and deserializing alone is not the acceptance criterion.
type invocationAPIView struct {
	BindingGraph *struct {
		Complete          bool                 `json:"complete"`
		RootEnvironmentID string               `json:"root_environment_id"`
		Declarations      []BindingDeclaration `json:"declarations"`
		Environments      []BindingEnvironment `json:"environments"`
		Invocations       []struct {
			ID            string             `json:"id"`
			DeclarationID string             `json:"declaration_id"`
			EnvironmentID string             `json:"environment_id"`
			Kind          string             `json:"kind"`
			Complete      bool               `json:"complete"`
			SourceSpan    AuthoredSourceSpan `json:"source_span"`
			BodySpan      AuthoredSourceSpan `json:"body_span"`
			Body          *invocationAPIView `json:"body"`
			Arguments     []struct {
				Ordinal       int                 `json:"ordinal"`
				Name          string              `json:"name"`
				Kind          string              `json:"kind"`
				Origin        string              `json:"origin"`
				Expression    string              `json:"expression"`
				EnvironmentID string              `json:"environment_id"`
				Value         *Operand            `json:"value"`
				SourceSpan    *AuthoredSourceSpan `json:"source_span"`
				Input         *ScopeReference     `json:"input"`
				Query         *invocationAPIView  `json:"query"`
			} `json:"arguments"`
		} `json:"invocations"`
	} `json:"binding_graph"`
	Dataflow   *QueryDataflow `json:"dataflow"`
	Conditions []Condition    `json:"conditions"`
	Expression *struct {
		Scalar *ScalarPredicate `json:"scalar"`
	} `json:"expression"`
	ExpressionIncomplete bool     `json:"expression_incomplete"`
	DataSources          []string `json:"data_sources"`
	Errors               []string `json:"errors"`
}

func invocationAPIJSON(t *testing.T, value any) invocationAPIView {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var view invocationAPIView
	if err = json.Unmarshal(data, &view); err != nil {
		t.Fatal(err)
	}
	return view
}
func assertInvocationAPIContract(t *testing.T, r invocationAPIView) {
	t.Helper()
	if len(r.Errors) != 0 || !reflect.DeepEqual(r.DataSources, []string{"T"}) || r.Dataflow == nil || r.BindingGraph == nil || !r.BindingGraph.Complete || len(r.BindingGraph.Invocations) != 1 {
		t.Fatalf("root source/ownership contract: %+v", r)
	}
	g := r.BindingGraph
	inv := g.Invocations[0]
	if !inv.Complete || inv.ID == "" || inv.Kind != "function" || inv.EnvironmentID == "" || len(inv.Arguments) != 2 || inv.Body == nil || inv.Body.BindingGraph != nil {
		t.Fatalf("function frame contract: %+v", inv)
	}
	if len(g.Declarations) != 1 || g.Declarations[0].ID != inv.DeclarationID || g.Declarations[0].Name != "F" || !g.Declarations[0].Tabular || len(g.Declarations[0].Formals) != 2 {
		t.Fatalf("declaration identity: %+v", g.Declarations)
	}
	formals := g.Declarations[0].Formals
	if formals[0].Name != "X" || formals[0].Ordinal != 0 || formals[0].Kind != "tabular" || !reflect.DeepEqual(formals[0].Columns, []BindingColumn{{Name: "v", Type: "long"}}) || formals[1].Name != "n" || formals[1].Kind != "scalar" || formals[1].Type != "long" || formals[1].Default != "2" {
		t.Fatalf("formal contract: %+v", formals)
	}
	known := map[string]bool{}
	for _, e := range g.Environments {
		known[e.ID] = true
	}
	if !known[g.RootEnvironmentID] || !known[inv.EnvironmentID] {
		t.Fatal("missing published lexical environment")
	}
	if invocationAPIQuery[inv.SourceSpan.StartByte:inv.SourceSpan.EndByte] != "F(T | extend extra=1)" || invocationAPIQuery[inv.BodySpan.StartByte:inv.BodySpan.EndByte] != "X | where v>n" {
		t.Fatalf("authored frame spans: %+v", inv)
	}
	actual := inv.Arguments[0]
	def := inv.Arguments[1]
	if actual.Ordinal != 0 || actual.Name != "X" || actual.Kind != "tabular" || actual.Origin != "explicit" || actual.Expression != "T | extend extra=1" || actual.Query == nil || actual.Query.BindingGraph != nil || actual.Query.Dataflow == nil || actual.Input == nil || actual.Input.QueryPath != invocationActualPath || actual.Input.ScopeID != actual.Query.Dataflow.OutputScopeID || actual.SourceSpan == nil || invocationAPIQuery[actual.SourceSpan.StartByte:actual.SourceSpan.EndByte] != "T | extend extra=1" {
		t.Fatalf("tabular actual ownership: %+v", actual)
	}
	if def.Ordinal != 1 || def.Name != "n" || def.Kind != "scalar" || def.Origin != "default" || def.Expression != "2" || def.Value == nil || def.Value.Kind != OperandNumber || def.Value.Value != "2" || def.Query != nil || def.Input != nil {
		t.Fatalf("scalar default contract: %+v", def)
	}
	if !known[actual.EnvironmentID] || !known[def.EnvironmentID] || len(actual.Query.Conditions) != 0 {
		t.Fatal("actuals lost caller ownership")
	}
	if len(inv.Body.Conditions) != 0 || inv.Body.Expression == nil || inv.Body.Expression.Scalar == nil || inv.Body.Expression.Scalar.Text != "v>n" || inv.Body.Expression.Scalar.EnvironmentID != inv.EnvironmentID {
		t.Fatalf("body predicate must remain frame scalar, not v/n row condition: %+v", inv.Body)
	}
	if !r.ExpressionIncomplete || r.Expression != nil || len(r.Conditions) != 1 || r.Conditions[0].Field != "extra" || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Value != "1" {
		t.Fatalf("root predicate ownership: %+v", r)
	}
	ref := r.Conditions[0].FieldBinding
	if ref == nil || ref.Kind != "binding" || ref.BindingQueryPath != invocationActualPath || ref.BindingID == "" {
		t.Fatalf("root extra must resolve to actual owner: %+v", ref)
	}
	found := false
	for _, b := range actual.Query.Dataflow.Bindings {
		if b.ID == ref.BindingID && b.Field == "extra" && b.Kind == "assignment" && b.Expression == "1" {
			for _, stage := range actual.Query.Dataflow.Stages {
				if stage.ID == b.StageID && stage.Command == "extend" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("foreign binding does not name authored actual extend: %+v", actual.Query.Dataflow.Bindings)
	}
}
func TestInvocationAPIContract(t *testing.T) {
	cases := []struct {
		name string
		run  func() any
	}{
		{"extract", func() any { return ExtractConditions(invocationAPIQuery) }}, {"extract context", func() any { return ExtractConditionsContext(context.Background(), invocationAPIQuery) }}, {"extract declarations", func() any { return ExtractConditionsWithDeclarations(invocationAPIQuery) }}, {"extract declarations context", func() any { return ExtractConditionsWithDeclarationsContext(context.Background(), invocationAPIQuery) }},
		{"semantic", func() any { return AnalyzeQuery(invocationAPIQuery) }}, {"semantic context", func() any { return AnalyzeQueryContext(context.Background(), invocationAPIQuery) }}, {"semantic declarations", func() any { return AnalyzeQueryWithDeclarations(invocationAPIQuery) }}, {"semantic declarations context", func() any { return AnalyzeQueryWithDeclarationsContext(context.Background(), invocationAPIQuery) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.run()
			assertInvocationAPIContract(t, invocationAPIJSON(t, r))
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			switch r.(type) {
			case *ParseResult:
				var decoded ParseResult
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				assertInvocationAPIContract(t, invocationAPIJSON(t, &decoded))
			case *SemanticQuery:
				var decoded SemanticQuery
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				assertInvocationAPIContract(t, invocationAPIJSON(t, &decoded))
			}
		})
	}
}
func TestInvocationRequestBounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, value := range map[string]any{"extract": ExtractConditionsContext(ctx, invocationAPIQuery), "extract declarations": ExtractConditionsWithDeclarationsContext(ctx, invocationAPIQuery), "semantic": AnalyzeQueryContext(ctx, invocationAPIQuery), "semantic declarations": AnalyzeQueryWithDeclarationsContext(ctx, invocationAPIQuery)} {
		t.Run("canceled "+name, func(t *testing.T) {
			r := invocationAPIJSON(t, value)
			if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "canceled") || r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) != 0 || r.Expression != nil {
				t.Fatalf("cancellation leaked authority: %+v", r)
			}
		})
	}
	for _, declarations := range []bool{false, true} {
		for _, semantic := range []bool{false, true} {
			for _, resource := range []struct {
				name      string
				configure func(*parseLimits)
			}{
				{"work budget", func(l *parseLimits) { l.maxWork = 500 }},
				{"metadata items", func(l *parseLimits) { l.maxMetadataItems = 20 }},
				{"output items", func(l *parseLimits) { l.maxOutputItems = 1 }},
			} {
				name := resource.name
				if declarations {
					name += " declarations"
				}
				if semantic {
					name += " semantic"
				}
				t.Run(name, func(t *testing.T) {
					limits := defaultParseLimits()
					resource.configure(&limits)
					var value any
					if semantic {
						value = analyzeQueryContextOptions(context.Background(), invocationAPIQuery, limits, declarations)
					} else {
						value = extractConditionsContextOptions(context.Background(), invocationAPIQuery, limits, declarations)
					}
					r := invocationAPIJSON(t, value)
					if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "parser limit exceeded: "+resource.name) || r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) != 0 || r.Expression != nil {
						t.Fatalf("shared child request limit leaked authority: %+v", r)
					}
				})
			}
		}
	}
}
