package kql

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Frozen before product: missing operand proof, lost source/order, wrong actual
// owner, partial publication or row hints must fail real public/JSON results.
const arithmeticSeriesInput = "datatable(Ts:datetime, Price:real, Units:real, G:string)[]"
const arithmeticSeriesSeed = "datatable(Ts:datetime, Price:real, Units:real)[] | make-series Total=sum(Price * Units) on Ts step 1h | project Total"
const arithmeticSeriesConstantSeed = "T | make-series Total=sum(-(1.25m + 0x2) / +1L % 2) on Ts step 1h | where Total == 1"
const arithmeticSeriesRealConstantSeed = "T | make-series Total=sum(-(1.25 + 0x2) / +1L % 2) on Ts step 1h | where Total == 1"

type arithmeticSeriesCase struct {
	query, source    string
	outputs          []makeSeriesExpectedOutput
	foreign, project bool
}

func arithmeticSeriesCheck(t *testing.T, tc arithmeticSeriesCase) {
	t.Helper()
	countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
		owner := o.root
		if tc.foreign {
			if o.body == nil {
				t.Fatal("missing arithmetic callee owner")
			}
			owner = *o.body
		}
		stage := extremaRepresented(t, owner, tc.source, tc.outputs, false)
		prior := ""
		for _, s := range owner.flow.Stages {
			if s.ID == stage.ID {
				break
			}
			if s.Pipeline == stage.Pipeline {
				prior = s.OutputScopeID
			}
		}
		if prior != "" && stage.Inputs[0].ScopeID != prior {
			t.Fatal("arithmetic bypassed actual preceding input")
		}
		if tc.project {
			found := false
			for _, s := range owner.flow.Stages {
				if s.Source != "project Total" {
					continue
				}
				if s.Effect != "project" || len(s.Inputs) != 1 || s.Inputs[0].ScopeID != stage.OutputScopeID || len(s.BindingIDs) != 1 {
					t.Fatal("project Total owner changed")
				}
				for _, b := range owner.flow.Bindings {
					if b.ID == s.BindingIDs[0] {
						found = b.Field == "Total" && b.Expression == "Total" && b.InputScopeID == stage.OutputScopeID && b.Kind == "passthrough"
					}
				}
			}
			if !found {
				t.Fatal("missing projected Total")
			}
		}
		if strings.Contains(tc.query, "| where Total == 1") {
			if len(o.root.conditions) != 1 {
				t.Fatal("lost arithmetic output predicate")
			}
			c := o.root.conditions[0]
			path := ""
			if tc.foreign {
				path = "/binding_graph/invocations/0/body"
			}
			if c.Field != "Total" || c.Value != "1" || !c.IsComputed || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != stage.BindingIDs[len(tc.outputs)-2] || c.FieldBinding.BindingQueryPath != path {
				t.Fatalf("derived arithmetic predicate owner: %+v", c)
			}
		}
	})
}

func TestMakeSeriesArithmeticFinitePublicAndJSON(t *testing.T) {
	for _, fn := range []string{"sum", "min", "max", "avg", "dcount", "stdev", "variance", "variancep"} {
		for _, expr := range []string{"Price + Units", "Price - Units", "Price * Units", "Price / Units", "Price % Units", "1", "1L", "1.25", "0x2", "1.25m"} {
			t.Run(fn+"/"+expr, func(t *testing.T) {
				source := "make-series Total=" + fn + "(" + expr + ") on Ts step 1h"
				// Retained V1 ID/query: m denotes minutes, not numeric decimal.
				if expr == "1.25m" {
					countifSeriesEach(t, arithmeticSeriesInput+" | "+source+" | where Total == 1", func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, false) })
					return
				}
				arithmeticSeriesCheck(t, arithmeticSeriesCase{query: arithmeticSeriesInput + " | " + source + " | where Total == 1", source: source, outputs: []makeSeriesExpectedOutput{{"Total", fn + "(" + expr + ")"}, {"Ts", "Ts"}}})
			})
		}
	}
}

