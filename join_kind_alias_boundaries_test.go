package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestJoinKindAliasesNeverRewriteScalarIdentifiers(t *testing.T) {
	for _, name := range []string{"leftantisemiValue", "rightantisemiValue", "leftsemijoinValue", "rightsemijoinValue"} {
		for _, assignment := range []string{"kind=" + name, "kind = " + name, "otherkind=" + name} {
			field := "kind"
			if assignment == "otherkind="+name {
				field = "otherkind"
			}
			q := `T | extend ` + assignment + ` | where ` + field + `=="x"`
			for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var r ParseResult
				if err = json.Unmarshal(raw, &r); err != nil {
					t.Fatal(err)
				}
				if len(r.Errors) > 0 || r.ComputedExpressions[field] != name || r.ComputedFields[field] != name {
					t.Fatalf("scalar identity changed for %s: %+v", assignment, r)
				}
				if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Expression != name || len(r.Conditions) != 1 || r.Conditions[0].SourceField != name {
					t.Fatalf("provenance disagrees for %s: %+v", assignment, r)
				}
			}
		}
	}
}

func TestJoinKindAliasHeadersRetainAuthoredSource(t *testing.T) {
	for _, tc := range []struct{ alias, canonical string }{{"leftantisemi", "leftanti"}, {"rightantisemi", "rightanti"}, {"leftsemijoin", "leftsemi"}, {"rightsemijoin", "rightsemi"}} {
		for _, header := range []string{`kind=` + tc.alias + ` `, `/* before */ kind /* name */ = /* value */ ` + tc.alias + ` `, "kind\t=\n" + tc.alias + " // body\n ", `hint.strategy=broadcast kind=` + tc.alias + ` `, `hint.shufflekey=K kind=` + tc.alias + ` `, `hint.shufflekey=['Column'] kind=` + tc.alias + ` `, `hint.strategy="broadcast" kind=` + tc.alias + ` `, `hint.strategy=(broadcast) kind=` + tc.alias + ` `, `HINT.strategy=broadcast kind=` + tc.alias + ` `, `hint.remote=auto hint.strategy=shuffle kind=` + tc.alias + ` `, `kind=` + tc.alias + ` hint.strategy=broadcast `, `hint.strategy=broadcast /* header */ kind=` + tc.alias + ` `} {
			stage := `join ` + header + `(U | where B==1) on K`
			q := `T | ` + stage + ` | where A==2`
			for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var r ParseResult
				if err = json.Unmarshal(raw, &r); err != nil {
					t.Fatal(err)
				}
				if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Type != tc.canonical || len(r.Conditions) != 1 || r.Conditions[0].Field != "A" || r.ExpressionIncomplete {
					t.Fatalf("join alias or child scope changed for %s: %+v", header, r)
				}
				if r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Stages) != 2 || r.Dataflow.Stages[0].Source != stage || r.Dataflow.Stages[0].Command != "join" || r.Dataflow.Stages[0].Effect != "opaque" {
					t.Fatalf("join source/flow changed: %+v", r.Dataflow)
				}
			}
		}
	}
}

func TestJoinKindAliasNormalizerRejectsDecoysAndPrefixes(t *testing.T) {
	for _, q := range []string{
		`T | extend kind=leftantisemiValue`, `T | extend otherkind=leftantisemi`,
		`T | where Message == "join kind=leftantisemi"`, `T | where Message == @"join kind=rightantisemi"`,
		`T /* | join kind=leftantisemi (Ghost) on K */ | where A==1`,
		`T | project ['join kind=leftantisemi']`,
		`T | join kind=leftantisemiValue (U) on K`, `T | join kind=leftantisemiβ (U) on K`,
		`T | join kind=leftantisemi.foo (U) on K`, `T | join kind=leftantisemi_value (U) on K`,
		`T | JOIN kind=leftantisemi (U) on K`, `T | join kind=LeftAntiSemi (U) on K`,
		`T | extend j=toscalar(U | project kind=leftantisemiValue)`,
	} {
		if got := normalizeJoinKindAliases(q); got != q {
			t.Fatalf("non-kind token rewritten: %q", got)
		}
	}
}

