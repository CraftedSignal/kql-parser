package kql

import (
	"context"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft documents bracket-escaped let names, including reserved words.
// https://learn.microsoft.com/en-us/kusto/query/let-statement
// Each fixture is also accepted by Kusto.Language's syntax parser.
func TestNativeQuotedLetBindingForms(t *testing.T) {
	for _, q := range []string{
		`let ['threshold']=1; T | where A>['threshold']`,
		`let ["My-Table"]=T | take 1; ["My-Table"]`,
		`let ['F']=(){Hidden | where A==1}; ['F']`,
		`let ['V']=view(){let ['local-x']=1; Hidden | where A==['local-x']}; ['V']`,
		`let F=(){let ['local-x']=1; ['local-x']+1}; T`,
		`let ['where']=1; T`,
	} {
		t.Run(q, func(t *testing.T) {
			p := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
			listener := &errorListener{}
			p.RemoveErrorListeners()
			p.AddErrorListener(listener)
			p.Query()
			if len(listener.errors) > 0 {
				t.Fatalf("native syntax: %v", listener.errors)
			}
			for _, errs := range [][]string{Validate(q), ValidateContext(context.Background(), q)} {
				if len(errs) > 0 {
					t.Errorf("validation: %v", errs)
				}
			}
		})
	}
}

func TestNativeQuotedLetRejectsInvalidBindingNames(t *testing.T) {
	for _, q := range []string{`let [name]=1; T`, `let ['bad\q']=1; T`, `let F=(){let [name]=1; Hidden}; F()`} {
		p := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
		listener := &errorListener{}
		p.RemoveErrorListeners()
		p.AddErrorListener(listener)
		p.Query()
		if len(listener.errors) == 0 {
			t.Errorf("accepted invalid binding name: %s", q)
		}
	}
}

// Keep generated API compatibility while exposing bracket-quoted names.
var _ func(*LetStatementContext) IIdentifierContext = (*LetStatementContext).Identifier
var _ func(*LetStatementContext) antlr.TerminalNode = (*LetStatementContext).QUOTED_IDENTIFIER
var _ func(*FunctionBodyLetContext) IIdentifierContext = (*FunctionBodyLetContext).Identifier
var _ func(*FunctionBodyLetContext) antlr.TerminalNode = (*FunctionBodyLetContext).QUOTED_IDENTIFIER
