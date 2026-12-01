package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// top-hitters returns approximate grouped counts or sums, not input rows:
// https://learn.microsoft.com/en-us/kusto/query/top-hitters-operator
func TestTopHittersDocumentedForms(t *testing.T) {
	for _, stage := range []string{`top-hitters 5 of Name`, `top-hitters 5 of Name by Score`, `top-hitters 5 of tolower(Name) by Score * 2`, `top-hitters 2.5 of ['event name']`, `top-hitters 5 of strcat(Name, ",", Other) by Score`, `top-hitters 5 of ['値']`} {
		t.Run(stage, func(t *testing.T) {
			q := `T | ` + stage + ` | where Name == "x"`
			if e := Validate(q); len(e) > 0 {
				t.Fatalf("validation: %v", e)
			}
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errors []string, incomplete bool, flow *QueryDataflow, conditions []Condition) {
				t.Helper()
				if len(errors) > 0 || incomplete || flow == nil || flow.Complete || len(flow.Stages) != 2 || len(conditions) != 1 {
					t.Fatalf("%s errors=%v incomplete=%v flow=%+v conditions=%+v", api, errors, incomplete, flow, conditions)
				}
				if flow.Stages[0].Source != stage || flow.Stages[0].Command != "top-hitters" || flow.Stages[0].Effect != "opaque" || conditions[0].StageID != flow.Stages[1].ID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s stage/scope %+v %+v", api, flow.Stages, conditions)
				}
			}
			check("extract", a.Errors, a.ExpressionIncomplete, a.Dataflow, a.Conditions)
			check("analyze", b.Errors, b.ExpressionIncomplete, b.Dataflow, b.Conditions)
			raw, e := json.Marshal(a)
			if e != nil {
				t.Fatal(e)
			}
			var aj ParseResult
			if e = json.Unmarshal(raw, &aj); e != nil {
				t.Fatal(e)
			}
			check("extract JSON", aj.Errors, aj.ExpressionIncomplete, aj.Dataflow, aj.Conditions)
			raw, e = json.Marshal(b)
			if e != nil {
				t.Fatal(e)
			}
			var bj SemanticQuery
			if e = json.Unmarshal(raw, &bj); e != nil {
				t.Fatal(e)
			}
			check("analyze JSON", bj.Errors, bj.ExpressionIncomplete, bj.Dataflow, bj.Conditions)
		})
	}
}

func TestTopHittersNestedAndControls(t *testing.T) {
	for _, q := range []string{`T | union (U | top-hitters 5 of Name | where Name=="x") | where X==1`, `T | join (U | top-hitters 5 of Name by Score | where Name=="x") on Key | where X==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) != 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v / %+v", q, a, b)
		}
		raw, _ := json.Marshal(a)
		if !strings.Contains(string(raw), "top-hitters 5 of Name") {
			t.Fatalf("lost nested source: %s", raw)
		}
		if strings.Contains(q, "| union") {
			if !a.ExpressionIncomplete || !b.ExpressionIncomplete || len(a.ExpressionFragments) == 0 || len(b.ExpressionFragments) == 0 {
				t.Fatalf("union flattened %+v %+v", a, b)
			}
		} else {
			if len(a.Joins) != 1 || a.Joins[0].Subsearch == nil || len(b.Joins) != 1 || b.Joins[0].Subquery == nil {
				t.Fatalf("child missing %+v %+v", a, b)
			}
			c, d := a.Joins[0].Subsearch, b.Joins[0].Subquery
			if c.Dataflow == nil || d.Dataflow == nil || c.Dataflow.Complete || d.Dataflow.Complete || len(c.Dataflow.Stages) != 2 || c.Dataflow.Stages[0].Command != "top-hitters" || c.Dataflow.Stages[0].Effect != "opaque" || len(c.Conditions) != 1 || c.Conditions[0].StageID != c.Dataflow.Stages[1].ID {
				t.Fatalf("child stage mismatch %+v %+v", c, d)
			}
		}
	}
	for _, q := range []string{`T | top-hitters 5 | where X==1`, `T | top-hitters 5 of | where X==1`, `T | top-hitters 5 of Name by | where X==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 || len(b.Errors) == 0 {
			t.Fatalf("malformed accepted %s %+v %+v", q, a, b)
		}
	}
	q := `T | top-hitters 5 of Name by toscalar(U | where Flag==true | count) | where Name=="x"`
	a, b := ExtractConditions(q), AnalyzeQuery(q)
	if len(a.Errors)+len(b.Errors) > 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil || len(a.ExpressionFragments) != 2 || len(b.ExpressionFragments) != 2 {
		t.Fatalf("scalar scope lost %+v %+v", a, b)
	}
}

func TestTopHittersLimits(t *testing.T) {
	q := `T | top-hitters 5 of Name by Score | where Name=="x"`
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

// Existing top operator accessors retain their signatures.
var _ func(*TopOperatorContext) IExpressionContext = (*TopOperatorContext).Expression
var _ func(*TopOperatorContext) ISortListContext = (*TopOperatorContext).SortList
