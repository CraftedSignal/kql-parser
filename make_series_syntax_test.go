package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft specifies leading parameters and independent optional axis bounds:
// https://learn.microsoft.com/en-us/kusto/query/make-series-operator
func TestMakeSeriesDocumentedSyntax(t *testing.T) {
	for _, stage := range []string{
		`make-series kind=nonempty count() on ts step 1h`,
		`make-series count() on ts from ago(1d) step 1h`,
		`make-series count() on ts to now() step 1h`,
		`make-series kind=nonempty N=count() default=0 on ts from ago(1d) to now() step 1h by K`,
		`make-series hint.shufflekey=K kind=nonempty count() on ts step 1h by K`,
		`make-series count() on ts in range(ago(1d), now(), 1h) by K`,
		`make-series count() on ts step 1h`,
		`make-series kind=count() on ts step 1h`,
		`make-series count() on from step 1h by kind`,
		`make-series count() on ts from from to to step 1`,
		`make-series count() on ts from 0 to 10 step 1`,
		"make-series kind /* option trivia */ = nonempty count() on ts\nfrom ago(1d)\nto now()\nstep 1h",
	} {
		t.Run(stage, func(t *testing.T) {
			q := `T | where A==1 | ` + stage + ` | where B==2`
			if strings.Contains(stage, "from from to to step") || strings.Contains(stage, "kind=count()") {
				if diagnostics := Validate(q); len(diagnostics) == 0 || !strings.Contains(strings.Join(diagnostics, " "), "reserved keyword") {
					t.Fatalf("reserved name not diagnosed: %v", diagnostics)
				}
			} else {
				assertReferenceCommentValidation(t, q, strings.Contains(stage, "/* option trivia */"))
			}
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errs []string, incomplete bool, flow *QueryDataflow, c []Condition, aggregations []Aggregation) {
				t.Helper()
				if len(errs) > 0 || incomplete || flow == nil || flow.Complete || len(flow.Stages) != 3 || len(c) != 2 || len(aggregations) != 0 {
					t.Fatalf("%s errors=%v incomplete=%v flow=%+v conditions=%+v aggs=%+v", api, errs, incomplete, flow, c, aggregations)
				}
				if flow.Stages[1].Source != stage || flow.Stages[1].Command != "make-series" || flow.Stages[1].Effect != "opaque" || c[1].Field != "B" || c[1].StageID != flow.Stages[2].ID || c[1].FieldBinding == nil || c[1].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s source/ownership %+v %+v", api, flow.Stages, c)
				}
			}
			check("extract", a.Errors, a.ExpressionIncomplete, a.Dataflow, a.Conditions, a.Aggregations)
			check("analyze", b.Errors, b.ExpressionIncomplete, b.Dataflow, b.Conditions, b.Aggregations)
			if a.Expression == nil || b.Expression == nil {
				t.Fatal("row predicates lost")
			}
			baseline := `T | where A==1 | make-series count() on ts step 1h | where B==2`
			if !reflect.DeepEqual(a.Expression, ExtractConditions(baseline).Expression) || !reflect.DeepEqual(b.Expression, AnalyzeQuery(baseline).Expression) {
				t.Fatal("series options/bounds changed the row expression")
			}

			raw, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var aj ParseResult
			if err = json.Unmarshal(raw, &aj); err != nil {
				t.Fatal(err)
			}
			check("extract JSON", aj.Errors, aj.ExpressionIncomplete, aj.Dataflow, aj.Conditions, aj.Aggregations)
			raw, err = json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			var bj SemanticQuery
			if err = json.Unmarshal(raw, &bj); err != nil {
				t.Fatal(err)
			}
			check("analyze JSON", bj.Errors, bj.ExpressionIncomplete, bj.Dataflow, bj.Conditions, bj.Aggregations)
		})
	}
}

