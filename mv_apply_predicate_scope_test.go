package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Microsoft 12.4.1 accepts this element filter; it belongs to expanded rows,
// never the source array or the surrounding pipeline's predicate expression.
func TestMvApplyPredicateScopeWitness(t *testing.T) {
	query := `T | where User == "alice" | mv-apply x=Arr to typeof(long) on (where x > 1 | summarize Total=sum(x)) | where Total > 2`
	result := ExtractConditions(query)
	if len(result.Errors) != 0 {
		t.Fatal(result.Errors)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Scopes []struct {
			StageID string `json:"stage_id"`
			Columns []struct {
				Name, Expression string
				ElementType      string `json:"element_type"`
			} `json:"expanded_columns"`
			Conditions []Condition `json:"conditions"`
		} `json:"mv_apply_predicate_scopes"`
	}
	if err := json.Unmarshal(encoded, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Scopes) != 1 {
		t.Fatalf("expanded-row predicate scope missing: %s", encoded)
	}
	scope := view.Scopes[0]
	if scope.StageID != result.Dataflow.Stages[1].ID || len(scope.Columns) != 1 || scope.Columns[0].Name != "x" || scope.Columns[0].Expression != "Arr" || scope.Columns[0].ElementType != "long" || len(scope.Conditions) != 1 || scope.Conditions[0].Field != "x" || scope.Conditions[0].Value != "1" {
		t.Fatalf("wrong local predicate/header: %s", encoded)
	}
	if len(result.Conditions) != 2 || result.Conditions[0].Field != "User" || result.Conditions[1].Field != "Total" || result.Expression != nil || !result.ExpressionIncomplete || result.Dataflow.Complete {
		t.Fatalf("root contract changed: %s", encoded)
	}
}

func TestMvApplyDocumentedHeadersAndAllPublicAPIs(t *testing.T) {
	for _, tc := range []struct {
		header, body, index, limit string
		columns                    []MvApplyExpandedColumn
	}{
		{`x=Arr to typeof(long)`, `where x > 1 | summarize Total=sum(x)`, "", "", []MvApplyExpandedColumn{{Name: "x", Expression: "Arr", ElementType: "long"}}},
		{`with_itemindex=index value=Arr to typeof(long)`, `where index >= 2`, "index", "", []MvApplyExpandedColumn{{Name: "value", Expression: "Arr", ElementType: "long"}}},
		{`x=Arr, y=Other to typeof(real) limit 10`, `where x > 1 and y < 5`, "", "10", []MvApplyExpandedColumn{{Name: "x", Expression: "Arr"}, {Name: "y", Expression: "Other", ElementType: "real"}}},
		{`Arr to typeof(long) limit 0`, `where Arr > 1`, "", "0", []MvApplyExpandedColumn{{Name: "Arr", Expression: "Arr", ElementType: "long"}}},
		{`x=array_slice(Arr,0,2) to typeof(long)`, `where x > 1`, "", "", []MvApplyExpandedColumn{{Name: "x", Expression: "array_slice(Arr,0,2)", ElementType: "long"}}},
		{`with_itemindex=['序'] ['值']=Arr to typeof(long) limit 3`, `where ['序'] >= 1 and ['值'] > 2`, "序", "3", []MvApplyExpandedColumn{{Name: "值", Expression: "Arr", ElementType: "long"}}},
	} {
		query := `T | where User == "alice" | mv-apply ` + tc.header + ` on (` + tc.body + `) | where User == "bob"`
		t.Run(tc.header, func(t *testing.T) {
			var baseline *QueryDataflow
			for _, api := range mvApplyScopeAPIs(query) {
				data, err := json.Marshal(api.result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Errors     []string
					Conditions []Condition
					Dataflow   *QueryDataflow
					Sources    []string                `json:"data_sources"`
					Scopes     []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
					Incomplete bool                    `json:"expression_incomplete"`
				}
				if err := json.Unmarshal(data, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) != 0 || len(view.Scopes) != 1 || len(view.Conditions) != 2 || view.Conditions[0].Field != "User" || view.Conditions[1].Field != "User" || !view.Incomplete || view.Dataflow == nil || view.Dataflow.Complete || len(view.Dataflow.Stages) != 3 || !reflect.DeepEqual(view.Sources, []string{"T"}) {
					t.Fatalf("%s root contract: %s", api.name, data)
				}
				if baseline == nil {
					baseline = view.Dataflow
				} else if !reflect.DeepEqual(baseline, view.Dataflow) {
					t.Fatalf("%s graph changed across API variants", api.name)
				}
				scope := view.Scopes[0]
				if scope.StageID != view.Dataflow.Stages[1].ID || !reflect.DeepEqual(scope.ExpandedColumns, tc.columns) || scope.ItemIndex != tc.index || scope.RowLimit != tc.limit || scope.ExpressionIncomplete || len(scope.Conditions) == 0 || len(scope.Pipelines) != 1 || scope.Pipelines[0].Source != "" {
					t.Fatalf("%s local scope/header: %s", api.name, data)
				}
				if query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != view.Dataflow.Stages[1].Source || query[scope.BodySpan.StartByte:scope.BodySpan.EndByte] != tc.body {
					t.Fatalf("%s authored spans changed: %+v", api.name, scope)
				}
				assertMvApplyLocalConditions(t, scope)
				// JSON must retain the complete actual API result, including semantic leaves.
				var raw any
				if err := json.Unmarshal(data, &raw); err != nil {
					t.Fatal(err)
				}
				round, err := json.Marshal(raw)
				if err != nil {
					t.Fatal(err)
				}
				var left, right any
				if err := json.Unmarshal(data, &left); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(round, &right); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(left, right) {
					t.Fatalf("%s JSON changed scope", api.name)
				}
			}
			parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
			if parsed.MvApplyPredicateScopes[0].Expression == nil || semantic.MvApplyPredicateScopes[0].Expression == nil || semantic.MvApplyPredicateScopes[0].Expression.Operator != parsed.MvApplyPredicateScopes[0].Expression.Operator {
				t.Fatal("complete local Boolean view missing")
			}
		})
	}
}

