package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func collectionCallResults(t *testing.T, q string) []ParseResult {
	t.Helper()
	values := []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)}
	results := make([]ParseResult, 0, len(values))
	for _, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result ParseResult
		if err = json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
	}
	return results
}

func TestCollectionCallAliasesPreserveUserFunctionNames(t *testing.T) {
	for _, name := range []string{"custommake_set", "custommake_list", "Custommake_set", "custom_make_list"} {
		for _, trivia := range []string{"", " ", "  ", "\t", " /* call */ "} {
			q := `let ` + name + `=(v:long){v+1}; T | extend X=` + name + trivia + `(B) | where X>1`
			for _, r := range collectionCallResults(t, q) {
				if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete {
					t.Fatalf("unexpected diagnostic or scope: %+v", r)
				}
				if got := r.ComputedExpressions["X"]; got != name+"(B)" {
					t.Fatalf("function identity changed: got %q want %q", got, name+"(B)")
				}
				if len(r.Conditions) != 1 || r.Conditions[0].Field != "X" {
					t.Fatalf("row predicate changed: %+v", r.Conditions)
				}
				if len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Expression != name+trivia+"(B)" {
					t.Fatalf("authored binding changed: %+v", r.Dataflow.Bindings)
				}
			}
		}
	}
}

func TestCollectionCallAliasesRetainBuiltins(t *testing.T) {
	for _, name := range []string{"make_set", "make_list"} {
		for _, trivia := range []string{"", " ", "\t", "\n", " /* call */ ", " // call\n "} {
			stage := `summarize X=` + name + trivia + `(B)`
			for _, r := range collectionCallResults(t, `T | `+stage+` | where X != "x"`) {
				if len(r.Errors) != 0 || r.ExpressionIncomplete || len(r.Aggregations) != 1 || r.Aggregations[0].Function != name || r.Aggregations[0].Field != "B" {
					t.Fatalf("builtin compatibility changed: %+v", r)
				}
				if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Stages) != 2 || r.Dataflow.Stages[0].Source != stage {
					t.Fatalf("builtin source or flow changed: %+v", r.Dataflow)
				}
			}
		}
	}
}

