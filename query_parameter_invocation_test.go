package kql

import (
	"context"
	"strings"
	"testing"
)

func TestQueryParameterInvocationOwnershipBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		withheld    bool
	}{
		{"scalar actual", `declare query_parameters(p:long); let F=(X:(v:long),n:long){X | where v>n}; F(T,p)`, true},
		{"tabular actual filter", `declare query_parameters(p:long); let F=(X:(v:long)){X}; F(T | where v>p)`, true},
		{"captured body", `declare query_parameters(p:long); let F=(X:(v:long)){X | where v>p}; F(T)`, true},
		{"nested actual", `declare query_parameters(p:long); let F=(X:(v:long),n:long){X}; F(F(T,p),2)`, true},
		{"body nested scope", `declare query_parameters(p:long); let F=(X:(v:long)){X | mv-apply a=Arr on (where a>p)}; F(T)`, true},
		{"formal shadows external", `declare query_parameters(p:long); let F=(X:(v:long),p:long){X | where v>p}; F(T,2)`, false},
		{"captured local shadows external", `declare query_parameters(p:long); let p=2; let F=(X:(v:long)){X | where v>p}; F(T)`, false},
		{"member scalar actual", `declare query_parameters(p:long); let F=(X:(v:long),n:long){X}; F(T,Payload.p)`, false},
		{"literal property scalar actual", `declare query_parameters(p:long); let F=(X:(v:long),n:long){X}; F(T,Payload['p'])`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := map[string]any{"extract": ExtractConditions(tc.query), "extract context": ExtractConditionsContext(context.Background(), tc.query), "extract declarations": ExtractConditionsWithDeclarations(tc.query), "extract declarations context": ExtractConditionsWithDeclarationsContext(context.Background(), tc.query), "semantic": AnalyzeQuery(tc.query), "semantic context": AnalyzeQueryContext(context.Background(), tc.query), "semantic declarations": AnalyzeQueryWithDeclarations(tc.query), "semantic declarations context": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.query)}
			for name, value := range results {
				r := invocationAPIJSON(t, value)
				ambiguous := strings.Contains(strings.Join(r.Errors, " "), "query parameter references are unresolved")
				if ambiguous != tc.withheld {
					t.Fatalf("%s ambiguity=%v want %v: %+v", name, ambiguous, tc.withheld, r)
				}
				if tc.withheld {
					if r.BindingGraph != nil || r.Dataflow != nil || r.Expression != nil || !r.ExpressionIncomplete {
						t.Fatalf("%s retained dangling query ownership: %+v", name, r)
					}
					for _, c := range r.Conditions {
						if c.StageID != "" || c.InputScopeID != "" || c.FieldBinding != nil {
							t.Fatalf("%s retained dangling condition: %+v", name, c)
						}
					}
				} else if len(r.Errors) != 0 || r.BindingGraph == nil {
					t.Fatalf("%s lexical/member control lost ownership: %+v", name, r)
				}
			}
		})
	}
}

func TestQueryParameterNestedScopeAuthoredReferences(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		withheld    bool
	}{
		{"partition body", `declare query_parameters(p:long); T | partition by Key (where X>p)`, true},
		{"partition inside mvapply", `declare query_parameters(p:long); T | mv-apply a=Arr on (partition by Key (where X>p))`, true},
		{"mvapply inside partition", `declare query_parameters(p:long); T | partition by Key (mv-apply a=Arr on (where a>p))`, true},
		{"nested selector is column", `declare query_parameters(p:long); T | mv-apply a=Arr on (partition by Key (project-away p | where X==1))`, false},
		{"outer let shadows nested read", `declare query_parameters(p:long); let p=2; T | mv-apply a=Arr on (where a>p)`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, value := range map[string]any{"extract": ExtractConditions(tc.query), "semantic": AnalyzeQuery(tc.query)} {
				r := invocationAPIJSON(t, value)
				ambiguous := strings.Contains(strings.Join(r.Errors, " "), "query parameter references are unresolved")
				if ambiguous != tc.withheld {
					t.Fatalf("%s ambiguity=%v want %v: %+v", name, ambiguous, tc.withheld, r)
				}
				if tc.withheld && (r.Dataflow != nil || r.BindingGraph != nil || r.Expression != nil) {
					t.Fatalf("%s nested reference retained owners: %+v", name, r)
				}
			}
		})
	}
}

func TestQueryParameterInvocationTraversalRequestBounds(t *testing.T) {
	const query = `declare query_parameters(p:long); let F=(X:(v:long),n:long){X | where v>n}; F(T,p)`
	for _, declarations := range []bool{false, true} {
		for _, semantic := range []bool{false, true} {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			budget.includeLetDeclarations = declarations
			baseline := extractConditionsInternal(query, budget)
			if semantic {
				_ = semanticFromExtraction(baseline, budget)
			}
			used := budget.work
			cancel()
			if !containsString(baseline.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld") {
				t.Fatalf("invalid parameter traversal baseline: %+v", baseline)
			}
			for _, delta := range []int{0, -1} {
				limits := defaultParseLimits()
				limits.maxWork = used + delta
				var value any
				if semantic {
					value = analyzeQueryContextOptions(context.Background(), query, limits, declarations)
				} else {
					value = extractConditionsContextOptions(context.Background(), query, limits, declarations)
				}
				r := invocationAPIJSON(t, value)
				if delta == 0 {
					if !strings.Contains(strings.Join(r.Errors, " "), "query parameter references are unresolved") {
						t.Fatalf("exact traversal budget failed semantic=%v declarations=%v: %+v", semantic, declarations, r)
					}
				} else if !strings.Contains(strings.Join(r.Errors, " "), "parser limit exceeded: work budget") {
					t.Fatalf("shared traversal budget escaped semantic=%v declarations=%v: %+v", semantic, declarations, r)
				}
				if r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) != 0 || r.Expression != nil {
					t.Fatalf("traversal limit/withholding leaked authority: %+v", r)
				}
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, value := range map[string]any{"extract": ExtractConditionsContext(ctx, query), "extract declarations": ExtractConditionsWithDeclarationsContext(ctx, query), "semantic": AnalyzeQueryContext(ctx, query), "semantic declarations": AnalyzeQueryWithDeclarationsContext(ctx, query)} {
		r := invocationAPIJSON(t, value)
		if !strings.Contains(strings.Join(r.Errors, " "), "canceled") || r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) != 0 {
			t.Fatalf("%s canceled parameter traversal leaked authority: %+v", name, r)
		}
	}
}
