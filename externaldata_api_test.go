package kql

import (
	"encoding/json"
	"reflect"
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