func TestCollectionCallAliasNestedOwnership(t *testing.T) {
	for _, q := range []string{
		`let custommake_set=(v:long){v+1}; T | join (U | extend X=custommake_set(B) | where X>1) on K | where A==1`,
		`let custommake_set=(v:long){v+1}; union (T | extend X=custommake_set(B) | where X>1), U`,
	} {
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var r map[string]any
			if err = json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			found := false
			var visit func(any)
			visit = func(value any) {
				switch v := value.(type) {
				case map[string]any:
					if expressions, ok := v["computed_expressions"].(map[string]any); ok {
						if x, exists := expressions["X"]; exists {
							found = true
							if x != "custommake_set(B)" {
								t.Fatalf("nested function changed: %v", x)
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
			visit(r)
			if !found {
				t.Fatal("missing nested metadata")
			}
			if errors, ok := r["errors"].([]any); ok && len(errors) > 0 {
				t.Fatalf("nested errors: %v", errors)
			}
		}
	}
}

func TestCollectionCallAliasesKeepQuotedLiterals(t *testing.T) {
	for _, literal := range []string{`"custommake_set(B)"`, `'custommake_list(B)'`, `@"make_set(B)"`} {
		for _, r := range collectionCallResults(t, `T | extend X=`+literal+` | where Y==1`) {
			if len(r.Errors) != 0 || r.ComputedExpressions["X"] != literal {
				t.Fatalf("literal changed: %+v", r)
			}
		}
	}
}

func TestCollectionCallAliasBudgets(t *testing.T) {
	q := `let custommake_set=(v:long){v+1}; T | extend X=custommake_set(B) | where X>1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q)} {
		if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
			t.Fatalf("cancellation leaked: %+v", r)
		}
	}
	if r := AnalyzeQueryContext(ctx, q); len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
		t.Fatalf("analysis cancellation leaked: %+v", r)
	}
	for _, kind := range []string{"work", "tokens", "metadata", "output"} {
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
				t.Fatalf("%s limit leaked: %+v", kind, r)
			}
		}
	}
	// An irrelevant long comment should not add per-byte work to the alias pass.
	q = `T | extend X=B /* ` + strings.Repeat("a", 30000) + ` */ | where X>1`
	for _, r := range collectionCallResults(t, q) {
		if len(r.Errors) > 0 {
			t.Fatalf("no-match work regressed: %v", r.Errors)
		}
	}
}

func TestCollectionCallAliasLexicalBoundaries(t *testing.T) {
	for _, q := range []string{
		`T | extend X=café_make_set(B)`, `T | extend X=make_setβ(B)`,
		`T | extend X=custommake_set(B)`, `T | extend X=make_list_suffix(B)`,
		`T | extend X=Make_set(B)`, `T | extend X=MAKE_LIST(B)`,
		`T | extend X=database("D").make_set(B)`, `T | extend X=database("D"). /* qualified */ make_set(B)`, `T | extend X=['make_set'](B)`,
		`T /* make_set(B) */ | extend X=B // make_list(B)`,
		`T | extend X="make_set(B)"`, `T | extend X=@"make_list(B)"`,
		`T | extend X=make_set`, `T | extend X=make_list + (B)`,
	} {
		if got := normalizeCollectionCallAliases(q); got != q {
			t.Fatalf("rewrote non-builtin: %q", got)
		}
	}
	for _, q := range []string{`T | summarize X=make_set(B)`, `T | summarize X=make_set /*call*/ (B)`} {
		want := strings.Replace(q, "make_set", "makeset", 1)
		if got := normalizeCollectionCallAliases(q); got != want {
			t.Fatalf("builtin rewrite %q want %q", got, want)
		}
	}
}

func TestCollectionCallAliasMultipleMappedEdits(t *testing.T) {
	stage := `summarize X=make_set /* set */ (B), Y=make_list /* list */ (C)`
	q := `T | ` + stage + ` | where X != "x" and Y != "y"`
	for _, r := range collectionCallResults(t, q) {
		if len(r.Errors) != 0 || r.ExpressionIncomplete || len(r.Conditions) != 2 || len(r.Aggregations) != 2 || r.Dataflow == nil || !r.Dataflow.Complete {
			t.Fatalf("multiple aliases changed scope: %+v", r)
		}
		if r.Aggregations[0].Function != "make_set" || r.Aggregations[1].Function != "make_list" || r.Dataflow.Stages[0].Source != stage {
			t.Fatalf("multiple alias metadata changed: %+v", r)
		}
		if len(r.Dataflow.Bindings) != 2 || r.Dataflow.Bindings[0].Expression != `make_set /* set */ (B)` || r.Dataflow.Bindings[1].Expression != `make_list /* list */ (C)` {
			t.Fatalf("multiple edit sources changed: %+v", r.Dataflow.Bindings)
		}
	}
}

func TestCollectionCallQualifiedPublicSource(t *testing.T) {
	for _, expression := range []string{`database("D") . make_set(B)`, `database("D"). /* c */ make_set(B)`} {
		stage := `extend X=` + expression
		for _, r := range collectionCallResults(t, `T | `+stage+` | where X>1`) {
			if len(r.Errors) > 0 || r.ExpressionIncomplete || r.ComputedExpressions["X"] != `database("D").make_set(B)` {
				t.Fatalf("qualified identity changed: %+v", r)
			}
			if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Expression != expression || r.Dataflow.Stages[0].Source != stage {
				t.Fatalf("qualified source changed: %+v", r.Dataflow)
			}
		}
	}
}

func TestCollectionCallLongTriviaBudget(t *testing.T) {
	comment := `/*` + strings.Repeat("a", 47000) + `*/`
	for _, q := range []string{`T | summarize ` + comment + ` make_set(B) | where A==1`, `T | summarize X=make_set ` + comment + ` (B) | where X>1`} {
		for _, r := range collectionCallResults(t, q) {
			if len(r.Errors) > 0 {
				t.Fatalf("linear trivia scan exhausted work: %v", r.Errors)
			}
		}
	}
}
