package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A toscalar tabular input has its own filters; they are not predicates on
// the outer stream: https://learn.microsoft.com/en-us/kusto/query/toscalar-function
func TestScalarOwnedFiltersStaySeparate(t *testing.T) {
	for _, stage := range []string{`top 3 by toscalar(U | where Flag == true | count)`, `sort by toscalar(U | where Flag == true | count)`, `extend n=toscalar(U | where Flag == true | count)`, `project n=toscalar(U | where Flag == true | count), User`} {
		t.Run(stage, func(t *testing.T) {
			q := `T | ` + stage + ` | where User == "x"`
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errors, warnings []string, incomplete bool, expression any, fragments int, conditions []Condition) {
				t.Helper()
				if len(errors) > 0 || !incomplete || expression != nil || fragments != 2 || len(conditions) != 2 || conditions[0].Field != "Flag" || conditions[1].Field != "User" || conditions[0].Pipeline == conditions[1].Pipeline || !strings.Contains(strings.Join(warnings, " "), "scalar") {
					t.Fatalf("%s errors=%v warnings=%v incomplete=%v expression=%+v fragments=%d conditions=%+v", api, errors, warnings, incomplete, expression, fragments, conditions)
				}
			}
			var ae, be any
			if a.Expression != nil {
				ae = a.Expression
			}
			if b.Expression != nil {
				be = b.Expression
			}
			check("extract", a.Errors, a.Warnings, a.ExpressionIncomplete, ae, len(a.ExpressionFragments), a.Conditions)
			check("analyze", b.Errors, b.Warnings, b.ExpressionIncomplete, be, len(b.ExpressionFragments), b.Conditions)
			if a.ExpressionFragments[0].Operator != BooleanCondition || a.ExpressionFragments[0].ConditionIndex != 0 || a.ExpressionFragments[1].Operator != BooleanCondition || a.ExpressionFragments[1].ConditionIndex != 1 || b.ExpressionFragments[0].Condition == nil || b.ExpressionFragments[0].Condition.Field != "Flag" || b.ExpressionFragments[1].Condition == nil || b.ExpressionFragments[1].Condition.Field != "User" {
				t.Fatalf("fragment ownership: %+v %+v", a.ExpressionFragments, b.ExpressionFragments)
			}
			raw, e := json.Marshal(a)
			if e != nil {
				t.Fatal(e)
			}
			var aj ParseResult
			if e = json.Unmarshal(raw, &aj); e != nil {
				t.Fatal(e)
			}
			if !aj.ExpressionIncomplete || aj.Expression != nil || len(aj.ExpressionFragments) != 2 {
				t.Fatalf("extract JSON %+v", aj)
			}
			raw, e = json.Marshal(b)
			if e != nil {
				t.Fatal(e)
			}
			var bj SemanticQuery
			if e = json.Unmarshal(raw, &bj); e != nil {
				t.Fatal(e)
			}
			if !bj.ExpressionIncomplete || bj.Expression != nil || len(bj.ExpressionFragments) != 2 {
				t.Fatalf("semantic JSON %+v", bj)
			}
		})
	}
}

func TestScalarOwnedFilterBooleanAndControls(t *testing.T) {
	for _, tc := range []struct {
		q             string
		wantFragments int
		wantOp        BooleanOperator
	}{
		{`T | top 3 by toscalar(U | where Flag==true or Score>1 | count) | where User=="x"`, 2, BooleanOr},
		{`T | top 3 by toscalar(U | where strlen(Flag)>1 | count) | where User=="x"`, 2, BooleanScalar},
		{`T | top 3 by toscalar(U | search "needle" | count) | where User=="x"`, 2, BooleanSearch},
		{`T | top 3 by toscalar(U | where Flag==true | count)`, 1, BooleanCondition},
	} {
		a, b := ExtractConditions(tc.q), AnalyzeQuery(tc.q)
		if len(a.Errors)+len(b.Errors) > 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil || len(a.ExpressionFragments) != tc.wantFragments || len(b.ExpressionFragments) != tc.wantFragments || a.ExpressionFragments[0].Operator != tc.wantOp || b.ExpressionFragments[0].Operator != tc.wantOp {
			t.Fatalf("fragment mismatch %s: %+v %+v", tc.q, a, b)
		}
	}
	for _, q := range []string{`T | top 3 by Score | where User=="x"`, `T | top 3 by toscalar(U | count) | where User=="x"`, `T | where X > toscalar(U | where Flag==true | count)`, `T | extend X="toscalar(U | where Flag==true)" | where User=="x"`, `let n=toscalar(U | where Flag==true | count); T | top 3 by n | where User=="x"`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.ExpressionIncomplete || b.ExpressionIncomplete || a.Expression == nil || b.Expression == nil {
			t.Fatalf("control %s: %+v %+v", q, a, b)
		}
	}
}

func TestScalarOwnedFilterJoinAndUnion(t *testing.T) {
	join := `T | join (V | top 3 by toscalar(U | where Flag==true | count) | where User=="x") on Key | where X==1`
	a, b := ExtractConditions(join), AnalyzeQuery(join)
	if len(a.Errors)+len(b.Errors) > 0 || a.ExpressionIncomplete || b.ExpressionIncomplete || len(a.Joins) != 1 || a.Joins[0].Subsearch == nil || len(b.Joins) != 1 || b.Joins[0].Subquery == nil || !a.Joins[0].Subsearch.ExpressionIncomplete || !b.Joins[0].Subquery.ExpressionIncomplete || a.Joins[0].Subsearch.Expression != nil || b.Joins[0].Subquery.Expression != nil || len(a.Joins[0].Subsearch.ExpressionFragments) != 2 || len(b.Joins[0].Subquery.ExpressionFragments) != 2 {
		t.Fatalf("join scalar scope %+v %+v", a, b)
	}
	union := `T | union (V | top 3 by toscalar(U | where Flag==true | count) | where User=="x") | where X==1`
	a, b = ExtractConditions(union), AnalyzeQuery(union)
	if len(a.Errors)+len(b.Errors) > 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil || len(a.ExpressionFragments) != 3 || len(b.ExpressionFragments) != 3 || !strings.Contains(strings.Join(a.Warnings, " "), "scalar") || !strings.Contains(strings.Join(b.Warnings, " "), "scalar") {
		t.Fatalf("union scalar scope %+v %+v", a, b)
	}
}

func TestScalarOwnedFilterLimits(t *testing.T) {
	q := `T | top 3 by toscalar(U | where Flag==true | count) | where User=="x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
		t.Fatalf("partial cancellation %+v %+v", a, b)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxOutputItems = 0 }} {
		l := defaultParseLimits()
		configure(&l)
		a, b := extractConditionsContext(context.Background(), q, l), analyzeQueryContext(context.Background(), q, l)
		if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
			t.Fatalf("partial budget failure %+v %+v", a, b)
		}
	}
}
