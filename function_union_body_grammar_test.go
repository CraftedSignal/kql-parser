package kql

import (
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Syntax fixtures checked with Microsoft's Kusto.Language syntax parser.
// https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions
func TestNativeFinalUnionFunctionBody(t *testing.T) {
	for _, q := range []string{
		`let F=(){union Hidden,Other}; F()`,
		`let F=(){let x=1; union kind=outer Hidden,Other | where X==x;}; F()`,
		`let V=view(){union (Hidden | where X==1),Other}; V`,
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
			if errs := Validate(q); len(errs) > 0 {
				t.Errorf("validation: %v", errs)
			}
		})
	}
}

func TestNativeFinalUnionFunctionBodyRejectsIncompleteOperands(t *testing.T) {
	for _, q := range []string{`let F=(){union Hidden,}; F()`, `let F=(){union Hidden,Other | where}; F()`} {
		p := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
		listener := &errorListener{}
		p.RemoveErrorListeners()
		p.AddErrorListener(listener)
		p.Query()
		if len(listener.errors) == 0 {
			t.Errorf("accepted incomplete union body: %s", q)
		}
	}
}
