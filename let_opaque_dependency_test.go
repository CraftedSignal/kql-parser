package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestOpaqueLetDependencyCannotPublishCompleteExpression(t *testing.T) {
	tests := []string{
		`let count=T|where Y==2; let Rows=(count)[abc]; Rows|where X==1`,
		`let count=T|where Y==2; let Rows=f(count); Rows|where X==1`,
		`let count=T|where Y==2; let Rows=count.foo; Rows|where X==1`,

		`let Hidden=T|where Y==2; let Rows=database("db").U|join ((Hidden)[abc]) on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|lookup ((Hidden)[abc]) on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|union (Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; union Hidden.foo,U|where X==1`,
		`let Hidden=T|where Y==2; U|join Hidden.foo on K|where X==1`,
		`let Hidden=T|where Y==2; U|lookup Hidden.foo on K|where X==1`,
		`let Hidden=T|where Y==2; let Rows=union Hidden.foo,U; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f(Hidden); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=Hidden.foo; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Alias=Rows; Alias|where X==1`,
		`let Hidden=T|where Y==2; let Rows=materialize((Hidden)[abc]); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; U|join (Rows) on K|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; union Rows,U|where X==1`,
	}
	for _, name := range []string{"count", "where", "on", "by", "asc", "kind", "string", "true", "123", "123abc", "1m", "project-away"} {
		for _, body := range []string{"(%s)[abc]", "f(%s)", "%s.foo"} {
			// Bare numeric function arguments are literals, rather than names.
			if (name == "123" || name == "1m" || name == "true") && body == "f(%s)" {
				continue
			}
			tests = append(tests, "let ['"+name+"']=T|where Y==2; let Rows="+fmt.Sprintf(body, name)+"; Rows|where X==1")
		}
	}

	for _, body := range []string{`database("db").U|join ((count)[abc]) on K`, `database("db").U|lookup ((count)[abc]) on K`, `database("db").U|union (count)[abc]`} {
		tests = append(tests, "let count=T|where Y==2; let Rows="+body+"; Rows|where X==1")
	}

	tests = append(tests, `let ['_123abc']=T|where Y==2; let Rows=(123abc)[x]; Rows|where X==1`)

	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			result := ExtractConditions(query)
			if result.Expression != nil || !result.ExpressionIncomplete || !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("unsupported dependency published complete expression: expression=%+v incomplete=%v errors=%v", result.Expression, result.ExpressionIncomplete, result.Errors)
			}
			if containsConditionField(result.Conditions, "Y") {
				t.Fatalf("guessed dependency predicate ownership: %+v", result.Conditions)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var decoded ParseResult
			if err = json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.Expression != nil || !decoded.ExpressionIncomplete || !containsString(decoded.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("JSON lost uncertainty: %+v", decoded)
			}
			semantic := AnalyzeQuery(query)
			if semantic.Expression != nil || !semantic.ExpressionIncomplete || !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("semantic conversion lost uncertainty: %+v", semantic)
			}
		})
	}
}

