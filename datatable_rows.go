package kql

import (
	"context"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// Authored declaration ownership is independent of literal row syntax. Every
// authored declaration parser, including exact recovery, uses this one factory.
// Public/raw NewKQLParser callers retain the default literal-list validation.
func newKQLAuthoredDeclarationParser(stream antlr.TokenStream) *KQLParser {
	parser := NewKQLParser(stream)
	parser.authoredDatatableSource = true
	return parser
}

// Only a committed DATATABLE data position interprets this original token as
// constructor data. Proof tokens never become declaration/source owners.
func validateDatatableRowsToken(parser *KQLParser, token antlr.Token) {
	var budget *parseBudget
	if stream, ok := parser.GetTokenStream().(*budgetTokenStream); ok {
		budget = stream.budget
	}
	if budget == nil {
		var cancel context.CancelFunc
		budget, cancel = newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
	}
	text, authentic := datatableDataTokenText(token, budget)
	if parser.authoredDatatableSource {
		if !authentic {
			sourceAbort("unproved original datatable data extent")
		}
		// Broad lexer tokens can end at an inner bracket. Prove the complete
		// data extent from original source without changing parser ownership.
		input := token.GetInputStream()
		width := input.Size() - token.GetStart()
		if width <= 0 || token.GetStop() >= input.Size() {
			sourceAbort("unproved original datatable data extent")
		}
		if width > budget.limits.maxInputBytes {
			budget.reject("input bytes")
		}
		budget.reserveWork(width)
		suffix := input.GetText(token.GetStart(), input.Size()-1)
		budget.input(suffix)
		if !strings.HasPrefix(suffix, text) {
			sourceAbort("unproved original datatable data extent")
		}
		start, end, tail := membershipConstructorEnd(suffix, 0, false, budget)
		if start != 0 || end < len(text) || end > len(suffix) || tail != end {
			sourceAbort("unproved original datatable data extent")
		}
		return
	}
	if authentic && validDatatableLiteralRows(text, budget) {
		return
	}
	parser.NotifyErrorListeners("invalid datatable literal rows", token, nil)
}

func datatableDataTokenText(token antlr.Token, budget *parseBudget) (string, bool) {
	budget.step()
	if token == nil || token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || token.GetTokenIndex() < 0 || token.GetStart() < 0 || token.GetStop() < token.GetStart() || token.GetInputStream() == nil {
		return "", false
	}
	width := token.GetStop() - token.GetStart() + 1
	if width > budget.limits.maxInputBytes {
		budget.reject("input bytes")
	}
	budget.reserveWork(width)
	text := token.GetInputStream().GetText(token.GetStart(), token.GetStop())
	budget.input(text)
	if len(text) < 2 || text[0] != '[' || text[len(text)-1] != ']' || text != token.GetText() {
		return "", false
	}
	return text, true
}

// This is a raw grammar proof only, never a prerequisite for source columns.
func validDatatableLiteralRows(text string, budget *parseBudget) bool {
	listener := &errorListener{budget: budget}
	stream := preflight(text[1:len(text)-1], budget, true, listener)
	proof := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	proof.RemoveErrorListeners()
	proof.AddErrorListener(listener)
	tree := proof.DatatableRows()
	budget.check()
	return len(listener.errors) == 0 && proof.GetCurrentToken().GetTokenType() == antlr.TokenEOF && constructorSyntaxComplete(tree, budget)
}