func TestMakeSeriesArithmeticSourceAndOwnership(t *testing.T) {
	for i, tc := range []arithmeticSeriesCase{
		{query: arithmeticSeriesSeed, source: "make-series Total=sum(Price * Units) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(Price * Units)"}, {"Ts", "Ts"}}, project: true},
		{query: arithmeticSeriesConstantSeed, source: "make-series Total=sum(-(1.25m + 0x2) / +1L % 2) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(-(1.25m + 0x2) / +1L % 2)"}, {"Ts", "Ts"}}},
		{query: "T | make-series Total=sum((V)) on Ts step 1h | where Total == 1", source: "make-series Total=sum((V)) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum((V))"}, {"Ts", "Ts"}}},
		{query: "let Price=1; " + arithmeticSeriesInput + " | make-series Total=sum(-(+Price) + Price * Units - 1 / 2 % 3) on Ts step 1h | where Total == 1", source: "make-series Total=sum(-(+Price) + Price * Units - 1 / 2 % 3) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(-(+Price) + Price * Units - 1 / 2 % 3)"}, {"Ts", "Ts"}}},
		{query: arithmeticSeriesInput + " | project P=Price,Units,Ts | make-series Total=sum(P*Units) on Ts step 1h | where Total == 1", source: "make-series Total=sum(P*Units) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(P*Units)"}, {"Ts", "Ts"}}},
		{query: "T | make-series Total=sum( /* ü */ ['Price X']\n* +[\"Units Y\"] + Price + Price) on Ts step 1h by Team=G | where Total == 1", source: "make-series Total=sum( /* ü */ ['Price X']\n* +[\"Units Y\"] + Price + Price) on Ts step 1h by Team=G", outputs: []makeSeriesExpectedOutput{{"Team", "G"}, {"Total", "sum( /* ü */ ['Price X']\n* +[\"Units Y\"] + Price + Price)"}, {"Ts", "Ts"}}},
		{query: "let F=(X:(Price:real,Units:real,Ts:datetime)){X | make-series Total=sum(Price*Units) on Ts step 1h}; F(" + arithmeticSeriesInput + ") | where Total == 1", source: "make-series Total=sum(Price*Units) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(Price*Units)"}, {"Ts", "Ts"}}, foreign: true},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			// Retain the original constant seed and exact V1 witness as rejected duration arithmetic.
			if i == 1 {
				countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, false) })
				return
			}
			arithmeticSeriesCheck(t, tc)
		})
	}
}

func TestMakeSeriesArithmeticExcludedAndJSON(t *testing.T) {
	// Each hidden unsupported sibling must prevent every metric/axis/group binding.
	for _, expr := range []string{"Price + Missing", "Price + abs(Units)", "Price + Units.X", "Price + Units[0]", "Price + 'x'", "Price + true", "Price + null", "Price + 1h", "Price + dynamic(1)", "Price + *", "Price,Units", "Price == Units", "Price and Units", "not Price", "", "()", "Price +", "* Price", "Price Units", "(Price", "Price)", "Price + ['']"} {
		q := arithmeticSeriesInput + " | make-series Total=sum(" + expr + ") on Ts step 1h by Team=G"
		t.Run(expr, func(t *testing.T) {
			countifSeriesEach(t, q, func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, false) })
		})
	}
	for i, q := range []string{
		"let V=1; T | make-series Total=sum(V+1) on Ts step 1h",
		"let V=abs(1); T | make-series Total=sum(V+1) on Ts step 1h",
		"let sum=1; T | make-series Total=sum(1+2) on Ts step 1h",
		"T | project Ts | make-series Total=sum(V+1) on Ts step 1h",
		"T | invoke Unknown() | make-series Total=sum(V+1) on Ts step 1h",
		"T | make-series Total=countif(V+1) on Ts step 1h",
		"T | make-series Total=sumif(V+1,Flag) on Ts step 1h",
		"T | make-series Total=stdevp(V+1) on Ts step 1h",
		"T | make-series Total=sum(V+1) default=1 on Ts step 1h",
		"T | make-series Total=sum(V+1) on Ts from datetime(2024-01-01) step 1h",
		"T | make-series Total=sum(V+1) on Ts step (1h)",
		"T | make-series Total=sum(V+1) on Ts+1h step 1h",
		"T | make-series Total=sum(V+1) on Ts step 1h by Team=G+1",
		"T | make-series sum(V+1) on Ts step 1h",
		"let F=(X:(Ts:datetime,Price:real)){X | make-series Total=sum(Price+Units) on Ts step 1h}; F(" + arithmeticSeriesInput + ")",
	} {
		t.Run(fmt.Sprintf("role-%d", i), func(t *testing.T) {
			if arithmeticGroupSeriesCheckPromotion(t, q) {
				return
			}
			if numericDefaultSeriesCheckPromotion(t, q) || mainBoundsSeriesCheckPromotion(t, q) {
				return
			}
			countifSeriesEach(t, q, func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, i == 14) })
		})
	}
}

