package kql

import (
	"context"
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
		if !result.incomplete || !containsString(result.diagnostics, portableLetPredicateScopeNote) {
			t.Errorf("%s: real outer tabular reference was not preserved: incomplete=%v diagnostics=%v", api, result.incomplete, result.diagnostics)
		}
	}
}
