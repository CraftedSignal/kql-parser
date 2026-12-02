package kql

import (
	"context"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestQueryParameterCommentsPreserveBatchAndLegacySourceMapping(t *testing.T) {
	comment := "// boundary\n"
	queries := []string{
		"// 雪\n" + "declare " + comment + "query_parameters(p:string='x'); T | where X == p",
		"declare " + comment + "query_parameters(p:string='x'); T | where X == p",
		"declare query_parameters " + comment + "(p:string='x'); T | where X == p",
		"declare query_parameters(" + comment + "p:string='x'); T | where X == p",
		"declare query_parameters(p " + comment + ":string='x'); T | where X == p",
		"declare query_parameters(p: " + comment + "string='x'); T | where X == p",
		"declare query_parameters(p:string " + comment + "='x'); T | where X == p",
		"declare query_parameters(p:string= " + comment + "'x'); T | where X == p",
		"declare query_parameters(p:string='x' " + comment + "); T | where X == p",
		"declare query_parameters(p:string='x', " + comment + "q:long=1); T | where X == p",
		"declare query_parameters(p:string='x', q " + comment + ":long=1); T | where X == p",
		"declare query_parameters(p:string='x', q:long=1) " + comment + "; T | where X == p",
	}
	for _, query := range queries {
		t.Run(strings.ReplaceAll(query, "\n", "/"), func(t *testing.T) {
			if diagnostics := ValidateBatch(query); len(diagnostics) != 0 {
				t.Fatalf("reference-valid batch rejected: %v", diagnostics)
			}
			batch := ParseBatch(query)
			if len(batch.Errors) != 0 || len(batch.Results) != 1 || batch.Results[0].Result == nil {
				t.Fatalf("batch parse failed instead of reaching ambiguity handling: %+v", batch)
			}
			wantStart := strings.Index(query, "T | where")
			if got := batch.Results[0].SourceSpan; got.StartByte != wantStart || query[got.StartByte:got.EndByte] != "T | where X == p" {
				t.Fatalf("batch span lost authored source: %+v (%q)", got, query[got.StartByte:got.EndByte])
			}
			assertQueryParameterAmbiguity(t, batch.Results[0].Result)

			legacy := ExtractConditions(query)
			assertQueryParameterAmbiguity(t, legacy)
		})
	}
}

func assertQueryParameterAmbiguity(t *testing.T, result *ParseResult) {
	t.Helper()
	if result == nil || !containsString(result.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld") || result.Dataflow != nil || !result.ExpressionIncomplete {
		t.Fatalf("query parameter reference was not withheld explicitly: %+v", result)
	}
}

func TestQueryParameterDetectionIgnoresDefinitionsAndLiteralText(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:string='x'); T | where X == 'p'`,
		`declare query_parameters(p:string='x'); T | extend p='x' | where X == 1`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend p='x' | where X == 'p')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (project-away p | where X == 'p')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload.p | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload['p'] | where Z == 'x')`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 || len(batch.Results[0].Result.Errors) != 0 || batch.Results[0].Result.Dataflow == nil {
			t.Fatalf("non-reference query changed behavior: %q: %+v", query, batch)
		}
		span := batch.Results[0].SourceSpan
		if span.StartByte != strings.Index(query, "T |") || query[span.StartByte:span.EndByte] != query[span.StartByte:] {
			t.Fatalf("batch source mapping changed: %q: %+v", query, span)
		}
		if len(batch.Results[0].Result.Dataflow.Stages) == 0 || batch.Results[0].Result.Dataflow.Stages[0].Source == "" {
			t.Fatalf("authored stage source was lost: %q: %+v", query, batch.Results[0].Result.Dataflow)
		}
		legacy := ExtractConditions(query)
		if len(legacy.Errors) != 0 || legacy.Dataflow == nil {
			t.Fatalf("legacy non-reference query changed behavior: %q: %+v", query, legacy)
		}
	}
}

func TestQueryParameterDetectionIgnoresJoinKeyColumns(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:long); T | join U on p`,
		`declare query_parameters(p:long); T | join U on $left.p == $right.p`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 || len(batch.Results[0].Result.Errors) != 0 || len(batch.Results[0].Result.Joins) == 0 || batch.Results[0].Result.Dataflow == nil {
			t.Fatalf("join-key column was treated as a parameter reference: %q: %+v", query, batch)
		}
		legacy := ExtractConditions(query)
		if len(legacy.Errors) != 0 || len(legacy.Joins) == 0 || legacy.Dataflow == nil {
			t.Fatalf("legacy join-key column was treated as a parameter reference: %q: %+v", query, legacy)
		}
	}
}

func TestQueryParameterReferencesInMvApplyInputsAndStagesAreWithheld(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:dynamic); T | mv-apply x=p on (where x == 1)`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=p | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=Payload[p] | where Z == 'x')`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (mv-apply y=p on (where y == 'x'))`,
		`declare query_parameters(p:string='x'); T | mv-apply x=Arr on (extend Z=['p'] | where Z == 'x')`,
	} {
		batch := ParseBatch(query)
		if len(batch.Errors) != 0 || len(batch.Results) != 1 {
			t.Fatalf("batch parse failed: %q: %+v", query, batch)
		}
		assertQueryParameterAmbiguity(t, batch.Results[0].Result)
		assertQueryParameterAmbiguity(t, ExtractConditions(query))
	}
}

