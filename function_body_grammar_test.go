package kql

import (
	"context"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Syntax fixtures checked against Microsoft's Kusto.Language parser.
func TestNativeFunctionBodyForms(t *testing.T) {
	for _, q := range []string{
		`let f=(){}; T`,
		`let f=(){1}; T`,
		`let f=(){1;}; T`,
		`let f=(){let x=1; x+1}; T`,
		`let f=(){let t=T | take 1; t}; T`,
		`let f=(t:(a:string), v:long=1){t | take v}; T`,
		`let f=(t:(*)){t}; T`,
		`let f=(){let g=(x:long){x+1}; g(2)}; T`,
	} {
		t.Run(q, func(t *testing.T) {
			lexer := NewKQLLexer(antlr.NewInputStream(q))
			parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
			listener := &errorListener{}
			parser.RemoveErrorListeners()
			parser.AddErrorListener(listener)
			parser.Query()
			if len(listener.errors) > 0 {
				t.Fatalf("native syntax: %v", listener.errors)
			}
			if errs := Validate(q); len(errs) > 0 {
				t.Fatalf("public validation: %v", errs)
			}
			if errs := ValidateContext(context.Background(), q); len(errs) > 0 {
				t.Fatalf("public validation: %v", errs)
			}
		})
	}
}

func TestNativeFunctionBodyRejectsMalformedStructure(t *testing.T) {
	for _, q := range []string{
		`let f=(){let x=1 x+1}; T`,
		`let f=(){1 2}; T`,
		`let f=(){let x=; x}; T`,
		`let f=(t:(a:)){t}; T`,
	} {
		t.Run(q, func(t *testing.T) {
			lexer := NewKQLLexer(antlr.NewInputStream(q))
			parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
			listener := &errorListener{}
			parser.RemoveErrorListeners()
			parser.AddErrorListener(listener)
			parser.Query()
			if len(listener.errors) == 0 {
				t.Fatal("malformed function body accepted")
			}
		})
	}
}
