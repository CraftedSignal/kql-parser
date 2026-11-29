package kql

import (
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft TokenParser's exact allowlist is true/True/TRUE and
// false/False/FALSE; literals must end at an identifier boundary.
func TestBooleanLiteralSpellingsInSharedLexer(t *testing.T) {
	for _, text := range []string{"true", "True", "TRUE", "false", "False", "FALSE"} {
		lexer := NewKQLLexer(antlr.NewInputStream(text))
		token := lexer.NextToken()
		want := KQLLexerTRUE
		if text[0] == 'f' || text[0] == 'F' {
			want = KQLLexerFALSE
		}
		if token.GetTokenType() != want || token.GetText() != text {
			t.Errorf("%s: token=%v text=%s", text, token.GetTokenType(), token.GetText())
		}
	}
	for _, text := range []string{"tRuE", "fAlSe", "TRUEvalue", "False_flag", "TRUE1"} {
		if tok := NewKQLLexer(antlr.NewInputStream(text)).NextToken(); tok.GetTokenType() != KQLLexerIDENTIFIER {
			t.Errorf("identifier %s became %v", text, tok.GetTokenType())
		}
	}
}

func TestBooleanLiteralSpellingsAcrossPublicAPIs(t *testing.T) {
	for _, literal := range []string{"true", "True", "TRUE", "false", "False", "FALSE"} {
		for _, fixture := range []struct {
			query, source, binding string
		}{
			{`T | where Flag == ` + literal, literal, ""},
			{`T | where ` + literal + ` == Flag`, literal, ""},
			{`T | where Flag == (` + literal + `)`, "(" + literal + ")", ""},
			{`let allowed=` + literal + `; T | where Flag == allowed`, literal, "allowed"},
		} {
			check := func(api string, conditions []Condition, errors []string) {
				if len(errors) != 0 || len(conditions) != 1 {
					t.Errorf("%s %s: errors=%v conditions=%+v", api, fixture.query, errors, conditions)
					return
				}
				c := conditions[0]
				if c.Field != "Flag" || c.ValueReference != "" || c.RHS == nil || c.RHS.Kind != OperandBool || c.RHS.Source != fixture.source || c.RHS.Value != literal || c.RHS.Binding != fixture.binding {
					t.Errorf("%s %s: %+v rhs=%+v", api, fixture.query, c, c.RHS)
				}
			}
			for api, r := range namedPredicateParseAPIs(fixture.query) {
				check(api, r.Conditions, r.Errors)
			}
			for api, r := range namedPredicateSemanticAPIs(fixture.query) {
				check(api, r.Conditions, r.Errors)
			}
		}
	}
}

func TestBooleanListsConstructorsAndIdentifierControls(t *testing.T) {
	for _, fixture := range []struct {
		query string
		count int
	}{{`T | where Flag in (TRUE, False)`, 2}, {`let allowed=TRUE; T | where Flag in (allowed)`, 1}} {
		for api, r := range booleanLiteralCaseViews(fixture.query) {
			if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil || len(r.Conditions[0].RHS.Items) != fixture.count {
				t.Errorf("%s list %s: %+v", api, fixture.query, r)
				continue
			}
			for _, item := range r.Conditions[0].RHS.Items {
				if item.Kind != OperandBool {
					t.Errorf("%s list item: %+v", api, item)
				}
			}
		}
	}
	for _, query := range []string{`T | where Flag == bool(TRUE)`, `T | where Flag == boolean(False)`} {
		for api, r := range booleanLiteralCaseViews(query) {
			if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil || len(r.Conditions[0].RHS.Items) != 1 || r.Conditions[0].RHS.Items[0].Kind != OperandBool {
				t.Errorf("%s constructor %s: %+v", api, query, r)
			}
		}
	}
	for _, field := range []string{"tRuE", "fAlSe", "TRUEvalue", "['TRUE']", "['False']"} {
		q := `T | where Flag == ` + field
		for api, r := range booleanLiteralCaseViews(q) {
			if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].ValueReference == "" || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Kind != OperandField {
				t.Errorf("%s identifier %s: %+v", api, q, r)
			}
		}
	}
	for _, query := range []string{`T | where Flag == (TRUE and FALSE)`, `T | where Flag == (not(TRUE))`} {
		for api, r := range booleanLiteralCaseViews(query) {
			if len(r.Errors) != 0 || len(r.Conditions) != 0 || r.Scalars != 1 {
				t.Errorf("%s computed %s: %+v", api, query, r)
			}
		}
	}
}

type booleanLiteralCaseView struct {
	Conditions []Condition
	Errors     []string
	Scalars    int
}

func booleanLiteralCaseViews(query string) map[string]booleanLiteralCaseView {
	views := map[string]booleanLiteralCaseView{}
	for api, r := range namedPredicateParseAPIs(query) {
		views[api] = booleanLiteralCaseView{r.Conditions, r.Errors, len(scalarLeaves(r.Expression))}
	}
	var count func(*SemanticExpression) int
	count = func(e *SemanticExpression) int {
		if e == nil {
			return 0
		}
		n := 0
		if e.Scalar != nil {
			n++
		}
		for _, child := range e.Children {
			n += count(child)
		}
		return n
	}
	for api, r := range namedPredicateSemanticAPIs(query) {
		views[api] = booleanLiteralCaseView{r.Conditions, r.Errors, count(r.Expression)}
	}
	return views
}
