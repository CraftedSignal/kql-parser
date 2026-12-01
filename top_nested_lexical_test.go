package kql

import (
	"context"
	"strings"
	"testing"
)

// Microsoft documents a scalar expression and an optional output alias in each
// top-nested clause: https://learn.microsoft.com/en-us/kusto/query/top-nested-operator
func TestTopNestedQuotedSyntaxKeepsFollowingFilters(t *testing.T) {
	for _, tc := range []struct{ name, stage string }{
		{"open", `top-nested 5 of Name=strcat(Category, "(") by count()`},
		{"close", `top-nested 5 of Name=strcat(Category, ")") by count()`},
		{"comment marker", `top-nested 5 of Name=strcat(Category, "//") by count()`},
		{"escaped quote", `top-nested 5 of Name=strcat(Category, "escaped \"(") by count()`},
		{"verbatim", `top-nested 5 of Name=strcat(Category, @"(") by count()`},
		{"unicode", `top-nested 5 of Name=strcat(Category, "é(") by count()`},
		{"multiple clauses", `top-nested 5 of Category by count(), top-nested 3 of Name=strcat(Event, "(") by count()`},
		{"actual comment", "top-nested 5 of Name=strcat(Category, \"(\") by count() // ) ignored\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := `T | where A==1 | ` + tc.stage + ` | where Name == "x"`
			for name, r := range map[string]*ParseResult{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q)} {
				if len(r.Errors) > 0 || r.ExpressionIncomplete || r.Expression == nil || len(r.Conditions) != 2 || r.Conditions[0].Field != "A" || r.Conditions[1].Field != "Name" || r.Conditions[1].Value != "x" {
					t.Fatalf("%s: errors=%v incomplete=%v expr=%+v conditions=%+v", name, r.Errors, r.ExpressionIncomplete, r.Expression, r.Conditions)
				}
				if r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Stages) != 3 || !strings.Contains(r.Dataflow.Stages[1].Source, "top-nested") || !strings.Contains(r.Dataflow.Stages[2].Source, `where Name == "x"`) {
					t.Fatalf("%s: dataflow=%+v", name, r.Dataflow)
				}
			}
			for name, r := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(q), "context": AnalyzeQueryContext(context.Background(), q)} {
				if len(r.Errors) > 0 || r.ExpressionIncomplete || r.Expression == nil || len(r.Conditions) != 2 || r.Conditions[1].Field != "Name" {
					t.Fatalf("%s: errors=%v incomplete=%v conditions=%+v", name, r.Errors, r.ExpressionIncomplete, r.Conditions)
				}
			}
		})
	}
}

func TestTopNestedUnmatchedSyntaxFailsClosed(t *testing.T) {
	for _, query := range []string{
		`T | where A==1 | top-nested 5 of Name=strcat(Category, "(") by count( | where Name == "x"`,
		`T | where A==1 | top-nested 5 of Name=strcat(Category, "unterminated) by count() | where Name == 1`,
	} {
		p, s := ExtractConditions(query), AnalyzeQuery(query)
		if len(p.Errors) == 0 && !p.ExpressionIncomplete {
			t.Errorf("extract falsely complete: %s: %+v", query, p)
		}
		if len(s.Errors) == 0 && !s.ExpressionIncomplete {
			t.Errorf("analyze falsely complete: %s: %+v", query, s)
		}
	}
}

func TestTopNestedQuotedSyntaxNestedJoin(t *testing.T) {
	q := `T | where Outer == 1 | join (U | where Inner == 2 | top-nested 5 of Name=strcat(Category, "(") by count() | where Name == "x") on Name`
	p, s := ExtractConditions(q), AnalyzeQuery(q)
	if len(p.Errors) > 0 || len(p.Joins) != 1 || p.Joins[0].Subsearch == nil {
		t.Fatalf("extract errors=%v joins=%+v", p.Errors, p.Joins)
	}
	c := p.Joins[0].Subsearch
	if len(c.Errors) > 0 || len(c.Conditions) != 2 || c.Conditions[1].Field != "Name" {
		t.Fatalf("child errors=%v conditions=%+v", c.Errors, c.Conditions)
	}
	if len(s.Errors) > 0 || len(s.Joins) != 1 || s.Joins[0].Subquery == nil || len(s.Joins[0].Subquery.Conditions) != 2 {
		t.Fatalf("semantic errors=%v joins=%+v", s.Errors, s.Joins)
	}
	terminal := `T | join (U | top-nested 5 of Name=strcat(Category, "(") by count()) on Name`
	p, s = ExtractConditions(terminal), AnalyzeQuery(terminal)
	if len(p.Errors) > 0 || len(p.Joins) != 1 || p.Joins[0].Subsearch == nil || len(s.Errors) > 0 || len(s.Joins) != 1 || s.Joins[0].Subquery == nil {
		t.Fatalf("terminal nested top-nested: extract=%v semantic=%v", p.Errors, s.Errors)
	}
}

func TestTopNestedWithOthersQuotedLiteral(t *testing.T) {
	query := `T | where A==1 | top-nested 5 of Category with others="(" by count() | where Category == "x"`
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	if len(p.Errors) > 0 || p.ExpressionIncomplete || len(p.Conditions) != 2 || p.Conditions[1].Field != "Category" || len(s.Errors) > 0 || s.ExpressionIncomplete || len(s.Conditions) != 2 {
		t.Fatalf("extract=%+v semantic=%+v", p, s)
	}
}

func TestTopNestedLexicalLimitsAndCancellation(t *testing.T) {
	query := `T | where A==1 | top-nested 5 of Name=strcat(Category, "(") by count() | where Name == "x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, errors := range map[string][]string{"extract": ExtractConditionsContext(ctx, query).Errors, "analyze": AnalyzeQueryContext(ctx, query).Errors} {
		if !strings.Contains(strings.Join(errors, " "), "context canceled") {
			t.Errorf("%s cancellation: %v", name, errors)
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	for name, errors := range map[string][]string{"extract": extractConditionsContext(context.Background(), query, limits).Errors, "analyze": analyzeQueryContext(context.Background(), query, limits).Errors} {
		if !strings.Contains(strings.Join(errors, " "), "work budget") {
			t.Errorf("%s work limit: %v", name, errors)
		}
	}
}
