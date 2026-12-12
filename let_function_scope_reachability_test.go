package kql

import (
	"context"
	"strings"
	"testing"
)

func allQueryAPIs(query string) []any {
	ctx := context.Background()
	return []any{
		ExtractConditions(query),
		ExtractConditionsContext(ctx, query),
		ExtractConditionsWithDeclarations(query),
		ExtractConditionsWithDeclarationsContext(ctx, query),
		AnalyzeQuery(query),
		AnalyzeQueryContext(ctx, query),
		AnalyzeQueryWithDeclarations(query),
		AnalyzeQueryWithDeclarationsContext(ctx, query),
	}
}

func queryResultStatus(result any) ([]string, bool) {
	switch value := result.(type) {
	case *ParseResult:
		return value.Errors, value.ExpressionIncomplete
	case *SemanticQuery:
		return value.Errors, value.ExpressionIncomplete
	default:
		panic("unexpected public API result type")
	}
}

func TestTabularFunctionCallsReachVisibleLetScope(t *testing.T) {
	calls := []struct {
		name  string
		query string
	}{
		{name: "positional", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; F(1)"},
		{name: "named", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; F(x=1)"},
		{name: "invoke positional", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke F(1)"},
		{name: "invoke named", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke F(x=1)"},
		{name: "tabular invoke positional", query: "let T=datatable(X:long)[1]; let F=(Rows:(X:long),x:long=0){Rows|where X==x}; T | invoke F(1)"},
		{name: "tabular invoke named", query: "let T=datatable(X:long)[1]; let F=(Rows:(X:long),x:long=0){Rows|where X==x}; T | invoke F(x=1)"},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			for _, result := range allQueryAPIs(call.query) {
				root := legacyParseResult(t, result)
				if call.name == "invoke positional" || call.name == "invoke named" {
					if !legacyInvalidInvokeDiagnostic(root) {
						t.Errorf("%T %s: invalid implicit rowset actual lacked binding diagnostic: %+v", result, call.name, root)
					}
					continue
				}
				body := legacyOwnedBody(t, result, "F")
				rows := legacyOwnedBody(t, result, "T")
				if !root.ExpressionIncomplete || root.Expression != nil || !containsString(root.Warnings, legacyScopedBindingNote) || len(root.Conditions) != 0 || len(root.Errors) != 0 {
					t.Errorf("root function ownership lost: %+v", root)
				}
				if body.Expression == nil || body.Expression.Scalar == nil || body.Expression.Scalar.Text != "X==x" || body.Expression.Scalar.EnvironmentID == "" || len(body.Conditions) != 0 {
					t.Errorf("lexical scalar predicate changed: %+v", body)
				}
				if len(rows.Pipelines) != 1 || rows.Pipelines[0].Source != "datatable(X:long)[1]" {
					t.Errorf("captured let body changed: %+v", rows)
				}
				var f *BindingInvocation
				for i := range root.BindingGraph.Invocations {
					c := &root.BindingGraph.Invocations[i]
					for _, d := range root.BindingGraph.Declarations {
						if d.Name == "F" && c.DeclarationID == d.ID {
							f = c
						}
					}
				}
				wantArgs := 1
				if strings.HasPrefix(call.name, "tabular invoke") {
					wantArgs = 2
				}
				if f == nil || len(f.Arguments) != wantArgs {
					t.Fatalf("scalar actual binding changed: %+v", f)
				}
				if wantArgs == 2 && (f.Arguments[0].Name != "Rows" || f.Arguments[0].Kind != "tabular" || f.Arguments[0].Origin != "implicit" || f.Arguments[0].Input == nil) {
					t.Fatalf("implicit rowset binding changed: %+v", f.Arguments)
				}
				actual := f.Arguments[wantArgs-1]
				if actual.Name != "x" || actual.Kind != "scalar" || actual.Origin != "explicit" || actual.Value == nil || actual.Value.Kind != OperandNumber || actual.Value.Value != "1" {
					t.Errorf("scalar actual binding changed: %+v", actual)
				}

			}
		})
	}
}

func TestTabularFunctionScopeReachabilityIgnoresExternalAndShadowedCalls(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		wantIncomplete bool
	}{
		{
			name:  "external function does not reach unrelated let",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; External(1)",
		},
		{
			name:  "external invoke does not reach unrelated let",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke External(1)",
		},
		{
			name:           "external invoke argument can hide a filtered let",
			query:          "let D=T|where X==1; T | invoke External(D)",
			wantIncomplete: true,
		},
		{
			name:  "visible scalar function shadows earlier tabular function",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; let F=(x:long){x+1}; F(1)",
		},
		{
			name:           "external function argument can hide a filtered let",
			query:          "let D=T|where X==1; let G=(){U}; External(D) | union G()",
			wantIncomplete: true,
			// The external source remains opaque. Its argument must retain the
			// existing possible-dependency diagnostic when a reachable tabular UDF
			// makes the UDF resolver active for the same query.
		},
		{
			name:           "recognized UDF actual argument can hide a filtered let",
			query:          "let D=T|where X==1; let G=(Tab:(X:long)){Tab}; G(D)",
			wantIncomplete: true,
		},
		{
			name:  "tabular formal label is not an outer let reference",
			query: "let Tab=T|where X==1; let G=(Tab:(X:long)){Tab}; G(Tab=U)",
		},
		{
			name:  "literal shadow is not a reachable table argument",
			query: "let D=T|where X==1; let D=1; let G=(Tab:(X:long)){Tab}; G(D)",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, result := range allQueryAPIs(test.query) {
				if test.name == "literal shadow is not a reachable table argument" {
					root := legacyParseResult(t, result)
					if len(root.Errors) != 0 || root.BindingGraph == nil || root.BindingGraph.Complete || len(root.BindingGraph.Invocations) != 1 || root.Dataflow == nil || root.Dataflow.Complete || root.Expression != nil || !root.ExpressionIncomplete || len(root.Conditions) != 0 || len(root.ExpressionFragments) != 0 || containsString(root.Errors, portableLetPredicateScopeNote) {
						t.Fatalf("scalar actual did not fail with isolated invocation ownership: %+v", root)
					}
					call := root.BindingGraph.Invocations[0]
					var declaration *BindingDeclaration
					for i := range root.BindingGraph.Declarations {
						d := &root.BindingGraph.Declarations[i]
						if d.ID == call.DeclarationID {
							declaration = d
						}
					}
					if declaration == nil || declaration.Name != "G" || declaration.Expression != "(Tab:(X:long)){Tab}" || call.Kind != "function" || call.Complete || call.Body != nil || len(call.Arguments) != 0 || len(call.Diagnostics) != 1 || call.Diagnostics[0].Code != "unsupported_binding_dataflow" || call.Diagnostics[0].Message != "tabular actual kind is unresolved" {
						t.Fatalf("scalar actual lost exact unresolved-kind diagnostic: %+v", call)
					}
					for _, warning := range root.Warnings {
						if strings.Contains(warning, portableLetPredicateScopeNote) {
							t.Fatalf("earlier filtered D leaked fallback diagnostic: %v", root.Warnings)
						}
					}
					continue
				}
				if test.name == "recognized UDF actual argument can hide a filtered let" {
					root := legacyParseResult(t, result)
					body := legacyOwnedBody(t, result, "D")
					if len(root.Errors) != 0 || !root.ExpressionIncomplete || root.Expression != nil || len(root.Conditions) != 0 || !containsString(root.Warnings, legacyScopedBindingNote) || len(root.BindingGraph.Invocations) != 2 {
						t.Fatalf("recognized argument lost scoped ownership: %+v", root)
					}
					call := root.BindingGraph.Invocations[0]
					var declaration *BindingDeclaration
					for i := range root.BindingGraph.Declarations {
						d := &root.BindingGraph.Declarations[i]
						if d.ID == call.DeclarationID {
							declaration = d
						}
					}
					if declaration == nil || declaration.Name != "G" || declaration.Expression != "(Tab:(X:long)){Tab}" || len(call.Arguments) != 1 || call.Body == nil {
						t.Fatalf("wrong argument owner: %+v", call)
					}
					actual := call.Arguments[0]
					if actual.Name != "Tab" || actual.Ordinal != 0 || actual.Kind != "tabular" || actual.Origin != "explicit" || actual.Expression != "D" || actual.Query == nil || len(actual.Query.Conditions) != 0 || actual.Query.Expression != nil || !actual.Query.ExpressionIncomplete || actual.Query.Dataflow == nil || len(actual.Query.Dataflow.Scopes) != 1 {
						t.Fatalf("explicit D argument query changed: %+v", actual)
					}
					target := actual.Query.Dataflow.Scopes[0]
					dCall := root.BindingGraph.Invocations[1]
					if target.Mode != "reference" || target.InvocationID != dCall.ID || target.Target == nil || target.Target.QueryPath != "/binding_graph/invocations/1/body" || body.Dataflow == nil || target.Target.ScopeID != body.Dataflow.OutputScopeID || dCall.ParentID != call.ParentID {
						t.Fatalf("D argument linked to wrong owner: %+v", target)
					}
					if len(body.Conditions) != 1 || body.Conditions[0].Field != "X" || body.Conditions[0].Value != "1" || body.Conditions[0].Operator != "==" || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Kind != OperandNumber || body.Expression == nil || body.ExpressionIncomplete {
						t.Fatalf("D filter changed: %+v", body)
					}
					continue
				}
				errors, incomplete := queryResultStatus(result)
				gotNote := containsString(errors, portableLetPredicateScopeNote)
				if gotNote != test.wantIncomplete || incomplete != test.wantIncomplete {
					t.Errorf("%T: let scope note/incomplete=%t/%t, want %t/%t; errors=%v", result, gotNote, incomplete, test.wantIncomplete, test.wantIncomplete, errors)
				}
			}
		})
	}
}
