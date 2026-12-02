package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The pinned Microsoft oracle checks the same complete queries. The scalar and
// column-collision controls also assert actual bound NameReference symbol kinds.
func TestPartitionLetContextReference(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_partition_lets.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name, Prefix, Body, Query string
			UnresolvedNames           []string       `json:"unresolved_names"`
			LetContext                []LetStatement `json:"let_context"`
			ContextIncomplete         bool           `json:"context_incomplete"`
			MalformedContext          bool           `json:"malformed_context"`
			Incomplete                bool
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var graph *QueryDataflow
			for _, api := range mvApplyScopeAPIs(tc.Query) {
				encoded, err := json.Marshal(api.result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Errors               []string
					Conditions           []Condition
					ExpressionIncomplete bool `json:"expression_incomplete"`
					Dataflow             *QueryDataflow
					Scopes               []PartitionPredicateScope `json:"partition_predicate_scopes"`
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if tc.MalformedContext {
					for _, scope := range view.Scopes {
						if !scope.ExpressionIncomplete || !scope.LetContextIncomplete || len(scope.Conditions) != 0 || scope.Expression != nil || len(scope.ExpressionFragments) != 0 {
							t.Fatalf("%s certified malformed context: %s", api.name, encoded)
						}
					}
					continue
				}
				if len(view.Errors) != 0 || len(view.Scopes) != 1 || len(view.Conditions) != 0 || !view.ExpressionIncomplete || view.Dataflow == nil || view.Dataflow.Complete {
					t.Fatalf("%s: %s", api.name, encoded)
				}
				if graph == nil {
					graph = view.Dataflow
				} else if !reflect.DeepEqual(graph, view.Dataflow) {
					t.Fatalf("%s changed graph", api.name)
				}
				scope := view.Scopes[0]
				if scope.Body != tc.Body || scope.LetContextSource != tc.Prefix || !reflect.DeepEqual(scope.LetContext, tc.LetContext) || strings.Join(scope.UnresolvedLetNames, "\x00") != strings.Join(tc.UnresolvedNames, "\x00") || scope.ExpressionIncomplete != tc.Incomplete || scope.LetContextIncomplete != tc.ContextIncomplete {
					t.Fatalf("%s context: %s", api.name, encoded)
				}
				if tc.Query[scope.BodySpan.StartByte:scope.BodySpan.EndByte] != tc.Body {
					t.Fatalf("%s body span: %+v", api.name, scope)
				}
				owners := 0
				for _, stage := range view.Dataflow.Stages {
					if stage.ID == scope.StageID {
						owners++
						if stage.Command != "partition" || tc.Query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != stage.Source {
							t.Fatalf("%s wrong owner", api.name)
						}
					}
				}
				if owners != 1 {
					t.Fatalf("%s missing owner", api.name)
				}
				if tc.Incomplete {
					if scope.Expression != nil || len(scope.Conditions) != 0 || len(scope.ExpressionFragments) != 0 || len(scope.Pipelines) != 0 || len(scope.Warnings) == 0 {
						t.Fatalf("%s fabricated dependent predicates: %s", api.name, encoded)
					}
				} else {
					if scope.Expression == nil || len(scope.Conditions) != 1 || scope.Conditions[0].StageID != "" || scope.Conditions[0].InputScopeID != "" || scope.Conditions[0].FieldBinding != nil || scope.Conditions[0].RHS == nil || scope.Conditions[0].RHS.FieldBinding != nil {
						t.Fatalf("%s lost independent predicate: %s", api.name, encoded)
					}
					c := scope.Conditions[0]
					if c.Field != "X" && c.Field != "K" || c.Field == "X" && (c.Value != "1" || c.RHS.Kind != OperandNumber) || c.Field == "K" && (c.Value != "n" || c.RHS.Kind != OperandString) {
						t.Fatalf("%s wrong predicate: %+v", api.name, c)
					}
				}
			}
		})
	}
}