func TestOpaqueLetDependencyOnlyAffectsReachableBindings(t *testing.T) {
	tests := []string{
		`let Hidden=T|where Y==2; let Rows=datatable(Hidden:int)[1]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=datatable(X:string)["Hidden"]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=cluster("c").database("db").Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|join (database("db").Hidden)[abc] on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|lookup (database("db").Hidden)[abc] on K; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=database("db").U|union (database("db").Hidden)[abc]; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=other.Hidden; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=Hidden(1); Rows|where X==1`,
		`let Rows=datatable(X:int)[1,2]; Rows|where X==1`,
		`let Rows=externaldata(X:int)["https://example.invalid/data"]; let Alias=materialize(Rows); Alias|where X==1`,
		`let N=2; let Rows=f(N); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f("Hidden"); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=f(1 /* Hidden */); Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; U|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Rows=U; Rows|where X==1`,
		`let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let rows=U; rows|where X==1`,
		`let Rows=U; let Alias=Rows; let Rows=(T)[abc]; Alias|where X==1`,
		`let N=2; let Names=dynamic(["a","b"]); U|where X==N and Name in (Names)`,
		`let Rows=U; let Alias=materialize(Rows); Alias|where X==1`,
	}
	for _, name := range []string{"count", "123", "1m", "true", "project-away"} {
		for _, body := range []string{`datatable(X:string)["VALUE"]`, `database("db").VALUE`, `other.VALUE`, `VALUE(1)`, `f("VALUE")`} {
			tests = append(tests, "let ['"+name+"']=T|where Y==2; let Rows="+strings.ReplaceAll(body, "VALUE", name)+"; Rows|where X==1")
		}
	}
	for _, body := range []string{"f(123)", "f(1m)", "f(true)", "f(null)", "f((123))[abc]", "(U|count)[abc]", "(U|project-away A)[abc]"} {
		tests = append(tests, "let ['123']=T|where Y==2; let ['1m']=T|where Y==2; let ['true']=T|where Y==2; let ['null']=T|where Y==2; let count=T|where Y==2; let ['project-away']=T|where Y==2; let Rows="+body+"; Rows|where X==1")
	}

	for _, test := range []struct{ name, body string }{
		{"on", "(U|join V on K)[abc]"},
		{"by", "(U|summarize N=count() by K)[abc]"},
		{"asc", "(U|sort by K asc)[abc]"},
		{"kind", "(U|join kind=inner V on K)[abc]"},
		{"string", "f(typeof(string))"},
	} {
		tests = append(tests, "let ['"+test.name+"']=T|where Y==2; let Rows="+test.body+"; Rows|where X==1")
	}

	tests = append(tests, "let Rows="+strings.Repeat("(", 12)+"U"+strings.Repeat("|extend K=1", 50)+strings.Repeat(")", 12)+"[abc]; Rows|where X==1")
	tests = append(tests, "let ['extend']=T|where Y==2; let Rows="+strings.Repeat("(", 12)+"U"+strings.Repeat("|extend K=1", 50)+strings.Repeat(")", 12)+"[abc]; Rows|where X==1")
	tests = append(tests, `let abc=T|where Y==2; let Rows=(123abc)[x]; Rows|where X==1`)

	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			result := ExtractConditions(query)
			if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("unused/shadowed body or supported alias tainted expression: %+v", result)
			}
			if containsConditionField(result.Conditions, "Y") {
				t.Fatalf("unreachable predicate leaked: %+v", result.Conditions)
			}
		})
	}
}