func TestMvApplyRepeatedAndNestedScopes(t *testing.T) {
	const stage = `mv-apply x=Arr to typeof(long) on (where x > 1)`
	query := `T | extend label="雪" | ` + stage + ` | ` + stage
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || len(parsed.MvApplyPredicateScopes) != 2 {
		t.Fatalf("repeated scopes: %+v", parsed)
	}
	left, right := parsed.MvApplyPredicateScopes[0], parsed.MvApplyPredicateScopes[1]
	if left.StageID == right.StageID || left.SourceSpan.StartByte == right.SourceSpan.StartByte || query[left.SourceSpan.StartByte:left.SourceSpan.EndByte] != stage || query[right.SourceSpan.StartByte:right.SourceSpan.EndByte] != stage {
		t.Fatalf("duplicate text confused stage ownership: %+v", parsed.MvApplyPredicateScopes)
	}
	parsed.MvApplyPredicateScopes[0].Conditions[0].RHS.Value = "changed"
	if parsed.MvApplyPredicateScopes[1].Conditions[0].RHS.Value != "1" {
		t.Fatal("sibling operands alias")
	}
	body := `mv-apply y=Arr to typeof(long) on (where y > 1) | where x > 2`
	query = `T | mv-apply x=Arr to typeof(long) on (` + body + `)`
	for _, api := range mvApplyScopeAPIs(query) {
		encoded, _ := json.Marshal(api.result)
		var view struct {
			Errors []string
			Scopes []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
		}
		if err := json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) != 0 || len(view.Scopes) != 1 || len(view.Scopes[0].Scopes) != 1 {
			t.Fatalf("%s nested scopes: %s", api.name, encoded)
		}
		outer := view.Scopes[0]
		inner := outer.Scopes[0]
		if !outer.ExpressionIncomplete || inner.ExpressionIncomplete || len(outer.Conditions) != 1 || outer.Conditions[0].Field != "x" || outer.Conditions[0].PipeStage != 1 || len(inner.Conditions) != 1 || inner.Conditions[0].Field != "y" || inner.Conditions[0].PipeStage != 0 {
			t.Fatalf("%s nested predicates flattened: %s", api.name, encoded)
		}
		if len(outer.Stages) != 2 || inner.StageID != outer.Stages[0].ID || body[inner.SourceSpan.StartByte:inner.SourceSpan.EndByte] != outer.Stages[0].Source || body[inner.BodySpan.StartByte:inner.BodySpan.EndByte] != `where y > 1` {
			t.Fatalf("%s nested local ownership: %s", api.name, encoded)
		}
		assertMvApplyLocalConditions(t, outer)
		assertMvApplyLocalConditions(t, inner)
	}
}

