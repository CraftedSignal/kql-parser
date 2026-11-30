package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestReachableLetFiltersMakeRootExpressionIncomplete(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantFields []string
		wantPipes  []int
	}{
		{
			name:       "union alias only",
			query:      `let A = T | where X == 1; union A, B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "union alias with downstream filter",
			query:      `let A = T | where X == 1; union A, B | where Z == 2`,
			wantFields: []string{"Z", "X"},
			wantPipes:  []int{0, -1},
		},
		{
			name:       "join alias with downstream filter",
			query:      `let A = T | where X == 1; B | where Z == 2 | join (A) on K`,
			wantFields: []string{"Z", "X"},
			wantPipes:  []int{0, -1},
		},
		{
			name:       "lookup alias",
			query:      `let A = T | where X == 1; B | lookup (A) on K`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "transitive let through nested union",
			query:      `let A = T | where X == 1; let C = A | where Y == 2; union C, B | where Z == 3`,
			wantFields: []string{"Z", "X", "Y"},
			wantPipes:  []int{0, -1, -1},
		},
		{
			name:       "union branches inside reachable let",
			query:      `let A = union (T | where X == 1), (U | where Y == 2); A`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
		},
		{
			name:       "materialize source alias",
			query:      `let A = materialize(T | where X == 1); union A, U`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "untranslatable reachable filter",
			query:      `let A = T | where tostring(X) != ""; union A, U | where Z == 3`,
			wantFields: []string{"Z"},
			wantPipes:  []int{0},
		},
		{
			name:       "transitive materialize alias",
			query:      `let A = materialize(T | where X == 1); let C = A | where Y == 2; union C, U`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if parsed.Expression != nil || !parsed.ExpressionIncomplete {
				t.Fatalf("ExtractConditions must mark the combined expression incomplete and publish no complete expression: %+v", parsed)
			}
			if !containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("missing let scope diagnostic: %v", parsed.Errors)
			}
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("ExtractConditions fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(parsed.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("ExtractConditions pipelines = %v, want %v", got, test.wantPipes)
			}
			if len(parsed.ExpressionFragments) == 0 {
				t.Fatalf("ExtractConditions should retain filter fragments: %+v", parsed)
			}
			parsedIndexes := make(map[int]bool)
			for _, fragment := range parsed.ExpressionFragments {
				for index := range referencedConditionIndexes(fragment) {
					parsedIndexes[index] = true
				}
			}
			for index := range parsed.Conditions {
				if !parsedIndexes[index] {
					t.Fatalf("ExtractConditions fragments dropped condition %d: %+v", index, parsed.ExpressionFragments)
				}
			}

			semantic := AnalyzeQuery(test.query)
			if semantic.Expression != nil || !semantic.ExpressionIncomplete || !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("AnalyzeQuery must mark the combined expression incomplete: %+v", semantic)
			}
			if got := conditionFields(semantic.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("AnalyzeQuery fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(semantic.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("AnalyzeQuery pipelines = %v, want %v", got, test.wantPipes)
			}
			if len(semantic.ExpressionFragments) == 0 {
				t.Fatalf("AnalyzeQuery should retain filter fragments: %+v", semantic)
			}
			semanticFields := make(map[string]bool)
			for _, fragment := range semantic.ExpressionFragments {
				for field := range semanticExpressionFields(fragment) {
					semanticFields[field] = true
				}
			}
			for _, field := range test.wantFields {
				if !semanticFields[field] {
					t.Fatalf("AnalyzeQuery fragments dropped condition %q: %+v", field, semantic.ExpressionFragments)
				}
			}
			encoded, err := json.Marshal(semantic)
			if err != nil {
				t.Fatal(err)
			}
			var restored SemanticQuery
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored.Expression != nil || !restored.ExpressionIncomplete || len(restored.ExpressionFragments) == 0 {
				t.Fatalf("JSON lost expression uncertainty or fragments: %+v", restored)
			}
		})
	}
}

func TestUnusedLetAndOrdinaryRootExpressionRemainComplete(t *testing.T) {
	for _, query := range []string{
		`let A = T | where X == 1; B | where Z == 2`,
		`let A = union (T | where X == 1), U; B | where Z == 2`,
		`B | where Z == 2`,
	} {
		t.Run(query, func(t *testing.T) {
			for api, parsed := range map[string]*ParseResult{"extract": ExtractConditions(query)} {
				if parsed.Expression == nil || parsed.ExpressionIncomplete || len(parsed.ExpressionFragments) != 0 {
					t.Fatalf("%s expression should remain complete: %+v", api, parsed)
				}
			}
			semantic := AnalyzeQuery(query)
			if semantic.Expression == nil || semantic.ExpressionIncomplete || len(semantic.ExpressionFragments) != 0 {
				t.Fatalf("semantic expression should remain complete: %+v", semantic)
			}
		})
	}
}

func TestLetExpressionIncompleteHonorsBudgetAndCancellation(t *testing.T) {
	query := `let A = T | where X == 1; union A, B | where Z == 2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled extraction returned partial output: %+v", got)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled analysis returned partial output: %+v", got)
	}

	limits := defaultParseLimits()
	limits.maxWork = 200
	if got := extractConditionsContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited extraction returned partial output: %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited analysis returned partial output: %+v", got)
	}
}
