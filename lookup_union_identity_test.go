package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A lookup RHS is a tabular expression, not a string searched for keywords:
// https://learn.microsoft.com/en-us/kusto/query/lookup-operator.
func TestLookupUnionSubstringPreservesSourceAndStages(t *testing.T) {
	for _, tc := range []struct{ source, predicate string }{
		{"UnionEvents", "B == 1"}, {"ReunionEvents", "B == 1"}, {"U", "unionKey == 1"}, {"U", "UNION_KEY == 1"}, {"['union']", "B == 1"},
	} {
		q := `T | lookup (` + tc.source + ` | where ` + tc.predicate + `) on K | where A == 2`
		for name, r := range map[string]*ParseResult{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q)} {
			t.Run(name+tc.source+tc.predicate, func(t *testing.T) {
				if len(r.Errors) > 0 || r.ExpressionIncomplete || r.Expression == nil {
					t.Fatalf("lookup result: %+v", r)
				}
				assertLookupSubstringOwnership(t, r.Dataflow, r.Pipelines, r.Conditions, tc.source)
				raw, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var round ParseResult
				if err = json.Unmarshal(raw, &round); err != nil {
					t.Fatal(err)
				}
				assertLookupSubstringOwnership(t, round.Dataflow, round.Pipelines, round.Conditions, tc.source)
			})
		}
		for name, r := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(q), "context": AnalyzeQueryContext(context.Background(), q)} {
			t.Run(name+tc.source+tc.predicate, func(t *testing.T) {
				if len(r.Errors) > 0 || r.ExpressionIncomplete || r.Expression == nil {
					t.Fatalf("lookup result: %+v", r)
				}
				assertLookupSubstringOwnership(t, r.Dataflow, r.Pipelines, r.Conditions, tc.source)
				raw, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var round SemanticQuery
				if err = json.Unmarshal(raw, &round); err != nil {
					t.Fatal(err)
				}
				assertLookupSubstringOwnership(t, round.Dataflow, round.Pipelines, round.Conditions, tc.source)
			})
		}
	}
}

func assertLookupSubstringOwnership(t *testing.T, flow *QueryDataflow, pipelines []Pipeline, conditions []Condition, source string) {
	t.Helper()
	if len(pipelines) != 2 || pipelines[1].Source != source || pipelines[1].Operators != 1 || pipelines[1].Operator != "lookup" || pipelines[1].Parent != 0 {
		t.Fatalf("lookup source became query text: %+v", pipelines)
	}
	if flow == nil || flow.Complete || len(flow.Stages) != 3 || flow.Stages[0].Command != "lookup" || flow.Stages[0].Effect != "opaque" || flow.Stages[1].Pipeline != 1 || flow.Stages[2].PipeStage != 2 {
		t.Fatalf("lookup stage inventory: %+v", flow)
	}
	if len(conditions) != 1 || conditions[0].Field != "A" || conditions[0].Value != "2" || conditions[0].PipeStage != 2 || conditions[0].StageID != flow.Stages[2].ID || conditions[0].InputScopeID != flow.Stages[2].Inputs[0].ScopeID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
		t.Fatalf("outer filter ownership: %+v", conditions)
	}
}

func TestLookupUnionNormalizerRequiresOperatorToken(t *testing.T) {
	for _, rhs := range []string{`UnionEvents | where B == 1`, `U | where unionKey == 1`, `U | where Message == "union"`, `U /* union */ | where B == 1`, `['union'] | where B == 1`, `U | extend x=(unionKey)`, `U | project (union)`, `U | extend x=toscalar(union V,W | count)`, `U | join V on K == (union)`} {
		q := `T | lookup (` + rhs + `) on K`
		if got := normalizeLookupSubquery(q); got != q {
			t.Fatalf("non-operator rewritten: %q", got)
		}
	}
	for _, rhs := range []string{`union U,V`, `UnIoN (U | where B == 1), V`, `/* lead */ union U,V`, `U /* before */ | /* after */ union V`, `((union U,V))`, `U | join kind=inner (union V,W) on K`, `U | lookup kind=leftouter (union V,W) on K`, `materialize(union U,V)`} {
		q := `T | lookup (` + rhs + `) on K`
		if got := normalizeLookupSubquery(q); got != `T | lookup (LookupTable) on K` {
			t.Fatalf("genuine union no longer normalized: %q", got)
		}
	}
	if !strings.Contains(normalizeLookupSubquery(`T | lookup (U | where unionKey == 1) on K`), "unionKey") {
		t.Fatal("identifier spelling lost")
	}
}

func TestLookupUnionSubstringNestedOwners(t *testing.T) {
	for _, q := range []string{
		`let Q=U; T | lookup (Q | where unionKey == 1) on K | where A==2`,
		`T | join (J | lookup (UnionEvents | where B==1) on K | where A==2) on K | where C==3`,
		`union (T | lookup (UnionEvents | where B==1) on K | where A==2), V`,
	} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) > 0 || r.Dataflow == nil {
				t.Fatalf("nested extraction: %+v", r)
			}
			found := false
			for _, p := range r.Pipelines {
				if p.Operator == "lookup" {
					found = true
					if p.Source != "Q" && p.Source != "UnionEvents" {
						t.Fatalf("lost lookup source: %+v", p)
					}
				}
			}
			if !found {
				t.Fatal("missing lookup child")
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			if len(r.Errors) > 0 || r.Dataflow == nil {
				t.Fatalf("nested analysis: %+v", r)
			}
			for _, p := range r.Pipelines {
				if p.Operator == "lookup" && p.Source != "Q" && p.Source != "UnionEvents" {
					t.Fatalf("lost lookup source: %+v", p)
				}
			}
		}
	}
}
func TestLookupUnionScanSharedBudget(t *testing.T) {
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	b.limits.maxTokens = 0
	if !lookupContainsUnionOperator(`U | join (union V,W) on K`, b) || b.work == 0 || b.tokens != 0 {
		t.Fatal("scan must charge work without duplicate token inventory")
	}
	for _, kind := range []string{"work", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			b, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			if kind == "work" {
				b.limits.maxWork = 0
			} else {
				cancel()
			}
			defer func() {
				if recover() == nil {
					t.Fatal("scan ignored exhausted budget")
				}
			}()
			lookupContainsUnionOperator(`U | join (union V,W) on K`, b)
		})
	}
}
