package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestPortablePredicatesUseVisibleShadowedLetBinding(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantFields []string
		wantPipes  []int
		incomplete bool
		candidate  bool
	}{
		{
			name:       "later plain binding shadows filtered binding",
			query:      `let A=T|where X==1; let A=U; union A,B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "later filtered binding is visible",
			query:      `let A=U; let A=T|where X==1; union A,B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "case distinct names remain distinct",
			query:      `let A=T|where X==1; let a=U|where Y==2; union A,B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "quoted duplicate name is shadowed",
			query:      `let ['A']=T|where X==1; let ["A"]=U; union ['A'],B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "dependency binds before later redefinition",
			query:      `let A=T|where X==1; let B=A|where Y==2; let A=U; B`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "dependency binds after redefinition",
			query:      `let A=T|where X==1; let A=U; let B=A|where Y==2; B`,
			wantFields: []string{"Y"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "transitive dependency keeps definition-time binding",
			query:      `let A=T|where X==1; let B=A|where Y==2; let A=U; let C=B|where Z==3; C`,
			wantFields: []string{"X", "Y", "Z"},
			wantPipes:  []int{-1, -1, -1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "forward dependency fails closed without later candidate leakage",
			query:      `let B=A|where Y==2; let A=T|where X==1; B`,
			wantFields: []string{"Y"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "used union body follows referenced tabular let",
			query:      `let D=T|where X==1; let A=union (D), U; A`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "union dependency uses visible shadowed binding",
			query:      `let D=T|where X==1; let D=U; let A=union (D), V; A`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "union body filter remains an incomplete candidate",
			query:      `let A=union (T|where X==1), U; A`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "unused unsupported union body stays out",
			query:      `let D=T|where X==1; let A=union (D), U; B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "unused shadowed declaration stays out",
			query:      `let A=T|where X==1; let A=U; B|where Z==3`,
			wantFields: []string{"Z"},
			wantPipes:  []int{0},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("ExtractConditions fields = %q, want %q; errors=%v", got, test.wantFields, parsed.Errors)
			}
			if got := conditionPipelines(parsed.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("ExtractConditions pipelines = %v, want %v", got, test.wantPipes)
			}
			if parsed.ExpressionIncomplete != test.incomplete {
				t.Fatalf("ExtractConditions incomplete = %t, want %t; errors=%v", parsed.ExpressionIncomplete, test.incomplete, parsed.Errors)
			}
			if hasUnownedLetCandidate(parsed.Conditions) != test.candidate {
				t.Fatalf("ExtractConditions unowned let candidates = %t, want %t: %+v", hasUnownedLetCandidate(parsed.Conditions), test.candidate, parsed.Conditions)
			}
			if test.incomplete && !containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("missing let ownership diagnostic: %v", parsed.Errors)
			}
			if !test.incomplete && containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("shadowed or unused let leaked an ownership diagnostic: %v", parsed.Errors)
			}

			semantic := AnalyzeQuery(test.query)
			if got := conditionFields(semantic.Conditions); !reflect.DeepEqual(got, test.wantFields) || semantic.ExpressionIncomplete != test.incomplete {
				t.Fatalf("AnalyzeQuery fields=%q incomplete=%t, want fields=%q incomplete=%t; errors=%v", got, semantic.ExpressionIncomplete, test.wantFields, test.incomplete, semantic.Errors)
			}
			if test.incomplete && (semantic.Expression != nil || len(test.wantFields) > 0 && len(semantic.ExpressionFragments) == 0) {
				t.Fatalf("AnalyzeQuery did not retain incomplete fragments: %+v", semantic)
			}
			encoded, err := json.Marshal(semantic)
			if err != nil {
				t.Fatal(err)
			}
			var restored SemanticQuery
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored.ExpressionIncomplete != test.incomplete || !reflect.DeepEqual(conditionFields(restored.Conditions), test.wantFields) {
				t.Fatalf("JSON lost shadow-resolution result: %+v", restored)
			}
		})
	}
}

func TestShadowedLetResolutionUsesSharedBudgetAndCancellation(t *testing.T) {
	query := `let A=T|where X==1; let B=A|where Y==2; let A=U; union B,C`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled extraction returned partial output: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled analysis returned partial output: %+v", result)
	}

	limits := defaultParseLimits()
	limits.maxWork = 100
	if result := extractConditionsContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited extraction returned partial output: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited analysis returned partial output: %+v", result)
	}
}

func hasUnownedLetCandidate(conditions []Condition) bool {
	for _, condition := range conditions {
		if condition.Pipeline == -1 {
			return true
		}
	}
	return false
}