func TestJoinKindAliasNestedScalarOwnership(t *testing.T) {
	for _, q := range []string{
		`T | join (U | extend kind=leftantisemiValue | where kind=="x") on K | where A==1`,
		`union (T | extend kind=leftantisemiValue | where kind=="x"), U`,
		`let Q=U; T | join (Q | extend kind=leftantisemiValue | where kind=="x") on K`,
	} {
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, _ := json.Marshal(value)
			var r map[string]any
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if errors, ok := r["errors"].([]any); ok && len(errors) > 0 {
				t.Fatalf("nested errors: %v", errors)
			}
			found := false
			var visit func(any)
			visit = func(value any) {
				switch x := value.(type) {
				case map[string]any:
					for _, key := range []string{"computed_expressions", "computed_fields"} {
						if fields, ok := x[key].(map[string]any); ok {
							if field, ok := fields["kind"]; ok {
								found = true
								if field != "leftantisemiValue" {
									t.Fatalf("nested identifier changed: %v", field)
								}
							}
						}
					}
					for _, child := range x {
						visit(child)
					}
				case []any:
					for _, child := range x {
						visit(child)
					}
				}
			}
			visit(r)
			if !found {
				t.Fatal("missing nested scalar metadata")
			}
		}
	}
}

func TestJoinKindAliasBudgets(t *testing.T) {
	q := `T | join hint.strategy=broadcast kind=leftantisemi (U | where B==1) on K | where A==2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, value := range []any{ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)} {
		raw, _ := json.Marshal(value)
		var r ParseResult
		_ = json.Unmarshal(raw, &r)
		if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
			t.Fatalf("cancellation leaked output: %+v", r)
		}
	}
	for _, kind := range []string{"work", "tokens", "metadata", "output"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			switch kind {
			case "work":
				limits.maxWork = 50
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
				if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
					t.Fatalf("limit leaked output: %+v", r)
				}
			}
		})
	}
}

func TestJoinKindAliasMalformedValuesRemainDiagnosed(t *testing.T) {
	for _, q := range []string{`T | join kind=leftantisemiValue (U) on K | where A==1`, `T | join kind=leftantisemi.foo (U) on K | where A==1`, `T | join kind=leftantisemi`} {
		for _, value := range []any{ExtractConditions(q), AnalyzeQuery(q)} {
			raw, _ := json.Marshal(value)
			var r ParseResult
			_ = json.Unmarshal(raw, &r)
			if len(r.Errors) == 0 {
				t.Fatalf("malformed header accepted: %+v", r)
			}
		}
	}
}

func TestJoinKindAliasLongHeaderTriviaStaysBounded(t *testing.T) {
	comment := `/*` + strings.Repeat("x", 30000) + `*/`
	for _, q := range []string{`T | ` + comment + ` join kind=leftantisemi (U) on K | where A==1`, `T | join ` + comment + ` kind=leftantisemi (U) on K | where A==1`} {
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, _ := json.Marshal(value)
			var r ParseResult
			_ = json.Unmarshal(raw, &r)
			if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].Field != "A" {
				t.Fatalf("header trivia exhausted budget: errors=%v", r.Errors)
			}
		}
	}
}

func TestJoinKindAliasHintNestedAndDecoys(t *testing.T) {
	for _, q := range []string{
		`T | join (U | join hint.shufflekey=K kind=leftantisemi (V) on K) on K | where A==1`,
		`union (T | join hint.strategy=broadcast kind=leftantisemi (U) on K), V | where A==1`,
	} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) != 0 {
				t.Fatalf("nested header failed: %v", r.Errors)
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			if len(r.Errors) != 0 {
				t.Fatalf("nested analysis failed: %v", r.Errors)
			}
		}
	}
	for _, q := range []string{
		`T | join hint.strategy=broadcast U | project kind=leftantisemi`,
		`T | join hint.strategy==broadcast kind=leftantisemi (U) on K`,
		`T | join hint.strategy=(broadcast | project kind=leftantisemi) (U) on K`,
		`T | join hint.strategy="kind=leftantisemi" U on K`,
		`T | join hint.strategy=(broadcast kind=leftantisemi (U) on K`,
		`T | join hint.strategy=broadcastValue kind=leftantisemiValue (U) on K`,
	} {
		if got := normalizeJoinKindAliases(q); got != q {
			t.Fatalf("rewrote header decoy: %s", got)
		}
	}
}
