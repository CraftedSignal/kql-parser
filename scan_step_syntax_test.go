package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft documents semicolon steps with optional comma-separated assignments:
// https://learn.microsoft.com/en-us/kusto/query/scan-operator
func TestScanDocumentedSteps(t *testing.T) {
	for _, stage := range []string{
		`scan with (step s: B==2;)`,
		`scan with (step s: true;)`,
		`scan with (step s: not(B==2 or C==3);)`,
		`scan declare (flag:bool=false) with (step s:true => flag=B==2 or C==3;)`,
		`scan with (step s1: EventName=="Start"; step s2: EventName=="Stop" and Timestamp-s1.Timestamp<5m;)`,
		`scan declare(label:string="μ") with(step s:true => label="step t:X==1;";)`,
		`scan with (step s:true; /* trailing step comment */)`,
		`scan with_match_id=MatchId with (step s output=all: B==2;)`,
		`scan with (step s output=last: B==2;)`,
		`scan with (step s1 output=none: B==2; step s2: C==3;)`,
		`scan declare (n:long=0) with (step s: true => n=n+1;)`,
		`scan declare (n:long=0, label:string="") with (step s1:B==2 => n=n+1,label="start"; step s2:C==s1.n => label="end";)`,
		"scan with (step s /* condition */ : B==2;\nstep t: C==3;)",
	} {
		t.Run(stage, func(t *testing.T) {
			q := `T | where A==1 | ` + stage + ` | where D==4`
			assertReferenceCommentValidation(t, q, strings.Contains(stage, "/* trailing step comment */") || strings.Contains(stage, "/* condition */"))
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errs []string, incomplete bool, flow *QueryDataflow, c []Condition) {
				t.Helper()
				if len(errs) > 0 || incomplete || flow == nil || flow.Complete || len(flow.Stages) != 3 || len(c) != 2 {
					t.Fatalf("%s errors=%v incomplete=%v flow=%+v c=%+v", api, errs, incomplete, flow, c)
				}
				if flow.Stages[1].Source != stage || flow.Stages[1].Command != "scan" || flow.Stages[1].Effect != "opaque" || c[0].Field != "A" || c[1].Field != "D" || c[1].StageID != flow.Stages[2].ID || c[1].FieldBinding == nil || c[1].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s ownership: %+v %+v", api, flow.Stages, c)
				}
			}
			check("extract", a.Errors, a.ExpressionIncomplete, a.Dataflow, a.Conditions)
			check("analyze", b.Errors, b.ExpressionIncomplete, b.Dataflow, b.Conditions)
			base := `T | where A==1 | scan with (step s: true => { n=1; }) | where D==4`
			if a.Expression == nil || b.Expression == nil || !reflect.DeepEqual(a.Expression, ExtractConditions(base).Expression) || !reflect.DeepEqual(b.Expression, AnalyzeQuery(base).Expression) {
				t.Fatal("step predicates were combined with row predicates")
			}
			if len(a.ComputedFields)+len(b.ComputedFields) > 0 || len(a.Aggregations)+len(b.Aggregations) > 0 {
				t.Fatal("invented scan outputs")
			}
			raw, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var aj ParseResult
			if err = json.Unmarshal(raw, &aj); err != nil {
				t.Fatal(err)
			}
			check("extract JSON", aj.Errors, aj.ExpressionIncomplete, aj.Dataflow, aj.Conditions)
			raw, err = json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			var bj SemanticQuery
			if err = json.Unmarshal(raw, &bj); err != nil {
				t.Fatal(err)
			}
			check("analyze JSON", bj.Errors, bj.ExpressionIncomplete, bj.Dataflow, bj.Conditions)
		})
	}
}