func TestMvApplyUnsupportedShapesStayExplicitAndConservative(t *testing.T) {
	for _, tc := range []struct{ header, body string }{
		{`['']=Arr`, `where Arr > 1`},
		{`x=Arr to typeof(Unknown)`, `where x > 1`},
		{`x=Arr, x=Other`, `where x > 1`},
		{`with_itemindex=x x=Arr`, `where x > 1`},
		{`x=Arr limit 2147483648`, `where x > 1`},
		{`x=Arr+`, `where x > 1`},
		{`array_slice(Arr,0,2)`, `where x > 1`},

		{`x=Arr`, `project n=toscalar(U | where X == 1 | count)`},
		{`x=Arr`, `invoke ArbitraryFunction()`},
	} {
		query := `T | mv-apply ` + tc.header + ` on (` + tc.body + `)`
		t.Run(tc.header+"/"+tc.body, func(t *testing.T) {
			for _, api := range mvApplyScopeAPIs(query) {
				encoded, _ := json.Marshal(api.result)
				var view struct {
					Scopes     []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
					Conditions []Condition
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Scopes) != 1 || !view.Scopes[0].ExpressionIncomplete || len(view.Scopes[0].Warnings) == 0 || len(view.Scopes[0].Conditions) != 0 || view.Scopes[0].Expression != nil || len(view.Conditions) != 0 {
					t.Fatalf("%s uncertified shape became a predicate: %s", api.name, encoded)
				}
			}
		})
	}
	for _, query := range []string{`T | extend message="mv-apply x=Arr on (where x > 1)"`, "T // mv-apply x=Arr on (where x>1)\n| project X", `let unused=T | mv-apply x=Arr on (where x>1); U | project X`} {
		if result := ExtractConditions(query); len(result.MvApplyPredicateScopes) != 0 {
			t.Fatalf("non-selected scope leaked: %+v", result)
		}
	}
}

