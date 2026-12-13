package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchInlineUnionSourceRoles(t *testing.T) {
	for _, q := range []string{`search x in ((union * | where y == 1))`, `search x in ((union A*, database("d").B* | where y == 1))`, `search x in ((union ['Table Name'] | where y * 100 > 1))`} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if len(r.Errors) > 0 || r.Expression == nil || r.Expression.Operator != BooleanSearch {
				t.Fatalf("%#v", r)
			}
		})
	}
}

func TestSearchInlineUnionFiniteControls(t *testing.T) {
	valid := []struct{ query, scope string }{
		{`search x == 1 and y in ((union * | where z == 2 | project y)) | summarize n=count() by x`, "database"},
		{`T | search x == 1 and y in ((union A*,B | where z == 2 | project y))`, "input"},
		{`search "union * | where fake == 9" and x == 1`, "database"},
		{`search score *100 > 90 and y in ((union * | project y))`, "database"},
		{`search x in ((union * | where z == 2)) and x in ((union * | where z == 3))`, "database"},
		{`search x in ((union * /* long Unicode é */ | where z == 2))`, "database"},
		{`search x in ((union cluster("c").database("d").A*, ['Table Name'] | project x))`, "database"},
		{`search x in ((union ['union'] | project x))`, "database"},
	}
	for _, c := range valid {
		t.Run(c.query, func(t *testing.T) {
			ctx := context.Background()
			for name, result := range map[string]any{"extract": ExtractConditions(c.query), "extract-context": ExtractConditionsContext(ctx, c.query), "extract-declarations": ExtractConditionsWithDeclarations(c.query), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, c.query), "semantic": AnalyzeQuery(c.query), "semantic-context": AnalyzeQueryContext(ctx, c.query), "semantic-declarations": AnalyzeQueryWithDeclarations(c.query), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, c.query)} {
				b, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Errors     []string             `json:"errors"`
					Incomplete bool                 `json:"expression_incomplete"`
					Expression *ConditionExpression `json:"expression"`
					Conditions []Condition          `json:"conditions"`
				}
				if err = json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				leaves := searchLeaves(got.Expression)
				if len(got.Errors) > 0 || got.Incomplete || len(leaves) != 1 || leaves[0].Scope != c.scope || len(got.Conditions) != 0 {
					t.Fatalf("%s: %s", name, b)
				}
			}
		})
	}
	for _, q := range []string{`search x in ((union * | where z == ))`, `search x in ((union | project x))`, `search in (T) x in ((union * | search kind=bad "x"))`, `search x in ((union unsupported("x").A* | project x))`, `search x in ((union A * | project x))`} {
		t.Run(q, func(t *testing.T) { assertSearchFailureOnly(t, q) })
	}
	r := ExtractConditions(`T | where union * 100 > 90`)
	if len(r.Errors) > 0 || r.Expression == nil {
		t.Fatalf("scalar union: %#v", r)
	}
}

func TestSearchInlineUnionCommentBudget(t *testing.T) {
	for _, source := range []string{"U", "union *"} {
		q := `search x in ((` + source + ` /*` + strings.Repeat("x", 35000) + `*/ | where z == 2))`
		r := ExtractConditions(q)
		if len(r.Errors) != 1 || r.Errors[0] != "parser limit exceeded: work budget" || r.Expression != nil {
			t.Fatalf("%s: %#v", source, r)
		}
	}
}

func TestSearchInlineUnionOuterWhereOwnership(t *testing.T) {
	q := `T | where before == 1 | search x in ((union (A | where inner == 2), B | where child == 3)) | where after == 4`
	r := ExtractConditions(q)
	leaves := searchLeaves(r.Expression)
	if len(r.Errors) != 0 || r.ExpressionIncomplete || len(leaves) != 1 || len(r.Conditions) != 2 || r.Conditions[0].Field != "before" || r.Conditions[1].Field != "after" || leaves[0].Scope != "input" {
		t.Fatalf("ownership: %#v", r)
	}
}
