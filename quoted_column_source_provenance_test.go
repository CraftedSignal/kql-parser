package kql

import (
	"context"
	"strings"
	"testing"
)

func TestQuotedColumnSourceMetadataUsesCanonicalName(t *testing.T) {
	cases := []struct {
		name       string
		expression string
		wantSource string
	}{
		{"direct quoted column", `['P Name']`, "P Name"},
		{"quoted column in function and selector", `dynamic({})[strlen(['P Name'])]`, "P Name"},
		{"quoted column after static property key", `'abc'["x"] + ['P Name']`, "P Name"},
		{"quoted column before ordinary dependency", `['P Name']+Q`, "P Name"},
		{"ordinary dependency before quoted column", `Q+['P Name']`, "Q"},
		{"quoted text before quoted column", `'Q'+['P Name']+Q`, "P Name"},
		{"function name before quoted column", `Qfunc()+['P Name']+Q`, "P Name"},
		{"double-quoted column before ordinary dependency", `["P Name"]+Q`, "P Name"},
		{"base column remains ahead of static property key", `Payload['key']`, "Payload"},
		{"literal dynamic key is not a column", `dynamic([1])['key']`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			query := `T | project A=` + tc.expression
			for label, result := range map[string]*ParseResult{
				"extract": ExtractConditions(query),
			} {
				if len(result.Errors) != 0 || result.Dataflow == nil || len(result.Dataflow.Bindings) != 1 {
					t.Fatalf("%s: errors=%v dataflow=%+v", label, result.Errors, result.Dataflow)
				}
				if got := result.ComputedFields["A"]; got != tc.wantSource {
					t.Errorf("%s computed source = %q, want %q", label, got, tc.wantSource)
				}
				if got := result.ComputedExpressions["A"]; got != tc.expression {
					t.Errorf("%s computed expression = %q, want authored %q", label, got, tc.expression)
				}
				if got := result.Dataflow.Bindings[0].Expression; got != tc.expression {
					t.Errorf("%s binding expression = %q, want authored %q", label, got, tc.expression)
				}
			}
		})
	}
}

func TestQuotedColumnScannerSkipsCommentPunctuationBeforePropertyKeys(t *testing.T) {
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	for _, expression := range []string{
		"'abc'// .\n['key']+Q",
		"dynamic([1])// .\n['key']+Q",
	} {
		if got := firstQuotedColumnInExpressionText(expression, budget); got != "" {
			t.Errorf("quoted column scanner treated property key as column in %q: %q", expression, got)
		}
		if got := firstFieldInSelectorExpression(expression, budget); got != "Q" {
			t.Errorf("first field in %q = %q, want Q", expression, got)
		}
	}
}

func TestQuotedColumnScannerHandlesChainedStaticSelectorsWithinBudget(t *testing.T) {
	scanExpression := strings.Repeat(`Q['k']+`, 300) + "Q"
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	if got := firstQuotedColumnInExpressionText(scanExpression, budget); got != "" {
		t.Fatalf("static property keys produced quoted column %q", got)
	}
	if budget.work > 10*len(scanExpression) {
		t.Fatalf("quoted column scan used %d work for %d bytes; want linear work", budget.work, len(scanExpression))
	}
	expression := strings.Repeat(`Q['k']+`, 200) + "Q"
	result := ExtractConditions(`T | project A=` + expression)
	if len(result.Errors) != 0 {
		t.Fatalf("modest chained static selectors exceeded parser budget: %v", result.Errors)
	}
	if got := result.ComputedFields["A"]; got != "Q" {
		t.Fatalf("chained selector source = %q, want Q", got)
	}
}

func TestQuotedColumnSourceFlowsToDownstreamCondition(t *testing.T) {
	for _, tc := range []struct{ expression, source string }{
		{`dynamic({})[strlen(['P Name'])]`, "P Name"},
		{`['P Name']+Q`, "P Name"},
		{`Q+['P Name']`, "Q"},
		{`'Q'+['P Name']+Q`, "P Name"},
		{`Qfunc()+['P Name']+Q`, "P Name"},
	} {
		query := `T | project A=` + tc.expression + ` | where A == "x"`
		for label, result := range map[string]*ParseResult{
			"extract": ExtractConditions(query),
			"analyze": func() *ParseResult {
				semantic := AnalyzeQuery(query)
				return &ParseResult{Conditions: semantic.Conditions, ComputedFields: semantic.ComputedFields, ComputedExpressions: semantic.ComputedExpressions}
			}(),
		} {
			if len(result.Errors) != 0 {
				t.Fatalf("%s errors=%v", label, result.Errors)
			}
			if got := result.ComputedFields["A"]; got != tc.source {
				t.Errorf("%s computed source = %q, want %s", label, got, tc.source)
			}
			if len(result.Conditions) != 1 || result.Conditions[0].SourceField != tc.source {
				t.Errorf("%s downstream condition = %+v, want source %s", label, result.Conditions, tc.source)
			}
		}
	}
}

func TestQuotedColumnConditionUsesCanonicalFieldName(t *testing.T) {
	result := ExtractConditions(`T | where ['P Name'] == "x"`)
	if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Conditions[0].Field != "P Name" {
		t.Fatalf("quoted condition field = %+v errors=%v, want P Name", result.Conditions, result.Errors)
	}
}
