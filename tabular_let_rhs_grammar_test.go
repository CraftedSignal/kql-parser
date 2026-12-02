package kql

import (
	"context"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// The Kusto.Language syntax oracle accepts each unparenthesized tabular RHS.
func TestNativeTabularLetRHS(t *testing.T) {
	for _, q := range []string{
		`let x=T | take 1; x`,
		`let x=union T,U; x`,
		`let x=print a=1; x`,
		`let x=range n from 1 to 3 step 1; x`,
	} {
		t.Run(q, func(t *testing.T) {
			parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
			listener := &errorListener{}
			parser.RemoveErrorListeners()
			parser.AddErrorListener(listener)
			tree := parser.Query()
			if len(listener.errors) > 0 {
				t.Fatalf("native syntax: %v", listener.errors)
			}
			if len(tree.AllStatement()) != 1 || (tree.Statement(0).LetStatement().TabularExpression() == nil && tree.Statement(0).LetStatement().UnionOperator() == nil) {
				t.Fatalf("missing tabular declaration context: %s", tree.ToStringTree(parser.RuleNames, parser))
			}
			for _, errs := range [][]string{Validate(q), ValidateContext(context.Background(), q), ExtractConditions(q).Errors, AnalyzeQuery(q).Errors} {
				if len(errs) > 0 {
					t.Errorf("public API errors: %v", errs)
				}
			}
		})
	}
}

func TestNativeTabularLetRHSRejectsIncompletePipeline(t *testing.T) {
	for _, q := range []string{`let x=T | where ; x`, `let x=| take 1; x`} {
		parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
		listener := &errorListener{}
		parser.RemoveErrorListeners()
		parser.AddErrorListener(listener)
		parser.Query()
		if len(listener.errors) == 0 {
			t.Errorf("accepted incomplete tabular let: %s", q)
		}
	}
}