func TestPartitionLetContextOccurrenceAndCopy(t *testing.T) {
	const independent = `partition by K (where X==1)`
	const dependent = `partition by K (where X==n)`
	query := `let n=1; T | union (U | ` + dependent + `) | ` + independent + ` | ` + dependent + ` | ` + independent
	for _, api := range mvApplyScopeAPIs(query) {
		encoded, err := json.Marshal(api.result)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors []string
			Scopes []PartitionPredicateScope `json:"partition_predicate_scopes"`
		}
		if err := json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) != 0 || len(view.Scopes) != 3 {
			t.Fatalf("%s: %s", api.name, encoded)
		}
		previousEnd := 0
		for i, scope := range view.Scopes {
			if scope.SourceSpan.StartByte < previousEnd || scope.ExpressionIncomplete != (i == 1) || scope.LetContextSource != `let n=1; ` || len(scope.LetContext) != 1 {
				t.Fatalf("%s wrong occurrence: %s", api.name, encoded)
			}
			previousEnd = scope.SourceSpan.EndByte
		}
	}
	parsed := ExtractConditions(`let n=1; T | ` + dependent)
	semantic := semanticPartitionPredicateScopesFromExtraction(parsed.PartitionPredicateScopes, nil)
	if len(semantic) != 1 {
		t.Fatal("missing semantic scope")
	}
	semantic[0].LetContext[0].Expression = "changed"
	semantic[0].UnresolvedLetNames[0] = "changed"
	if parsed.PartitionPredicateScopes[0].LetContext[0].Expression != "1" || parsed.PartitionPredicateScopes[0].UnresolvedLetNames[0] != "n" {
		t.Fatal("semantic context aliases extraction")
	}
}

func TestPartitionLetContextLimits(t *testing.T) {
	const query = `let n=1; T | partition by K (where X==1) | partition by K (where X==n)`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, declarations := range []bool{false, true} {
		limits := defaultParseLimits()
		for _, mode := range []string{"cancel", "work", "metadata", "output"} {
			callCtx := context.Background()
			limits = defaultParseLimits()
			switch mode {
			case "cancel":
				callCtx = ctx
			case "work":
				limits.maxWork = 3000
			case "metadata":
				limits.maxMetadataBytes = 100
			case "output":
				limits.maxOutputItems = 2
			}
			for _, result := range []any{extractConditionsContextOptions(callCtx, query, limits, declarations), analyzeQueryContextOptions(callCtx, query, limits, declarations)} {
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Errors     []string
					Conditions []Condition
					Dataflow   *QueryDataflow
					Scopes     []PartitionPredicateScope `json:"partition_predicate_scopes"`
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) == 0 || len(view.Scopes) != 0 || len(view.Conditions) != 0 || view.Dataflow != nil {
					t.Fatalf("%s declarations=%v non-atomic failure: %s", mode, declarations, encoded)
				}
			}
		}
	}
}

func TestPartitionMalformedContextNeverCertified(t *testing.T) {
	for _, prefix := range []string{`let n=*; `, `let n=1+*; `, `let n={"a":1}; `, `let n=[1,2]; `, `let n=1+; `, `let n=1 unexpected; `, "@let n=1; ", "\vlet n=1; ", `let n=1 T | `} {
		query := prefix + `T | partition by K (where X==1)`
		for _, api := range mvApplyScopeAPIs(query) {
			encoded, err := json.Marshal(api.result)
			if err != nil {
				t.Fatal(err)
			}
			var view struct {
				Scopes []PartitionPredicateScope `json:"partition_predicate_scopes"`
			}
			if err := json.Unmarshal(encoded, &view); err != nil {
				t.Fatal(err)
			}
			for _, scope := range view.Scopes {
				if !scope.ExpressionIncomplete || scope.Expression != nil || len(scope.Conditions) != 0 {
					t.Fatalf("%s certified malformed %q: %s", api.name, prefix, encoded)
				}
			}
		}
	}
}
