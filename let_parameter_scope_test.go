package kql

import (
	"context"
	"strings"
	"testing"
)

type letScopeAPIResult struct {
	incomplete  bool
	diagnostics []string
}

func letScopeAPIResults(query string) map[string]letScopeAPIResult {
	parse := func(result *ParseResult) letScopeAPIResult {
		diagnostics := append(append([]string(nil), result.Errors...), result.Warnings...)
		return letScopeAPIResult{incomplete: result.ExpressionIncomplete, diagnostics: diagnostics}
	}
	semantic := func(result *SemanticQuery) letScopeAPIResult {
		diagnostics := append(append([]string(nil), result.Errors...), result.Warnings...)
		return letScopeAPIResult{incomplete: result.ExpressionIncomplete, diagnostics: diagnostics}
	}
	return map[string]letScopeAPIResult{
		"ExtractConditions":                        parse(ExtractConditions(query)),
		"ExtractConditionsContext":                 parse(ExtractConditionsContext(context.Background(), query)),
		"ExtractConditionsWithDeclarations":        parse(ExtractConditionsWithDeclarations(query)),
		"ExtractConditionsWithDeclarationsContext": parse(ExtractConditionsWithDeclarationsContext(context.Background(), query)),
		"AnalyzeQuery":                             semantic(AnalyzeQuery(query)),
		"AnalyzeQueryContext":                      semantic(AnalyzeQueryContext(context.Background(), query)),
		"AnalyzeQueryWithDeclarations":             semantic(AnalyzeQueryWithDeclarations(query)),
		"AnalyzeQueryWithDeclarationsContext":      semantic(AnalyzeQueryWithDeclarationsContext(context.Background(), query)),
	}
}

func TestLetFunctionFormalDoesNotHideOuterTabularBinding(t *testing.T) {
	query := `let T=datatable(X:long)[1]; let F=(T:long){range i from 1 to 1 step 1}; F(T=2)`
	for api, result := range letScopeAPIResults(query) {
		if result.incomplete || containsString(result.diagnostics, portableLetPredicateScopeNote) {
			t.Errorf("%s: formal parameter was mistaken for an outer let reference: incomplete=%v diagnostics=%v", api, result.incomplete, result.diagnostics)
		}
	}
}

func TestQuotedLetFunctionFormalsDoNotHideOuterTabularBinding(t *testing.T) {
	for _, query := range []string{
		`let A=datatable(X:long)[1]; let F=(['A']:long){A}; F(2)`,
		`let A=datatable(X:long)[1]; let F=(['A']:long, n:long=0){A}; F(2,1)`,
	} {
		for api, result := range letScopeAPIResults(query) {
			if strings.Contains(strings.Join(result.diagnostics, " "), portableLetPredicateScopeNote) {
				t.Errorf("%s: quoted formal shadowing was mistaken for an outer let reference for %q: incomplete=%v diagnostics=%v", api, query, result.incomplete, result.diagnostics)
			}
		}
	}
}

func TestLetFunctionNamedArgumentLabelDoesNotHideOuterBinding(t *testing.T) {
	query := `let T=datatable(X:long)[1]; let f=(T:long){T+1}; print f(T=2)`
	for api, result := range letScopeAPIResults(query) {
		if result.incomplete || containsString(result.diagnostics, portableLetPredicateScopeNote) {
			t.Errorf("%s: named argument label was mistaken for an outer let reference: incomplete=%v diagnostics=%v", api, result.incomplete, result.diagnostics)
		}
	}
}

func TestLetFunctionBodyStillDetectsOuterTabularBinding(t *testing.T) {
	query := `let T=datatable(X:long)[1]; let F=(P:long){T|where X==P}; F(P=2)`
	for api, result := range letScopeAPIResults(query) {
		if !result.incomplete || !containsString(result.diagnostics, "scoped binding predicates are owned by invocation body or argument results") && !strings.Contains(strings.Join(result.diagnostics, " "), "function declaration ownership is incomplete") {
			t.Errorf("%s: real outer tabular reference was not preserved: incomplete=%v diagnostics=%v", api, result.incomplete, result.diagnostics)
		}
	}
}

func TestMalformedLetFunctionDefaultDoesNotHideOuterTabularBinding(t *testing.T) {
	valid := `let T=datatable(X:long)[1]; let F=(x:long){T|where X==x}; F(x=1)`
	validDefault := `let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; F(x=1)`
	malformed := `let T=datatable(X:long)[1]; let F=(x:long=){T|where X==x}; F(x=1)`
	for _, query := range []string{valid, validDefault, malformed} {
		for api, result := range letScopeAPIResults(query) {
			if !result.incomplete || !strings.Contains(strings.Join(result.diagnostics, " "), portableLetPredicateScopeNote) && !containsString(result.diagnostics, "scoped binding predicates are owned by invocation body or argument results") && !strings.Contains(strings.Join(result.diagnostics, " "), "function declaration ownership is incomplete") {
				t.Errorf("%s: outer tabular filter scope was not kept uncertain for %q: incomplete=%v diagnostics=%v", api, query, result.incomplete, result.diagnostics)
			}
		}
	}
}

func TestLetFunctionFormalShapeIgnoresBracesInStringsAndComments(t *testing.T) {
	for _, expression := range []string{
		`f("{")`,
		`f(1 /* { */)`,
		"f(1 // {\n)",
		`(U|extend K=1)[abc]`,
	} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		if hasLetFunctionFormalShape(expression, budget) {
			cancel()
			t.Errorf("non-function expression %q was classified as a function declaration", expression)
			continue
		}
		cancel()
	}
}

func TestLetFunctionFormalShapeSupportsQuotedAndMixedParameters(t *testing.T) {
	for _, test := range []struct {
		expression string
		want       map[string]bool
	}{
		{`(x:long) { T | where Value==x }`, map[string]bool{"x": true}},
		{`(['A']:(x:long), n:long=0) { T | where A==n }`, map[string]bool{"A": true, "n": true}},
		{`(x:long, n:long=0) { T | where A==n }`, map[string]bool{"x": true, "n": true}},
		{`(['A']:(x:long), n:dynamic=dynamic({"k": 1})) {x}`, map[string]bool{"A": true, "n": true}},
		{`(['é']:long, n:long=0) { T | where A==n }`, map[string]bool{"é": true, "n": true}},
		{`(x:long) {x}`, map[string]bool{"x": true}},
	} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		if !hasLetFunctionFormalShape(test.expression, budget) {
			cancel()
			t.Errorf("function expression %q was not classified as a function declaration", test.expression)
			continue
		}
		if test.want != nil {
			got := letFunctionFormalNames(test.expression, budget)
			if len(got) != len(test.want) {
				t.Errorf("formal names for %q = %v, want %v", test.expression, got, test.want)
			}
			for name := range test.want {
				if !got[name] {
					t.Errorf("formal names for %q = %v, missing %q", test.expression, got, name)
				}
			}
		}
		cancel()
	}
}
