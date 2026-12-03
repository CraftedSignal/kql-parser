package kql

import (
	"context"
	"strings"
	"testing"
)

func hasErrorPrefix(errors []string, prefix string) bool {
	for _, err := range errors {
		if strings.HasPrefix(err, prefix) {
			return true
		}
	}
	return false
}

func allQueryAPIs(query string) []any {
	ctx := context.Background()
	return []any{
		ExtractConditions(query),
		ExtractConditionsContext(ctx, query),
		ExtractConditionsWithDeclarations(query),
		ExtractConditionsWithDeclarationsContext(ctx, query),
		AnalyzeQuery(query),
		AnalyzeQueryContext(ctx, query),
		AnalyzeQueryWithDeclarations(query),
		AnalyzeQueryWithDeclarationsContext(ctx, query),
	}
}

func queryResultStatus(result any) ([]string, bool) {
	switch value := result.(type) {
	case *ParseResult:
		return value.Errors, value.ExpressionIncomplete
	case *SemanticQuery:
		return value.Errors, value.ExpressionIncomplete
	default:
		panic("unexpected public API result type")
	}
}

func TestTabularFunctionCallsReachVisibleLetScope(t *testing.T) {
	calls := []struct {
		name  string
		query string
	}{
		{name: "positional", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; F(1)"},
		{name: "named", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; F(x=1)"},
		{name: "invoke positional", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke F(1)"},
		{name: "invoke named", query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke F(x=1)"},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			for _, result := range allQueryAPIs(call.query) {
				errors, incomplete := queryResultStatus(result)
				if !containsString(errors, portableLetPredicateScopeNote) || !incomplete {
					t.Errorf("%T %s: missing reachable tabular function scope note/incomplete marker: errors=%v incomplete=%t", result, call.name, errors, incomplete)
				}
				if !hasErrorPrefix(errors, "unsupported tabular user-defined function dataflow for F:") {
					t.Errorf("%T %s: unsupported tabular UDF diagnostic was lost: %v", result, call.name, errors)
				}
			}
		})
	}
}

func TestTabularFunctionScopeReachabilityIgnoresExternalAndShadowedCalls(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		wantIncomplete bool
	}{
		{
			name:  "external function does not reach unrelated let",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; External(1)",
		},
		{
			name:  "external invoke does not reach unrelated let",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; T | invoke External(1)",
		},
		{
			name:           "external invoke argument can hide a filtered let",
			query:          "let D=T|where X==1; T | invoke External(D)",
			wantIncomplete: true,
		},
		{
			name:  "visible scalar function shadows earlier tabular function",
			query: "let T=datatable(X:long)[1]; let F=(x:long=0){T|where X==x}; let F=(x:long){x+1}; F(1)",
		},
		{
			name:           "external function argument can hide a filtered let",
			query:          "let D=T|where X==1; let G=(){U}; External(D) | union G()",
			wantIncomplete: true,
			// The external source remains opaque. Its argument must retain the
			// existing possible-dependency diagnostic when a reachable tabular UDF
			// makes the UDF resolver active for the same query.
		},
		{
			name:           "recognized UDF actual argument can hide a filtered let",
			query:          "let D=T|where X==1; let G=(Tab:(X:long)){Tab}; G(D)",
			wantIncomplete: true,
		},
		{
			name:  "tabular formal label is not an outer let reference",
			query: "let Tab=T|where X==1; let G=(Tab:(X:long)){Tab}; G(Tab=U)",
		},
		{
			name:  "literal shadow is not a reachable table argument",
			query: "let D=T|where X==1; let D=1; let G=(Tab:(X:long)){Tab}; G(D)",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, result := range allQueryAPIs(test.query) {
				errors, incomplete := queryResultStatus(result)
				gotNote := containsString(errors, portableLetPredicateScopeNote)
				if gotNote != test.wantIncomplete || incomplete != test.wantIncomplete {
					t.Errorf("%T: let scope note/incomplete=%t/%t, want %t/%t; errors=%v", result, gotNote, incomplete, test.wantIncomplete, test.wantIncomplete, errors)
				}
			}
		})
	}
}
