package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft documents bracket-quoted entity names and sample-distinct columns:
// https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
// https://learn.microsoft.com/en-us/kusto/query/sample-distinct-operator
func TestSampleDistinctQuotedColumn(t *testing.T) {
	for _, column := range []string{`['A Name']`, `["where"]`, `['値']`, `["event-name"]`, `['A]Name']`} {
		t.Run(column, func(t *testing.T) {
			expected := map[string]string{`['A Name']`: "A Name", `["where"]`: "where", `['値']`: "値", `["event-name"]`: "event-name", `['A]Name']`: "A]Name"}[column]
			stage := `sample-distinct 10 of ` + column
			q := `T | ` + stage + ` | where ` + column + ` == "x"`
			if errs := Validate(q); len(errs) > 0 {
				t.Fatalf("validation: %v", errs)
			}
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errs []string, incomplete bool, flow *QueryDataflow, conditions []Condition) {
				t.Helper()
				if len(errs) > 0 || incomplete || flow == nil || flow.Complete || len(flow.Stages) != 2 || len(conditions) != 1 {
					t.Fatalf("%s errors=%v incomplete=%v flow=%+v conditions=%+v", api, errs, incomplete, flow, conditions)
				}
				if flow.Stages[0].Source != stage || flow.Stages[0].Command != "sample-distinct" || flow.Stages[0].Effect != "opaque" || conditions[0].Field != expected || conditions[0].StageID != flow.Stages[1].ID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s stage/scope %+v %+v", api, flow.Stages, conditions)
				}
			}
			check("extract", a.Errors, a.ExpressionIncomplete, a.Dataflow, a.Conditions)
			check("analyze", b.Errors, b.ExpressionIncomplete, b.Dataflow, b.Conditions)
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

func TestSampleDistinctQuotedNestedAndControls(t *testing.T) {
	for _, q := range []string{
		`T | union (U | sample-distinct 10 of ['A Name'] | where ['A Name']=="x") | where X==1`,
		`T | join (U | sample-distinct 10 of ['A Name'] | project Key = ['A Name']) on Key | where X==1`,
	} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v / %+v", q, a, b)
		}
		raw, _ := json.Marshal(a)
		if !strings.Contains(string(raw), `sample-distinct 10 of ['A Name']`) {
			t.Fatalf("source lost: %s", raw)
		}
		if strings.Contains(q, "| union") {
			if !a.ExpressionIncomplete || !b.ExpressionIncomplete || len(a.ExpressionFragments) == 0 || len(b.ExpressionFragments) == 0 {
				t.Fatalf("union ownership %+v %+v", a, b)
			}
		} else {
			if len(a.Joins) != 1 || a.Joins[0].Subsearch == nil || len(b.Joins) != 1 || b.Joins[0].Subquery == nil {
				t.Fatalf("missing child %+v %+v", a, b)
			}
			c, d := a.Joins[0].Subsearch, b.Joins[0].Subquery
			if c.Dataflow == nil || d.Dataflow == nil || c.Dataflow.Complete || d.Dataflow.Complete || c.Dataflow.Stages[0].Command != "sample-distinct" || c.Dataflow.Stages[0].Effect != "opaque" {
				t.Fatalf("child stage mismatch %+v %+v", c, d)
			}
		}
	}
	for _, q := range []string{`T | sample-distinct 10 of | where X==1`, `T | sample-distinct 10 of ['unterminated] | where X==1`, `T | sample-distinct 10 of [invalid] | where X==1`, `T | sample-distinct 10 of [''] | where X==1`, `T | sample-distinct 10 of ['A'] ['B'] | where X==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 || len(b.Errors) == 0 {
			t.Fatalf("malformed accepted %s %+v %+v", q, a, b)
		}
	}
	for _, q := range []string{`T | sample-distinct 10 of Name | where Name=="x"`, `T | sample 10 | where Name=="x"`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) > 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("ordinary control %s %+v %+v", q, a, b)
		}
	}
}

func TestSampleDistinctQuotedLimits(t *testing.T) {
	q := `T | sample-distinct 10 of ['A Name'] | where ['A Name']=="x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
		t.Fatalf("cancellation %+v %+v", a, b)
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

// Existing public grammar accessors retain their signatures.
var _ func(*SampleDistinctOperatorContext) IIdentifierContext = (*SampleDistinctOperatorContext).Identifier
var _ func(*SampleDistinctOperatorContext) IExpressionContext = (*SampleDistinctOperatorContext).Expression

func TestSampleDistinctQuotedGeneratedAccessors(t *testing.T) {
	for _, tc := range []struct {
		input  string
		quoted bool
	}{{`sample-distinct 10 of Name`, false}, {`sample-distinct 10 of ['A Name']`, true}} {
		lexer := NewKQLLexer(antlr.NewInputStream(tc.input))
		parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
		result := parser.SampleDistinctOperator()
		if (result.Identifier() == nil) != tc.quoted || (result.QUOTED_IDENTIFIER() != nil) != tc.quoted {
			t.Fatalf("accessors %s", tc.input)
		}
	}
}