func TestScanStepNestedAndMalformed(t *testing.T) {
	for _, q := range []string{
		`T | union (U | scan with (step s: B==2;) | where D==4) | where A==1`,
		`T | join (U | scan with (step s: B==2;) | where D==4 | project K) on K | where A==1`,
	} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v %+v", q, a, b)
		}
		for _, conditions := range [][]Condition{a.Conditions, b.Conditions} {
			for _, c := range conditions {
				if c.Field == "B" {
					t.Fatal("step predicate escaped its owner")
				}
			}
		}
		if len(a.Joins) > 0 {
			if a.Joins[0].Subsearch == nil || b.Joins[0].Subquery == nil || len(a.Joins[0].Subsearch.Conditions) != 1 || len(b.Joins[0].Subquery.Conditions) != 1 || a.Joins[0].Subsearch.Conditions[0].Field != "D" {
				t.Fatal("scan child ownership lost")
			}
		}

	}
	for _, stage := range []string{
		`scan with (step s: B==2)`,
		`scan with (step s: B==2, step t:C==3;)`,
		`scan with (step s: true => n=1)`,
		`scan with (step s: true => n=1;,m=2;)`,
		`scan with (step s: true => ;)`,
		`scan with (step s output=invalid: true;)`,
		`scan with (step s output="all": true;)`,
		`scan with (step s output=last: ;)`,
		`scan with ()`,
		`scan with (step s: true; step t: false)`,
	} {
		q := `T | ` + stage + ` | where D==4`
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 || len(b.Errors) == 0 {
			t.Fatalf("malformed accepted %s: %+v %+v", stage, a, b)
		}
	}
	for _, q := range []string{`T | where Message=="scan with (step s: B==2;)"`, `T | where ['scan']==1 // step s: B==2;
| where A==1`, `T | scan with (step s:true => { n=1; }) | where D==4`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 {
			t.Fatalf("existing control %s: %+v %+v", q, a, b)
		}
	}
}

func TestScanStepLimits(t *testing.T) {
	q := `T | scan declare(n:long=0) with(step s:true => n=n+1;) | where A==1`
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

// Prior getters stay source-compatible, including the legacy brace extension.
var _ func(*ScanStepContext) IExpressionContext = (*ScanStepContext).Expression
var _ func(*ScanStepContext) antlr.TerminalNode = (*ScanStepContext).ARROW
var _ func(*ScanStepContext) antlr.TerminalNode = (*ScanStepContext).LBRACE
var _ func(*ScanStepContext) antlr.TerminalNode = (*ScanStepContext).RBRACE
var _ func(*ScanStepContext) []IScanActionContext = (*ScanStepContext).AllScanAction
var _ func(*ScanActionContext) antlr.TerminalNode = (*ScanActionContext).SEMICOLON

func TestScanStepGeneratedAccessors(t *testing.T) {
	p := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(`scan with (step s output=last:true => n=1,label="x"; step t:false;)`)), antlr.TokenDefaultChannel))
	c := p.ScanOperator()
	steps := c.ScanStepList().AllScanStep()
	if p.GetTokenStream().LA(1) != antlr.TokenEOF || len(steps) != 2 || steps[0].ScanStepAssignments() == nil || len(steps[0].ScanStepAssignments().AllExpression()) != 2 || steps[0].LAST() == nil || steps[0].ARROW() == nil || steps[0].Expression() == nil || steps[0].LBRACE() != nil || steps[1].ARROW() != nil {
		t.Fatalf("documented accessor mismatch: %v", steps)
	}
}

func TestScanKeepsOuterBooleanConnectors(t *testing.T) {
	baseline := `T | where (A==1 or Z==9) and Q==7 | scan with (step s:true => { n=1; }) | where D==4`
	a0, b0 := ExtractConditions(baseline), AnalyzeQuery(baseline)
	for _, stage := range []string{`scan with(step s:not(B==2 or C==3);)`, `scan with(step s:true => flag=B==2 or C==3;)`, `scan with(step s:true => { flag=B==2 or C==3; })`} {
		q := `T | where (A==1 or Z==9) and Q==7 | ` + stage + ` | where D==4`
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || !reflect.DeepEqual(a.Conditions, a0.Conditions) || !reflect.DeepEqual(b.Conditions, b0.Conditions) || !reflect.DeepEqual(a.Expression, a0.Expression) || !reflect.DeepEqual(b.Expression, b0.Expression) {
			t.Fatalf("outer Boolean changed: %+v %+v", a, b)
		}
	}
}

func TestNonFilterBooleanKeepsNextFlatConnector(t *testing.T) {
	q := `T | where A==1 | extend X=(B==1 or C==2) | where D==1`
	a, b := ExtractConditions(q), AnalyzeQuery(q)
	if len(a.Errors)+len(b.Errors) > 0 || len(a.Conditions) != 2 || len(b.Conditions) != 2 || a.Expression == nil || b.Expression == nil {
		t.Fatalf("unexpected result: %+v %+v", a, b)
	}
	for _, conditions := range [][]Condition{a.Conditions, b.Conditions} {
		if conditions[0].Field != "A" || conditions[1].Field != "D" || conditions[1].LogicalOp != "AND" {
			t.Fatalf("non-filter OR leaked into next condition: %+v", conditions)
		}
	}
	if a.Expression.Operator != BooleanAnd || b.Expression.Operator != BooleanAnd {
		t.Fatal("authoritative tree lost AND")
	}
}
