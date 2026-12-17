package kql

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Catch schema identity/typed predicate loss and body/root flattening across
// every public extraction/semantic path, including typed JSON decoding.
func TestExternaldataAcrossAPIs(t *testing.T) {
	direct := externaldataTestSource + ` | where Type=="domain" | project Value`
	nested := `let WeeklyOSINT=` + externaldataTestSource + `; let OSINTDOMAIN=WeeklyOSINT | where Type=="domain" | project Value; DeviceNetworkEvents | where RemoteUrl has_any(OSINTDOMAIN)`
	for _, query := range []string{direct, nested} {
		for api, value := range allQueryAPIs(query) {
			t.Run(query+string(rune('0'+api)), func(t *testing.T) {
				check := func(value any) {
					r := legacyParseResult(t, value)
					if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || r.ExpressionIncomplete {
						t.Fatalf("incomplete: %+v", r)
					}
					if query == direct {
						assertExternaldataSource(t, r, externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
						if len(r.Conditions) != 1 || r.Conditions[0].Field != "Type" || r.Conditions[0].Operator != "==" || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Kind != OperandString || r.Conditions[0].RHS.Value != "domain" || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" || r.Conditions[0].FieldBinding.BindingID != r.Dataflow.Bindings[0].ID || r.Conditions[0].SourceField != "" || !r.Conditions[0].IsComputed || !reflect.DeepEqual(r.ProjectedFields, []string{"Value"}) {
							t.Fatalf("declared predicate/projection lost: %+v", r)
						}
					} else {
						if !reflect.DeepEqual(r.DataSources, []string{"DeviceNetworkEvents"}) || len(r.Conditions) != 0 || r.BindingGraph == nil || !r.BindingGraph.Complete || len(r.BindingGraph.Invocations) != 2 {
							t.Fatalf("root/body ownership: %+v", r)
						}
						inv := r.BindingGraph.Invocations
						assertExternaldataSource(t, inv[1].Body, externaldataTestSource, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
						b := inv[0].Body
						if len(b.Conditions) != 1 || b.Conditions[0].Field != "Type" || b.Conditions[0].Value != "domain" || b.Conditions[0].FieldBinding == nil || b.Conditions[0].FieldBinding.BindingQueryPath != "/binding_graph/invocations/1/body" || b.Conditions[0].FieldBinding.BindingID != inv[1].Body.Dataflow.Bindings[0].ID || !reflect.DeepEqual(b.ProjectedFields, []string{"Value"}) {
							t.Fatalf("child predicate identity: %+v", b)
						}
					}
				}
				check(value)
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				switch value.(type) {
				case *ParseResult:
					var decoded ParseResult
					if err = json.Unmarshal(raw, &decoded); err != nil {
						t.Fatal(err)
					}
					check(&decoded)
				case *SemanticQuery:
					var decoded SemanticQuery
					if err = json.Unmarshal(raw, &decoded); err != nil {
						t.Fatal(err)
					}
					check(&decoded)
				default:
					t.Fatalf("unexpected public type %T", value)
				}
			})
		}
	}
}

// R1: the logical-line inventory fallback must not reject an options clause
// whose complete authored owner continues after `with` or a line comment.
func TestExternaldataOptionsContinuationAcrossAPIs(t *testing.T) {
	for _, gap := range []string{"\n", " // options\n"} {
		source := `externaldata(x:long)['u'] with` + gap + `(format='csv')`
		for _, prefix := range []string{"", "let X=" + source + `; X`, "let X=" + source + `; let Y=X | project x; Y`} {
			query := prefix
			if query == "" {
				query = source
			}
			query += ` | where x==1`
			for api, value := range allQueryAPIs(query) {
				t.Run(query+string(rune('0'+api)), func(t *testing.T) {
					r := legacyParseResult(t, value)
					if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || r.ExpressionIncomplete || len(r.DataSources) != 0 || len(r.Conditions) != 1 {
						t.Fatalf("valid continuation rejected: %+v", r)
					}
					c := r.Conditions[0]
					nestedProjection := strings.Contains(prefix, "let Y=")
					wantHint := ""
					if nestedProjection {
						wantHint = "x"
					} // established legacy passthrough hint
					if c.Field != "x" || c.Operator != "==" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Value != "1" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.SourceField != wantHint || !c.IsComputed {
						t.Fatalf("generated predicate lost: %+v", c)
					}
					if prefix == "" {
						assertExternaldataSource(t, r, source, []string{"x"}, []string{"long"})
						return
					}
					if r.BindingGraph == nil || !r.BindingGraph.Complete {
						t.Fatalf("let graph incomplete: %+v", r)
					}
					found := false
					for _, inv := range r.BindingGraph.Invocations {
						for _, decl := range r.BindingGraph.Declarations {
							if inv.DeclarationID == decl.ID && decl.Name == "X" {
								if !inv.Complete {
									t.Fatal("constructor invocation incomplete")
								}
								assertExternaldataSource(t, inv.Body, source, []string{"x"}, []string{"long"})
								found = true
							}
						}
					}
					if !found {
						t.Fatal("missing owned constructor body")
					}
					if nestedProjection {
						assertConstructorProjectionChain(t, r, "externaldata", source)
						// Independently assert the pre-existing datatable public contract,
						// rather than deriving this legacy hint from externaldata output.
						paired := ExtractConditions(`let X=datatable(x:long)[1]; let Y=X | project x; Y | where x==1`)
						assertConstructorProjectionChain(t, paired, "datatable", `datatable(x:long)[1]`)
					}

				})
			}
		}
	}
}

// A projected generated column retains a legacy source-name hint while its
// authoritative read chain ends at a parentless generated constructor scope.
func assertConstructorProjectionChain(t *testing.T, r *ParseResult, command, source string) {
	t.Helper()
	if len(r.Errors) != 0 || len(r.DataSources) != 0 || r.BindingGraph == nil || !r.BindingGraph.Complete || len(r.BindingGraph.Invocations) != 2 || len(r.Conditions) != 1 || r.Dataflow == nil || !r.Dataflow.Complete {
		t.Fatalf("projection chain unavailable: %+v", r)
	}
	y, x := r.BindingGraph.Invocations[0], r.BindingGraph.Invocations[1]
	if y.ParentID != "" || x.ParentID != y.ID || y.Body == nil || x.Body == nil || y.Body.Dataflow == nil || x.Body.Dataflow == nil {
		t.Fatal("wrong invocation chain")
	}
	yf, xf := y.Body.Dataflow, x.Body.Dataflow
	if len(yf.Bindings) != 1 || len(yf.Stages) != 1 || len(yf.Scopes) != 2 || len(xf.Bindings) != 1 || len(xf.Stages) != 1 || len(xf.Scopes) != 1 {
		t.Fatal("wrong owned graph shape")
	}
	generated, passthrough := xf.Bindings[0], yf.Bindings[0]
	if generated.Field != "x" || generated.Kind != "generated" || generated.DeclaredType != "long" || generated.InputScopeID != "" || generated.Expression != "" || generated.StageID != xf.Stages[0].ID || xf.Stages[0].Command != command || xf.Stages[0].Source != source || xf.Stages[0].Effect != "generate" || len(xf.Stages[0].Inputs) != 0 || xf.Scopes[0].Mode != "closed" || xf.Scopes[0].ParentID != "" || xf.Scopes[0].Target != nil || !reflect.DeepEqual(xf.Scopes[0].BindingIDs, []string{generated.ID}) {
		t.Fatal("generated owner acquired physical input/hint")
	}
	if passthrough.Kind != "passthrough" || passthrough.Field != "x" || passthrough.Expression != "x" || passthrough.StageID != yf.Stages[0].ID || passthrough.InputScopeID != yf.Scopes[0].ID || yf.Stages[0].Command != "project" || len(yf.Stages[0].Inputs) != 1 || yf.Stages[0].Inputs[0].ScopeID != yf.Scopes[0].ID || yf.Scopes[0].Mode != "reference" || yf.Scopes[0].Target == nil || yf.Scopes[0].Target.QueryPath != "/binding_graph/invocations/1/body" || yf.Scopes[0].Target.ScopeID != xf.OutputScopeID || yf.Scopes[1].Mode != "closed" || !reflect.DeepEqual(yf.Scopes[1].BindingIDs, []string{passthrough.ID}) {
		t.Fatal("passthrough read lost generated owner")
	}
	c := r.Conditions[0]
	if c.FieldBinding == nil || c.FieldBinding.BindingID != passthrough.ID || c.FieldBinding.BindingQueryPath != "/binding_graph/invocations/0/body" || c.FieldBinding.ScopeID != c.InputScopeID || c.SourceField != "x" || !c.IsComputed || len(r.Dataflow.Scopes) != 2 || r.Dataflow.Scopes[0].Target == nil || r.Dataflow.Scopes[0].Target.QueryPath != "/binding_graph/invocations/0/body" || r.Dataflow.Scopes[0].Target.ScopeID != yf.OutputScopeID {
		t.Fatal("root predicate lost passthrough read scope")
	}
}