func TestOpaqueLetDependencyUsesSharedBudgetAndCancellation(t *testing.T) {
	query := `let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; let Alias=Rows; Alias|where X==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 50
	for _, result := range []*ParseResult{ExtractConditionsContext(ctx, query), extractConditionsContext(context.Background(), query, limits)} {
		if len(result.Errors) == 0 || len(result.Conditions) != 0 || result.Expression != nil {
			t.Fatalf("aborted parse exposed partial graph: %+v", result)
		}
		if !strings.Contains(strings.Join(result.Errors, " "), "context canceled") && !strings.Contains(strings.Join(result.Errors, " "), "work budget") {
			t.Fatalf("missing abort reason: %v", result.Errors)
		}
	}
}

func TestFilteredIndexedLetRetainsExplicitUnownedCandidate(t *testing.T) {
	query := `let Rows=(DB | where Y==2)[abc]; let Alias=Rows; Alias | where X==1`
	result := ExtractConditions(query)
	if result.Expression != nil || !result.ExpressionIncomplete || !containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("indexed declaration lost uncertainty: %+v", result)
	}
	found := false
	for _, condition := range result.Conditions {
		if condition.Field == "Y" {
			found = true
			if condition.Pipeline != -1 || condition.StageID != "" || condition.InputScopeID != "" {
				t.Fatalf("indexed declaration acquired invented ownership: %+v", condition)
			}
		}
		if condition.Field == "X" && (condition.StageID == "" || condition.InputScopeID == "") {
			t.Fatalf("root predicate lost native ownership: %+v", condition)
		}
	}
	if !found {
		t.Fatalf("declaration candidate silently disappeared: %+v", result.Conditions)
	}
	if result.Dataflow == nil || result.Dataflow.Complete {
		t.Fatalf("indexed output claimed complete lineage: %+v", result.Dataflow)
	}
}

func TestOpaqueLetSyntaxProbesDoNotMultiplyTokenBudget(t *testing.T) {
	for _, base := range []string{"U|summarize X=count() by K", "(U|summarize X=count() by K)[abc]"} {
		nested := base
		for i := 0; i < 12; i++ {
			nested = "(" + nested + ")" + strings.Repeat("|extend K=1", 4)
		}
		for _, body := range []string{nested, "U" + strings.Repeat("|extend K=1", 70) + "|summarize X=count() by K"} {
			query := "let ['by']=T|where Y==2; let Rows=(" + body + ")[abc]; Rows|where X==1"
			result := ExtractConditions(query)
			if !containsConditionField(result.Conditions, "X") {
				t.Fatalf("optional proof prevented root extraction: %+v", result)
			}

			for _, err := range result.Errors {
				if strings.Contains(err, "parser limit exceeded") {
					t.Fatalf("optional probes exhausted budget: %s", err)
				}
			}
			if result.ExpressionIncomplete {
				t.Fatalf("proven syntax tainted root: %+v", result)
			}

			if result.ExpressionIncomplete && (result.Expression != nil || !containsString(result.Errors, portableLetPredicateScopeNote)) {
				t.Fatalf("inconsistent uncertainty: %+v", result)
			}
		}
	}
}

func TestOpaqueLetSyntaxProofPreservesAuthoredTokenIndices(t *testing.T) {
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	stream := preflight(`(U|join V on K)[abc]`, budget, false, &errorListener{budget: budget})
	tokens := stream.GetAllTokens()
	indices := make([]int, len(tokens))
	candidates := make(map[int]bool)
	onOffset := -1
	for at, token := range tokens {
		indices[at] = token.GetTokenIndex()
		if token.GetText() == "on" {
			candidates[at] = true
			onOffset = token.GetStart()
		}
	}
	beforeTokens := budget.tokens
	syntax := opaqueLetSyntaxTokens(tokens, candidates, budget)
	if budget.tokens != beforeTokens {
		t.Fatal("syntax proof charged authored tokens twice")
	}
	if !syntax[onOffset] {
		t.Fatal("join syntax role was not proven")
	}
	for at, token := range tokens {
		if token.GetTokenIndex() != indices[at] {
			t.Fatalf("syntax proof mutated token %d index: got %d want %d", at, token.GetTokenIndex(), indices[at])
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 500
	limited, cancelLimited := newParseBudget(context.Background(), limits)
	defer cancelLimited()
	if result := opaqueLetSyntaxTokens(tokens, candidates, limited); result != nil {
		t.Fatalf("capped proof leaked partial syntax evidence: %v", result)
	}
	if limited.work == 0 || limited.work > limits.maxWork/8 {
		t.Fatalf("proof escaped its work cap: %d", limited.work)
	}

}

func TestOpaqueLetFunctionBodySyntaxProof(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		wantLet          bool
	}{
		{"complete-body", `(Tab:(v:long)){let ['let']=Tab; ['let']}`, true},
		{"quoted-keyword-reference", `(Tab:(v:long)){['let']}`, false},
		{"malformed-body", `(Tab:(v:long)){let ['let']=; ['let']}`, false},
		{"trailing-expression", `(Tab:(v:long)){let Q=Tab; Q} + X`, false},
		{"client-parameter-body", `(Tab:(v:long)){Tab}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			tokens := preflight(tc.expression, budget, false, &errorListener{budget: budget}).GetAllTokens()
			candidates := make(map[int]bool)
			for at, token := range tokens {
				if token.GetText() == "let" || token.GetText() == "['let']" {
					candidates[at] = true
				}
			}
			syntax := opaqueLetSyntaxTokens(tokens, candidates, budget)
			foundLet := false
			for _, token := range tokens {
				if token.GetText() == "let" && syntax[token.GetStart()] {
					foundLet = true
				}
				if token.GetText() == "['let']" && syntax[token.GetStart()] {
					t.Fatal("quoted binding identity classified as syntax")
				}
			}
			if foundLet != tc.wantLet {
				t.Fatalf("LET syntax=%t, want %t", foundLet, tc.wantLet)
			}
		})
	}
}
