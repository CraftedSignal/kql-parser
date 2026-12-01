package kql

import (
	"context"
	"encoding/json"
	"testing"
)

// A user-defined scalar function is invoked by its whole authored identifier:
// https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions.
func TestMaterializeSuffixKeepsComputedExpression(t *testing.T) {
	for _, call := range []string{`dematerialize(B)`, `dematerialize (B)`, `dematerialize  (B)`} {
		q := `let dematerialize=(v:string){tolower(v)}; T | extend X=` + call + ` | where X=="a"`
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var r ParseResult
			if err = json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if len(r.Errors) > 0 || r.ExpressionIncomplete || r.ComputedExpressions["X"] != `dematerialize(B)` {
				t.Fatalf("function identifier changed: %+v", r)
			}
			if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Expression != call {
				t.Fatalf("computed expression disagrees with authored binding: %+v", r.Dataflow)
			}
		}
	}
}

func TestMaterializeNormalizationUsesWholeFunctionName(t *testing.T) {
	for _, q := range []string{
		`T | extend X=dematerialize(B)`, `T | extend X=dematerialize (B)`,
		`T | extend X=materializeSuffix(B)`, `T | extend X=foo_materialize(B)`,
		`T | extend X=ématerialize(B)`, `T | extend X=materializeé(B)`,
		`T | extend X=Materialize(B)`, `T | extend X=namespace.materialize(B)`,
		`T | extend X="materialize(B)"`, `T /* materialize(Ghost) */ | where A==1`,
		"T // materialize(Ghost)\n | where A==1", `T | project ['materialize(B)']`,
		`T | extend X=['materialize'](B)`, `T | extend X=materialize`,
	} {
		if got := normalizeMaterializeCalls(q); got != q {
			t.Fatalf("non-wrapper rewritten: %q", got)
		}
	}
	for _, q := range []string{
		`materialize(T | where A==1)`, `materialize (T | where A==1)`,
		"materialize\t\n(T | where A==1)",
	} {
		got := normalizeMaterializeCalls(q)
		if got == q {
			t.Fatalf("wrapper not removed: %q", q)
		}
		for _, value := range []any{ExtractConditions(q), AnalyzeQuery(q)} {
			raw, _ := json.Marshal(value)
			var r ParseResult
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].Field != "A" || r.ExpressionIncomplete || r.Dataflow == nil {
				t.Fatalf("wrapper handling changed for %q: %+v", q, r)
			}
		}
	}
}

func TestMaterializeSuffixNestedAndUnicode(t *testing.T) {
	for _, q := range []string{
		`let dematerialize=(v:string){tolower(v)}; T | join (U | extend X=dematerialize(B) | where X=="α") on K | where A==1`,
		`let dematerialize=(v:string){tolower(v)}; union (T | extend X=dematerialize(B) | where X=="α"), U`,
	} {
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var decoded map[string]any
			if err = json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if errors, ok := decoded["errors"].([]any); ok && len(errors) > 0 {
				t.Fatalf("nested errors: %v", errors)
			}
			found := false
			var visit func(any)
			visit = func(value any) {
				switch v := value.(type) {
				case map[string]any:
					if expressions, ok := v["computed_expressions"].(map[string]any); ok {
						if x, ok := expressions["X"]; ok {
							found = true
							if x != "dematerialize(B)" {
								t.Fatalf("nested expression rewritten: %v", x)
							}
						}
					}
					for _, child := range v {
						visit(child)
					}
				case []any:
					for _, child := range v {
						visit(child)
					}
				}
			}
			visit(decoded)
			if !found {
				t.Fatalf("missing nested computed expression in %q", q)
			}
		}
	}
}

func TestMaterializeNormalizationBudgetAndCancellation(t *testing.T) {
	q := `let dematerialize=(v:string){tolower(v)}; T | extend X=dematerialize(B) | where X=="α"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, value := range []any{ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)} {
		raw, _ := json.Marshal(value)
		var r ParseResult
		_ = json.Unmarshal(raw, &r)
		if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil || len(r.ComputedExpressions) > 0 {
			t.Fatalf("cancellation leaked output: %+v", r)
		}
	}
	for _, kind := range []string{"work", "tokens", "metadata", "output"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			switch kind {
			case "work":
				limits.maxWork = 100
			case "tokens":
				limits.maxTokens = 2
			case "metadata":
				limits.maxMetadataItems = 1
			case "output":
				limits.maxOutputItems = 1
			}
			for _, value := range []any{extractConditionsContext(context.Background(), q, limits), analyzeQueryContext(context.Background(), q, limits)} {
				raw, _ := json.Marshal(value)
				var r ParseResult
				_ = json.Unmarshal(raw, &r)
				if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil || len(r.ComputedExpressions) > 0 {
					t.Fatalf("limit leaked output: %+v", r)
				}
			}
		})
	}
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	b.limits.maxTokens = 0
	if got := normalizeMaterializeCalls(`T | extend X=dematerialize(B)`, &kqlSourceRecorder{Budget: b}); got != `T | extend X=dematerialize(B)` || b.work == 0 || b.tokens != 0 {
		t.Fatal("normalizer must charge work without duplicate tokens")
	}
}

func TestMaterializeNormalizationRetainsTriviaAndNestedCalls(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{`materialize(materialize(T | where A==1))`, `((T | where A==1))`},
		{`materialize /* α materialize(Ghost) */ (T)`, ` /* α materialize(Ghost) */ (T)`},
		{"materialize // α materialize(Ghost)\n (T)", " // α materialize(Ghost)\n (T)"},
	} {
		if got := normalizeMaterializeCalls(tc.query); got != tc.want {
			t.Fatalf("normalization lost trivia or nested owner: %q", got)
		}
	}
	for _, q := range []string{`materialize(`, `T | extend X=dematerialize(`} {
		for _, value := range []any{ExtractConditions(q), AnalyzeQuery(q)} {
			raw, _ := json.Marshal(value)
			var r ParseResult
			_ = json.Unmarshal(raw, &r)
			if len(r.Errors) == 0 {
				t.Fatalf("malformed wrapper accepted: %+v", r)
			}
		}
	}
}