func TestQueryParameterReferencesInInvokeArgumentsAreFailClosed(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  bool
	}{
		{"invoke scalar argument", `declare query_parameters(p:long=1); T | invoke f(p)`, true},
		{"invoke argument source mapping after Unicode comment", "declare query_parameters(p:long=1); // 雪\nT | invoke f(p)", true},
		{"inline UDF invoke argument", `declare query_parameters(p:long=1); let f=(T:(X:long), x:long){ T | where X > x }; T | invoke f(p)`, true},
		{"invoke dynamic index", `declare query_parameters(p:long=1); T | invoke f(Payload[p])`, true},
		{"invoke quoted identifier argument", `declare query_parameters(p:long=1); T | invoke f(['p'])`, true},
		{"invoke function name only", `declare query_parameters(f:long=1); T | invoke f(p)`, false},
		{"invoke member selector", `declare query_parameters(p:long=1); T | invoke f(Payload.p)`, false},
		{"invoke literal property selector", `declare query_parameters(p:long=1); T | invoke f(Payload['p'])`, false},
		{"invoke named argument label", `declare query_parameters(p:long=1); let f=(x:long){T}; T | invoke f(p=1)`, false},
		{"invoke exact-case let shadow", `declare query_parameters(p:long=1); let p=1; T | invoke f(p)`, false},
		{"invoke uppercase let does not shadow lowercase parameter", `declare query_parameters(p:long=1); let P=1; T | invoke f(p)`, true},
		{"invoke argument bound to function formal", `declare query_parameters(p:long=1); let f=(T:(X:long), p:long){T | invoke g(p)}; T | invoke f(1)`, false},
		{"invoke argument bound to named function formal", `declare query_parameters(p:long=1); let f=(p:long){T | invoke g(x=p)}; T | invoke f(1)`, false},
		{"function captures outer let alias", `declare query_parameters(p:long=1); let p=2; let f=(x:long){T | invoke g(p)}; T | invoke f(1)`, false},
		{"later let does not shadow earlier function body", `declare query_parameters(p:long=1); let f=(x:long){T | invoke g(p)}; let p=2; T | invoke f(1)`, true},
		{"function free parameter in dynamic selector", `declare query_parameters(p:long=1); let f=(x:long){T | where Payload[p]==1}; T | invoke f(1)`, true},
		{"function formal shadows dynamic selector", `declare query_parameters(p:long=1); let f=(p:long){T | where Payload[p]==1}; T | invoke f(1)`, false},
		{"function literal property selector is not parameter use", `declare query_parameters(p:long=1); let f=(x:long){T | where Payload['p']==1}; T | invoke f(1)`, false},
		{"case-different formal leaves dynamic selector free", `declare query_parameters(p:long=1); let f=(P:long){T | where Payload[p]==1}; T | invoke f(1)`, true},
		{"invoke argument remains free against differently cased formal", `declare query_parameters(p:long=1); let f=(P:long){T | invoke g(p)}; T | invoke f(1)`, true},
		{"free query parameter in function body", `declare query_parameters(p:long=1); let f=(x:long){T | invoke g(p)}; T | invoke f(1)`, true},
		{"invoke property selector", `declare query_parameters(p:long=1); T | invoke f(Payload.p)`, false},
		{"extend property selector", `declare query_parameters(p:long=1); T | extend Z=Payload.p`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if diagnostics := ValidateBatch(tc.query); len(diagnostics) != 0 {
				t.Fatalf("test query should be accepted by pinned syntax validator: %v", diagnostics)
			}
			batch := ParseBatch(tc.query)
			if len(batch.Errors) != 0 || len(batch.Results) != 1 || batch.Results[0].Result == nil {
				t.Fatalf("batch parse failed before query-parameter analysis: %+v", batch)
			}
			span := batch.Results[0].SourceSpan
			wantSource := "T | invoke"
			if strings.Contains(tc.name, "extend") {
				wantSource = "T | extend"
			}
			if wantStart := strings.LastIndex(tc.query, wantSource); span.StartByte != wantStart || tc.query[span.StartByte:span.EndByte] != tc.query[wantStart:] {
				t.Fatalf("invoke source mapping changed: span=%+v query=%q", span, tc.query)
			}
			ambiguous := containsString(batch.Results[0].Result.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld")
			if ambiguous != tc.want {
				t.Fatalf("batch ambiguity=%v want %v: %+v", ambiguous, tc.want, batch.Results[0].Result)
			}
			legacy := ExtractConditions(tc.query)
			legacyAmbiguous := containsString(legacy.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld")
			if legacyAmbiguous != tc.want {
				t.Fatalf("legacy ambiguity=%v want %v: %+v", legacyAmbiguous, tc.want, legacy)
			}
			treeWant := tc.want
			if strings.Contains(tc.query, `; T | invoke f(1)`) {
				// This assertion covers only the executable query's invoke tree;
				// the function body is checked by the separate lexical-scope pass.
				treeWant = false
			}
			assertInvokeArgumentTreeDetection(t, tc.query, treeWant)
		})
	}
	assertInvokeArgumentTreeDetection(t, `declare query_parameters(p:long=1); let f=(p:long){T}; T | invoke f(p=1)`, false)
	assertInvokeArgumentTreeDetection(t, `declare query_parameters(P:long=1); T | invoke f(p)`, false)
}

