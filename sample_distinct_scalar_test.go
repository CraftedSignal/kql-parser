package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// NumberOfValues can be a numeric scalar expression:
// https://learn.microsoft.com/en-us/kusto/query/sample-distinct-operator
func TestSampleDistinctScalarOwnsFilters(t *testing.T) {
	stage := `sample-distinct toscalar(U | where Flag==true | count) of ['A Name']`
	q := `T | ` + stage + ` | where ['A Name']=="x"`
	if got := NormalizeQueryForDebug(q); got != q {
		t.Fatalf("normalization damaged sample-distinct: %q", got)
	}
	a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
	if len(a.Errors)+len(b.Errors) > 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil || len(a.Conditions) != 2 || len(b.Conditions) != 2 || len(a.ExpressionFragments) != 2 || len(b.ExpressionFragments) != 2 {
		t.Fatalf("scalar scope lost: %+v / %+v", a, b)
	}
	checkOwners := func(name string, conditions []Condition) {
		t.Helper()
		foundOuter, foundScalar := false, false
		for _, c := range conditions {
			if c.Field == "A Name" && c.Pipeline == 0 {
				foundOuter = true
			}
			if c.Field == "Flag" && c.Pipeline != 0 {
				foundScalar = true
			}
		}
		if !foundOuter || !foundScalar {
			t.Fatalf("%s: wrong filter owners: %+v", name, conditions)
		}
	}
	checkOwners("extract", a.Conditions)
	checkOwners("analyze", b.Conditions)
	if a.Dataflow == nil || a.Dataflow.Complete {
		t.Fatalf("lost opaque dataflow: %+v", a)
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var aj ParseResult
	if err = json.Unmarshal(raw, &aj); err != nil {
		t.Fatal(err)
	}
	checkOwners("extract JSON", aj.Conditions)
	raw, err = json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var bj SemanticQuery
	if err = json.Unmarshal(raw, &bj); err != nil {
		t.Fatal(err)
	}
	checkOwners("analyze JSON", bj.Conditions)
	var found bool
	for _, stageInfo := range a.Dataflow.Stages {
		if stageInfo.Command == "sample-distinct" && stageInfo.Source == stage && stageInfo.Effect == "opaque" {
			found = true
		}
	}
	if !found {
		t.Fatalf("authored sample stage missing: %+v", a.Dataflow)
	}
}

func TestSampleDistinctScalarNormalizationBoundaries(t *testing.T) {
	for _, q := range []string{`T | sample-distinct toscalar(U | count) of Name`, `T | sample-distinct (5 + toscalar(U | count)) of Name`, `T | sample toscalar(U | count)`, `T | extend x="sample-distinct toscalar(U | count) of Name" | where x=="v"`, "T | sample-distinct toscalar(U // distinct foo(x)\n | count) of Name"} {
		got := NormalizeQueryForDebug(q)
		if !strings.Contains(got, "toscalar(U") {
			t.Errorf("damaged scalar text: %q -> %q", q, got)
		}
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 {
			t.Errorf("%q errors %v %v", q, a.Errors, b.Errors)
		}
	}
	for _, q := range []string{`T | extend mydistinct = tostring(X) | where mydistinct == "ok"`, `T | extend my_distinct = tostring(X) | where my_distinct == "ok"`} {
		got := NormalizeQueryForDebug(q)
		if !strings.Contains(got, `= tostring(X)`) {
			t.Fatalf("identifier suffix rewritten: %q", got)
		}
	}
	got := NormalizeQueryForDebug(`T | distinct tostring(Name)`)
	if !strings.Contains(got, `distinct tostring(Name)`) {
		t.Fatalf("ordinary distinct normalization changed: %q", got)
	}
}

func TestSampleDistinctScalarNestedAndMalformed(t *testing.T) {
	for _, q := range []string{
		`T | join (V | sample-distinct toscalar(U | where Flag==true | count) of Name | where Name=="x") on Name | where X==1`,
		`T | union (V | sample-distinct toscalar(U | where Flag==true | count) of Name | where Name=="x") | where X==1`,
	} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v / %+v", q, a, b)
		}
		if strings.Contains(q, "| join") {
			if len(a.Joins) != 1 || a.Joins[0].Subsearch == nil || len(b.Joins) != 1 || b.Joins[0].Subquery == nil {
				t.Fatalf("missing child %+v %+v", a, b)
			}
			x, y := a.Joins[0].Subsearch, b.Joins[0].Subquery
			if !x.ExpressionIncomplete || !y.ExpressionIncomplete || x.Expression != nil || y.Expression != nil || len(x.ExpressionFragments) != 2 || len(y.ExpressionFragments) != 2 {
				t.Fatalf("lost scalar child scope %+v %+v", x, y)
			}
		} else if !a.ExpressionIncomplete || !b.ExpressionIncomplete {
			t.Fatalf("lost union scope %+v %+v", a, b)
		}
	}
	for _, q := range []string{`T | sample-distinct toscalar(U | where Flag==true | count of Name`, `T | sample-distinct toscalar(U | where Flag==true | count) of`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 && !a.ExpressionIncomplete || len(b.Errors) == 0 && !b.ExpressionIncomplete {
			t.Fatalf("malformed falsely complete %s %+v %+v", q, a, b)
		}
	}
}

func TestSampleDistinctScalarLimits(t *testing.T) {
	q := `T | sample-distinct toscalar(U | where Flag==true | count) of ['A Name'] | where ['A Name']=="x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
		t.Fatalf("cancel %+v %+v", a, b)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxOutputItems = 0 }} {
		l := defaultParseLimits()
		configure(&l)
		a, b := extractConditionsContext(context.Background(), q, l), analyzeQueryContext(context.Background(), q, l)
		if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
			t.Fatalf("budget %+v %+v", a, b)
		}
	}
}