func TestMakeSeriesArithmeticResources(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, arithmeticSeriesSeed), AnalyzeQueryContext(ctx, arithmeticSeriesSeed)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || a.Dataflow != nil || b.Dataflow != nil || a.BindingGraph != nil || b.BindingGraph != nil || len(a.Conditions)+len(b.Conditions) != 0 {
		t.Fatal("cancellation published partial authority")
	}
	l := defaultParseLimits()
	l.maxWork = 1
	a, b = extractConditionsContext(context.Background(), arithmeticSeriesSeed, l), analyzeQueryContext(context.Background(), arithmeticSeriesSeed, l)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || a.Dataflow != nil || b.Dataflow != nil || a.BindingGraph != nil || b.BindingGraph != nil || len(a.Conditions)+len(b.Conditions) != 0 {
		t.Fatal("tiny work published partial authority")
	}
}

// Only the ten root-licensed exact historical queries route to owned expectations.
func arithmeticSeriesCheckPromotion(t *testing.T, query string) bool {
	var tc arithmeticSeriesCase
	switch query {
	case "T | make-series Series=sum(V * 2) on TS step 1h by GroupAlias=G":
		tc = arithmeticSeriesCase{query: query, source: "make-series Series=sum(V * 2) on TS step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V * 2)"}, {"TS", "TS"}}}
	case "T | make-series M=min(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series M=min(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"M", "min(V+1)"}, {"TS", "TS"}}}
	case "T | make-series M=max(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series M=max(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"M", "max(V+1)"}, {"TS", "TS"}}}
	case "T | make-series Mean=avg(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series Mean=avg(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Mean", "avg(V+1)"}, {"TS", "TS"}}}
	case "T | make-series Metric=dcount(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series Metric=dcount(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "dcount(V+1)"}, {"TS", "TS"}}}
	case "T | make-series Metric=stdev(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series Metric=stdev(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "stdev(V+1)"}, {"TS", "TS"}}}
	case "T | make-series Metric=variance(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series Metric=variance(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "variance(V+1)"}, {"TS", "TS"}}}
	case "T | make-series Metric=variancep(V+1) on TS step 1h":
		tc = arithmeticSeriesCase{query: query, source: "make-series Metric=variancep(V+1) on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "variancep(V+1)"}, {"TS", "TS"}}}
	case "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value+1) default=0 on T in range(StartTime,EndTime,10m) by Host":
		tc = arithmeticSeriesCase{query: query, source: "make-series Series=sum(Value+1) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value+1)"}, {"T", "T"}}}
	case "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes/1024) default=0 on ts in range(StartTime,EndTime,1h) by host":
		tc = arithmeticSeriesCase{query: query, source: "make-series total=sum(bytes/1024) default=0 on ts in range(StartTime,EndTime,1h) by host", outputs: []makeSeriesExpectedOutput{{"host", "host"}, {"total", "sum(bytes/1024)"}, {"ts", "ts"}}}
	default:
		return false
	}
	arithmeticSeriesCheck(t, tc)
	return true
}

// Separate positive numeric-only source witness; the V1 duration seed remains.
func TestMakeSeriesArithmeticRealConstantSeed(t *testing.T) {
	arithmeticSeriesCheck(t, arithmeticSeriesCase{query: arithmeticSeriesRealConstantSeed, source: "make-series Total=sum(-(1.25 + 0x2) / +1L % 2) on Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(-(1.25 + 0x2) / +1L % 2)"}, {"Ts", "Ts"}}})
}