func TestMvApplyScopedCopiesAndLimits(t *testing.T) {
	const query = `T | mv-apply x=Arr to typeof(long) on (where x > 1)`
	parsed := ExtractConditions(query)
	semantic := semanticFromExtraction(parsed, nil)
	if len(semantic.MvApplyPredicateScopes) != 1 {
		t.Fatal("semantic sidecar missing")
	}
	parsed.MvApplyPredicateScopes[0].ExpandedColumns[0].Name = "changed"
	parsed.MvApplyPredicateScopes[0].Conditions[0].RHS.Value = "changed"
	if semantic.MvApplyPredicateScopes[0].ExpandedColumns[0].Name != "x" || semantic.MvApplyPredicateScopes[0].Conditions[0].RHS.Value != "1" || semantic.MvApplyPredicateScopes[0].Expression.Condition.RHS.Value != "1" {
		t.Fatal("semantic copies alias caller-owned scoped metadata")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, result := range []any{ExtractConditionsContext(ctx, query), ExtractConditionsWithDeclarationsContext(ctx, query), AnalyzeQueryContext(ctx, query), AnalyzeQueryWithDeclarationsContext(ctx, query)} {
		assertMvApplyAtomicFailure(t, result)
	}
	for _, kind := range []string{"work", "output", "metadata", "bytes"} {
		limits := defaultParseLimits()
		switch kind {
		case "work":
			limits.maxWork = 1
		case "output":
			limits.maxOutputItems = 1
		case "metadata":
			limits.maxMetadataItems = 1
		case "bytes":
			limits.maxMetadataBytes = 1
		}
		assertMvApplyAtomicFailure(t, extractConditionsContext(context.Background(), query, limits))
		assertMvApplyAtomicFailure(t, analyzeQueryContext(context.Background(), query, limits))
	}
	budget, release := newParseBudget(context.Background(), defaultParseLimits())
	defer release()
	result := extractConditionsInternal(query, budget)
	if len(result.Errors) != 0 {
		t.Fatal(result.Errors)
	}
	limits := defaultParseLimits()
	limits.maxMetadataItems = budget.metadataItems
	if got := extractConditionsContext(context.Background(), query, limits); len(got.Errors) != 0 {
		t.Fatalf("extraction allowance changed: %v", got.Errors)
	}
	assertMvApplyAtomicFailure(t, analyzeQueryContext(context.Background(), query, limits))
}

func assertMvApplyAtomicFailure(t *testing.T, result any) {
	t.Helper()
	data, _ := json.Marshal(result)
	var view struct {
		Errors     []string
		Scopes     []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
		Conditions []Condition
		Dataflow   *QueryDataflow
	}
	if err := json.Unmarshal(data, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Errors) == 0 || len(view.Scopes) != 0 || len(view.Conditions) != 0 || view.Dataflow != nil {
		t.Fatalf("failure leaked partial scopes: %s", data)
	}
}
func assertMvApplyLocalConditions(t *testing.T, scope MvApplyPredicateScope) {
	t.Helper()
	for _, condition := range scope.Conditions {
		if condition.StageID != "" || condition.InputScopeID != "" || condition.FieldBinding != nil || condition.Pipeline < 0 || condition.Pipeline >= len(scope.Pipelines) {
			t.Fatalf("foreign provenance on local predicate: %+v", condition)
		}
		if condition.RHS != nil && condition.RHS.FieldBinding != nil {
			t.Fatal("foreign RHS provenance")
		}
	}
}
func mvApplyScopeAPIs(query string) []struct {
	name   string
	result any
} {
	return []struct {
		name   string
		result any
	}{
		{"extract", ExtractConditions(query)}, {"extract context", ExtractConditionsContext(context.Background(), query)},
		{"analyze", AnalyzeQuery(query)}, {"analyze context", AnalyzeQueryContext(context.Background(), query)},
		{"extract declarations", ExtractConditionsWithDeclarations(query)}, {"extract declarations context", ExtractConditionsWithDeclarationsContext(context.Background(), query)},
		{"analyze declarations", AnalyzeQueryWithDeclarations(query)}, {"analyze declarations context", AnalyzeQueryWithDeclarationsContext(context.Background(), query)},
	}
}

func TestMvApplyEmptyItemIndexPresence(t *testing.T) {
	for _, header := range []string{`x=Arr`, `with_itemindex=[''] x=Arr`} {
		for _, api := range mvApplyScopeAPIs(`T | mv-apply ` + header + ` on (where x>1)`) {
			encoded, _ := json.Marshal(api.result)
			var view struct {
				Scopes []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
			}
			if err := json.Unmarshal(encoded, &view); err != nil {
				t.Fatal(err)
			}
			if len(view.Scopes) != 1 || view.Scopes[0].ExpressionIncomplete || view.Scopes[0].ItemIndexPresent != (header != `x=Arr`) || view.Scopes[0].ItemIndex != "" {
				t.Fatalf("%s header presence: %s", api.name, encoded)
			}
		}
	}
	for _, api := range mvApplyScopeAPIs(`T | mv-apply x=Arr on (where x in (U | project X))`) {
		assertMvApplyAtomicFailure(t, api.result)
	}
}

func TestMvApplyReferenceScopes(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_mv_apply_scopes.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name, Query string
			Conditions  int
		}
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			for _, api := range mvApplyScopeAPIs(tc.Query) {
				encoded, _ := json.Marshal(api.result)
				var view struct {
					Errors []string
					Scopes []MvApplyPredicateScope `json:"mv_apply_predicate_scopes"`
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) != 0 || len(view.Scopes) != 1 || len(view.Scopes[0].Conditions) != tc.Conditions {
					t.Fatalf("%s: %s", api.name, encoded)
				}
				assertMvApplyLocalConditions(t, view.Scopes[0])
			}
		})
	}
}

func TestMvApplyScopedBooleanOperandOrder(t *testing.T) {
	query := `T | mv-apply x=Arr to typeof(long) on (where x>1 and (x<5 or x!=2))`
	if errors := nativeAsErrors(query); len(errors) != 0 {
		t.Fatal(errors)
	}
	parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
	p, s := parsed.MvApplyPredicateScopes[0], semantic.MvApplyPredicateScopes[0]
	if p.ExpressionIncomplete || s.ExpressionIncomplete || len(p.Conditions) != 3 || len(s.Conditions) != 3 {
		t.Fatalf("missing scoped operands: %+v", p)
	}
	for i, want := range []string{"1", "5", "2"} {
		if p.Conditions[i].Value != want || s.Conditions[i].Value != want {
			t.Fatalf("operand %d changed", i)
		}
	}
	if string(p.Expression.Operator) != "and" || len(p.Expression.Children) != 2 || string(p.Expression.Children[1].Operator) != "or" || len(p.Expression.Children[1].Children) != 2 {
		t.Fatalf("wrong local Boolean structure: %+v", p.Expression)
	}
	if p.Expression.Children[0].ConditionIndex != 0 || p.Expression.Children[1].Children[0].ConditionIndex != 1 || p.Expression.Children[1].Children[1].ConditionIndex != 2 {
		t.Fatal("local indexes reordered")
	}
	if s.Expression.Children[0].Condition.Value != "1" || s.Expression.Children[1].Children[0].Condition.Value != "5" || s.Expression.Children[1].Children[1].Condition.Value != "2" {
		t.Fatal("semantic leaves reordered")
	}
}
