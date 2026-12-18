package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// These expectations come from lexical scalar ownership and the authored closed
// row schemas, not from recording parser output. In particular a known row
// binding wins over a same-named scalar, and open input cannot prove absence.
func TestExtendScalarSourceRoles(t *testing.T) {
	for _, tc := range []struct{ name, prefix, input, rhs, source string }{
		{"constant", "let s=1; ", "datatable(x:long)[2]", "s", ""},
		{"alias_chain", "let a=1; let s=a; ", "datatable(x:long)[2]", "s", ""},
		{"typed_scalar", "let s=long(1); ", "datatable(x:long)[2]", "s", ""},
		{"row_wins", "let s=1; ", "datatable(s:long)[2]", "s", "s"},
		{"row_reference", "", "datatable(x:long)[2]", "x", "x"},
		{"wrapped", "let s=1; ", "datatable(x:long)[2]", "((s))", ""},
		{"quoted", "let ['s é']=1; ", "datatable(x:long)[2]", "['s é']", ""},
		{"comment_utf8", "let s=1; ", "datatable(x:long)[2]", "(/* é */ s)", ""},
		{"open_input", "let s=1; ", "Events", "s", "s"},
		{"missing_name", "", "datatable(x:long)[2]", "missing", "missing"},
		{"unproved_scalar", "let s=opaque(); ", "datatable(x:long)[2]", "s", "s"},
		{"tabular_name", "let s=datatable(v:long)[1]; ", "datatable(x:long)[2]", "s", "s"},
		{"function_name", "let s=(){1}; ", "datatable(x:long)[2]", "s", "s"},
		{"opaque_call", "let s=1; ", "datatable(x:long)[2]", "opaque(s)", "s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := tc.prefix + tc.input + " | extend y=" + tc.rhs + " | where y==1"
			for name, run := range map[string]func(string) *ParseResult{
				"extract": ExtractConditions, "declarations": ExtractConditionsWithDeclarations,
				"context":             func(q string) *ParseResult { return ExtractConditionsContext(context.Background(), q) },
				"declaration_context": func(q string) *ParseResult { return ExtractConditionsWithDeclarationsContext(context.Background(), q) },
			} {
				t.Run(name, func(t *testing.T) {
					r := run(query)
					checkExtendScalarSource(t, r.Dataflow, r.Conditions, tc.rhs, tc.source)
					var round ParseResult
					encoded, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					if err = json.Unmarshal(encoded, &round); err != nil {
						t.Fatal(err)
					}
					checkExtendScalarSource(t, round.Dataflow, round.Conditions, tc.rhs, tc.source)
					// Exact RHS bytes (including UTF8/comments) belong to the authored stage.
					if !strings.Contains(query, "extend y="+tc.rhs) {
						t.Fatal("bad authored fixture")
					}
				})
			}
			for name, run := range map[string]func(string) *SemanticQuery{
				"semantic": AnalyzeQuery, "semantic_declarations": AnalyzeQueryWithDeclarations,
				"semantic_context":             func(q string) *SemanticQuery { return AnalyzeQueryContext(context.Background(), q) },
				"semantic_declaration_context": func(q string) *SemanticQuery { return AnalyzeQueryWithDeclarationsContext(context.Background(), q) },
			} {
				t.Run(name, func(t *testing.T) {
					r := run(query)
					checkExtendScalarSource(t, r.Dataflow, r.Conditions, tc.rhs, tc.source)
				})
			}
		})
	}
}

func checkExtendScalarSource(t *testing.T, flow *QueryDataflow, conditions []Condition, rhs, source string) {
	t.Helper()
	if flow == nil || !flow.Complete || len(conditions) != 1 {
		t.Fatalf("missing complete public assignment/condition: flow=%+v conditions=%+v", flow, conditions)
	}
	c := conditions[0]
	if c.Field != "y" || !c.IsComputed || c.SourceField != source || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" {
		t.Fatalf("wanted computed y source %q with binding, got %+v", source, c)
	}
	var binding *FieldBinding
	for i := range flow.Bindings {
		if flow.Bindings[i].ID == c.FieldBinding.BindingID {
			binding = &flow.Bindings[i]
			break
		}
	}
	if binding == nil || binding.Field != "y" || binding.Kind != "assignment" || binding.Expression != rhs || binding.Ordinal != 0 {
		t.Fatalf("assignment identity/formula lost: %+v", binding)
	}
	for _, stage := range flow.Stages {
		if stage.ID == binding.StageID {
			if stage.Command != "extend" || stage.Effect != "assign" || stage.Source != "extend y="+rhs || len(stage.BindingIDs) != 1 || stage.BindingIDs[0] != binding.ID || len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID != binding.InputScopeID || stage.OutputScopeID != c.InputScopeID {
				t.Fatalf("authored stage/input ownership lost: %+v %+v %+v", stage, binding, c)
			}
			return
		}
	}
	t.Fatal("assignment stage absent")
}

func TestExtendScalarSourceInvocationFormals(t *testing.T) {
	q := `let F=(X:(x:long), n:long){X | extend y=n | where y==1}; F(datatable(x:long)[2],1)`
	for _, run := range []func(string) *ParseResult{ExtractConditions, ExtractConditionsWithDeclarations} {
		r := run(q)
		if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
			t.Fatalf("missing formal ownership: %+v", r)
		}
		body := r.BindingGraph.Invocations[0].Body
		checkExtendScalarSource(t, body.Dataflow, body.Conditions, "n", "")
		if len(r.Conditions) != 0 {
			t.Fatal("child predicate leaked to root")
		}
	}
}

func TestExtendScalarSourceRequestBounds(t *testing.T) {
	q := `let s=1; datatable(x:long)[2] | extend y=s | where y==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q)} {
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Dataflow != nil || r.BindingGraph != nil {
			t.Fatalf("cancellation published authority: %+v", r)
		}
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxMetadataItems = 1 }} {
		limits := defaultParseLimits()
		configure(&limits)
		r := extractConditionsContext(context.Background(), q, limits)
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Dataflow != nil || r.BindingGraph != nil {
			t.Fatalf("bound published authority: %+v", r)
		}
	}
}