func TestMakeSeriesSyntaxNestedAndMalformed(t *testing.T) {
	for _, q := range []string{
		`T | union (U | make-series kind=nonempty count() on ts to now() step 1h | where B==2) | where A==1`,
		`T | join (U | make-series count() on ts from ago(1d) step 1h | project K) on K | where A==1`,
	} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v %+v", q, a, b)
		}
	}
	// Let-source resolution is unchanged: syntax support does not add a new
	// lineage model for the bound pipeline.
	letQuery := `let Q=U | make-series kind=nonempty count() on ts to now() step 1h; Q | where A==1`
	baseQuery := `let Q=U | make-series count() on ts step 1h; Q | where A==1`
	la, lb := ExtractConditions(letQuery), AnalyzeQuery(letQuery)
	ba, bb := ExtractConditions(baseQuery), AnalyzeQuery(baseQuery)
	if len(la.Errors)+len(lb.Errors) > 0 || !reflect.DeepEqual(la.Dataflow, ba.Dataflow) || !reflect.DeepEqual(lb.Dataflow, bb.Dataflow) || !reflect.DeepEqual(la.Conditions, ba.Conditions) || !reflect.DeepEqual(lb.Conditions, bb.Conditions) {
		t.Fatalf("let behavior changed: %+v %+v", la, lb)
	}
	for _, stage := range []string{
		`make-series kind=empty count() on ts step 1h`,
		`make-series kind=nonempty on ts step 1h`,
		`make-series kind=NonEmpty count() on ts step 1h`,
		`make-series kind="nonempty" count() on ts step 1h`,
		`make-series kind=nonempty kind=nonempty count() on ts step 1h`,
		`make-series kind= on ts step 1h`,
		`make-series count() on ts to now() from ago(1d) step 1h`,
		`make-series count() on ts from step 1h`,
		`make-series count() on ts to step 1h`,
		`make-series count() on ts step 1h kind=nonempty`,
	} {
		q := `T | ` + stage + ` | where A==1`
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 || len(b.Errors) == 0 {
			t.Fatalf("invalid accepted %s: %+v %+v", stage, a, b)
		}
	}
	for _, q := range []string{`T | where Message=="make-series kind=empty on ts to x"`, `T | where kind=="nonempty" // make-series kind=empty
| where A==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || !a.Dataflow.Complete || !b.Dataflow.Complete {
			t.Fatalf("decoy %+v %+v", a, b)
		}
	}
}

func TestMakeSeriesSyntaxLimits(t *testing.T) {
	q := `T | make-series kind=nonempty count() on ts from ago(1d) to now() step 1h | where A==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions)+len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
		t.Fatal("cancellation not atomic")
	}
	for _, set := range []func(*parseLimits){func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxOutputItems = 0 }} {
		l := defaultParseLimits()
		set(&l)
		a, b := extractConditionsContext(context.Background(), q, l), analyzeQueryContext(context.Background(), q, l)
		if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions)+len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
			t.Fatal("limit not atomic")
		}
	}
}

// Existing public rule accessors keep their signatures.
var _ func(*MakeSeriesOperatorContext) IMakeSeriesParamsContext = (*MakeSeriesOperatorContext).MakeSeriesParams
var _ func(*MakeSeriesOperatorContext) IMakeSeriesOnClauseContext = (*MakeSeriesOperatorContext).MakeSeriesOnClause
var _ func(*MakeSeriesOnClauseContext) []IExpressionContext = (*MakeSeriesOnClauseContext).AllExpression

func TestMakeSeriesSyntaxGeneratedAccessors(t *testing.T) {
	for _, tc := range []struct {
		query           string
		from, to, param bool
	}{
		{`make-series kind=nonempty count() on ts step 1h`, false, false, true},
		{`make-series count() on ts from ago(1d) step 1h`, true, false, false},
		{`make-series count() on ts to now() step 1h`, false, true, false},
		{`make-series kind=count() on ts from 0 to 10 step 1`, true, true, false},
	} {
		p := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(tc.query)), antlr.TokenDefaultChannel))
		c := p.MakeSeriesOperator()
		axis := c.MakeSeriesOnClause()
		if p.GetTokenStream().LA(1) != antlr.TokenEOF || axis == nil || (axis.FROM() != nil) != tc.from || (axis.TO() != nil) != tc.to || (c.MakeSeriesParams() != nil) != tc.param || c.MakeSeriesItemList() == nil {
			t.Fatalf("accessors %s", tc.query)
		}
	}
}