func TestFunctionBodyParameterDetectionFallsBackOnIncompleteParseAndHonorsBudget(t *testing.T) {
	parameters := map[string]bool{"p": true}
	incomplete := `(x:long){T | invoke g(p);`
	found, complete := functionExpressionReferencesParameters(incomplete, parameters, nil)
	if complete || found || !expressionReferencesAnyParameter(incomplete, parameters, nil) {
		t.Fatalf("incomplete function expression did not preserve conservative fallback: found=%v complete=%v", found, complete)
	}

	limits := defaultParseLimits()
	limits.maxWork = 1
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	deferred := false
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				_, deferred = recovered.(budgetAbort)
			}
		}()
		functionExpressionReferencesParameters(`(x:long){T | invoke g(p)}`, parameters, budget)
	}()
	if !deferred {
		t.Fatal("function-body structural scan did not stop at the work budget")
	}
}

func TestFunctionBodyQueryParameterScopeAndDynamicSelectors(t *testing.T) {
	cases := []struct {
		name       string
		expression string
		want       bool
	}{
		{"formal shadows dynamic index", `(p:long){T | where tostring(Payload[p]) == "x"}`, false},
		{"literal property name is not reference", `(x:long){T | where tostring(Payload['p']) == "x"}`, false},
		{"function local let shadows query parameter", `(x:long){let p=1; T | invoke G(p)}`, false},
		{"function local let shadows in its initializer", `(x:long){let p=p; T | invoke G(p)}`, false},
		{"outer let shadows query parameter capture", `(x:long){T | invoke G(p)}`, false},
		{"free capture in dynamic index remains reference", `(x:long){T | where tostring(Payload[p]) == "x"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			var outer []LetStatement
			if tc.name == "outer let shadows query parameter capture" {
				outer = []LetStatement{{Name: "p", Expression: "2"}}
			}
			got, complete := functionExpressionReferencesParameters(tc.expression, map[string]bool{"p": true}, budget, outer...)
			if !complete || got != tc.want {
				t.Fatalf("structural reference=%v complete=%v want %v", got, complete, tc.want)
			}
		})
	}
}

func assertInvokeArgumentTreeDetection(t *testing.T, query string, want bool) {
	t.Helper()
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	metadata := newKQLNormalizationMetadata(query, budget)
	normalized := normalizeBudgetedMetadata(query, false, budget, metadata)
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(normalized, budget, false, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	parser.AddErrorListener(parserErrors)
	tree := parser.Query()
	if len(lexerErrors.errors) != 0 || len(parserErrors.errors) != 0 || parser.GetCurrentToken() == nil || parser.GetCurrentToken().GetTokenType() != antlr.TokenEOF {
		t.Fatalf("normalized test query did not parse completely: lexer=%v parser=%v normalized=%q", lexerErrors.errors, parserErrors.errors, normalized)
	}
	result := ExtractConditions(query)
	parameters := map[string]bool{"p": true}
	if strings.Contains(query, "query_parameters(f:") {
		parameters = map[string]bool{"f": true}
	} else if strings.Contains(query, "query_parameters(P:") {
		parameters = map[string]bool{"P": true}
	}
	got := normalizedInvokeArgumentsReferenceParameters(tree, metadata.typed, parameters, result.LetStatements, budget)
	if got != want {
		t.Fatalf("invoke AST detection=%v want %v: %q (normalized %q)", got, want, query, normalized)
	}
}
