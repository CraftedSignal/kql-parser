package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestOpaqueLetDependencyCannotPublishCompleteExpression(t *testing.T) {
	tests := []string{
		`let Hidden=T|where Y==2; let Rows=database("db").U|join ((Hidden)[abc]) on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|lookup ((Hidden)[abc]) on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|union (Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; union Hidden.foo,U|where X==1`,
		`let Hidden=T|where Y==2; U|join Hidden.foo on K|where X==1`,
		`let Hidden=T|where Y==2; U|lookup Hidden.foo on K|where X==1`,
		`let Hidden=T|where Y==2; let Rows=union Hidden.foo,U; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f(Hidden); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=Hidden.foo; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Alias=Rows; Alias|where X==1`,
		`let Hidden=T|where Y==2; let Rows=materialize((Hidden)[abc]); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; U|join (Rows) on K|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; union Rows,U|where X==1`,
	}
	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			result := ExtractConditions(query)
			if result.Expression != nil || !result.ExpressionIncomplete || !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("unsupported dependency published complete expression: expression=%+v incomplete=%v errors=%v", result.Expression, result.ExpressionIncomplete, result.Errors)
			}
			if containsConditionField(result.Conditions, "Y") {
				t.Fatalf("guessed dependency predicate ownership: %+v", result.Conditions)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var decoded ParseResult
			if err = json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.Expression != nil || !decoded.ExpressionIncomplete || !containsString(decoded.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("JSON lost uncertainty: %+v", decoded)
			}
			semantic := AnalyzeQuery(query)
			if semantic.Expression != nil || !semantic.ExpressionIncomplete || !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("semantic conversion lost uncertainty: %+v", semantic)
			}
		})
	}
}

func TestOpaqueLetDependencyOnlyAffectsReachableBindings(t *testing.T) {
	tests := []string{
		`let Hidden=T|where Y==2; let Rows=datatable(Hidden:int)[1]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=datatable(X:string)["Hidden"]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=cluster("c").database("db").Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|join (database("db").Hidden)[abc] on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|lookup (database("db").Hidden)[abc] on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|union (database("db").Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=other.Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=Hidden(1); Rows|where X==1`,
		`let Rows=datatable(X:int)[1,2]; Rows|where X==1`,
		`let Rows=externaldata(X:int)["https://example.invalid/data"]; let Alias=materialize(Rows); Alias|where X==1`,
		`let N=2; let Rows=f(N); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f("Hidden"); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f(1 /* Hidden */); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; U|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Rows=U; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let rows=U; rows|where X==1`,
		`let Rows=U; let Alias=Rows; let Rows=(T)[abc]; Alias|where X==1`,
		`let N=2; let Names=dynamic(["a","b"]); U|where X==N and Name in (Names)`,
		`let Rows=U; let Alias=materialize(Rows); Alias|where X==1`,
	}
	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			result := ExtractConditions(query)
			if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("unused/shadowed body or supported alias tainted expression: %+v", result)
			}
			if containsConditionField(result.Conditions, "Y") {
				t.Fatalf("unreachable predicate leaked: %+v", result.Conditions)
			}
		})
	}
}

func TestOpaqueLetDependencyUsesSharedBudgetAndCancellation(t *testing.T) {
	query := `let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Alias=Rows; Alias|where X==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 50
	for _, result := range []*ParseResult{ExtractConditionsContext(ctx, query), extractConditionsContext(context.Background(), query, limits)} {
		if len(result.Errors) == 0 || len(result.Conditions) != 0 || result.Expression != nil {
			t.Fatalf("aborted parse exposed partial graph: %+v", result)
		}
		if !strings.Contains(strings.Join(result.Errors, " "), "context canceled") && !strings.Contains(strings.Join(result.Errors, " "), "work budget") {
			t.Fatalf("missing abort reason: %v", result.Errors)
		}
	}
}

func TestFilteredIndexedLetRetainsExplicitUnownedCandidate(t *testing.T) {
	query := `let Rows=(DB | where Y==2)[abc]; let Alias=Rows; Alias | where X==1`
	result := ExtractConditions(query)
	if result.Expression != nil || !result.ExpressionIncomplete || !containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("indexed declaration lost uncertainty: %+v", result)
	}
	found := false
	for _, condition := range result.Conditions {
		if condition.Field == "Y" {
			found = true
			if condition.Pipeline != -1 || condition.StageID != "" || condition.InputScopeID != "" {
				t.Fatalf("indexed declaration acquired invented ownership: %+v", condition)
			}
		}
		if condition.Field == "X" && (condition.StageID == "" || condition.InputScopeID == "") {
			t.Fatalf("root predicate lost native ownership: %+v", condition)
		}
	}
	if !found {
		t.Fatalf("declaration candidate silently disappeared: %+v", result.Conditions)
	}
	if result.Dataflow == nil || result.Dataflow.Complete {
		t.Fatalf("indexed output claimed complete lineage: %+v", result.Dataflow)
	}
}
