package kql

import (
	"context"

	"github.com/antlr4-go/antlr/v4"
)

// The lexer deliberately retains bracketed names as one token. Only a committed
// datatable data position may interpret that original token as a literal list.
// Proof tokens never become declaration or source ownership tokens.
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
	if validDatatableRowsToken(token, budget) {
		return
	}
	if parser.datatableRowFailures == nil {
		parser.datatableRowFailures = make(map[int]bool)
	}
	if token != nil && token.GetTokenIndex() >= 0 {
		budget.reserveMetadata(1, 0)
		parser.datatableRowFailures[token.GetTokenIndex()] = true
	}
	parser.NotifyErrorListeners("invalid datatable literal rows", token, nil)
}

func validDatatableRowsToken(token antlr.Token, budget *parseBudget) bool {
	budget.step()
	if token == nil || token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || token.GetTokenIndex() < 0 || token.GetStart() < 0 || token.GetStop() < token.GetStart() || token.GetInputStream() == nil {
		return false
	}
	width := token.GetStop() - token.GetStart() + 1
	// Bound materialization first. Input and proof work share the caller budget.
	if width > budget.limits.maxInputBytes {
		budget.reject("input bytes")
	}
	budget.reserveWork(width)
	text := token.GetInputStream().GetText(token.GetStart(), token.GetStop())
	budget.input(text)
	if len(text) < 2 || text[0] != '[' || text[len(text)-1] != ']' || text != token.GetText() {
		return false
	}
	listener := &errorListener{budget: budget}
	stream := preflight(text[1:len(text)-1], budget, true, listener)
	proof := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	proof.RemoveErrorListeners()
	proof.AddErrorListener(listener)
	tree := proof.DatatableRows()
	budget.check()
	return len(listener.errors) == 0 && proof.GetCurrentToken().GetTokenType() == antlr.TokenEOF && constructorSyntaxComplete(tree, budget)
}

// Declaration analysis retains failures by original token identity, including
// failures from exact-declaration recovery. No normalized token can confer proof.
func (a *kqlDeclarationAnalysis) recordDatatableRowFailures(parser antlr.Parser, budget *parseBudget) {
	native, ok := parser.(*KQLParser)
	if !ok {
		return
	}
	for index := range native.datatableRowFailures {
		budget.step()
		if a.invalidDatatableRows == nil {
			a.invalidDatatableRows = make(map[int]bool)
		}
		if !a.invalidDatatableRows[index] {
			budget.reserveMetadata(1, 0)
			a.invalidDatatableRows[index] = true
		}
	}
}

func (a *kqlDeclarationAnalysis) hasInvalidDatatableRows(tokens []antlr.Token, budget *parseBudget) bool {
	if len(a.invalidDatatableRows) == 0 {
		return false
	}
	for _, token := range tokens {
		budget.step()
		if a.invalidDatatableRows[token.GetTokenIndex()] {
			return true
		}
	}
	return false
}
