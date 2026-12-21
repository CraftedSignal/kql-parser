package kql

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

const invalidDatatableExtent = "unproved original datatable data extent"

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
	authentic = authentic && token.GetTokenIndex() >= 0
	if parser.authoredDatatableSource {
		if !authentic {
			sourceAbort(invalidDatatableExtent)
		}
		originalDatatableDataExtent(token, text, budget, nil)
		return
	}
	if authentic && validDatatableLiteralRows(text, budget) {
		return
	}
	parser.NotifyErrorListeners("invalid datatable literal rows", token, nil)
}

func datatableDataTokenText(token antlr.Token, budget *parseBudget) (string, bool) {
	budget.step()
	if token == nil || token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || token.GetStart() < 0 || token.GetStop() < token.GetStart() || token.GetInputStream() == nil || token.GetStop() >= token.GetInputStream().Size() {
		return "", false
	}

	text := constructorInputText(token.GetInputStream(), token.GetStart(), token.GetStop(), budget)
	tokenText := constructorTextRead(token.GetInputStream(), token.GetStart(), token.GetStop(), budget, token.GetText)
	if len(text) < 2 || text[0] != '[' || text[len(text)-1] != ']' || text != tokenText {
		return "", false
	}

	return text, true
}

// One original-source extent owner for unpublished lexer output and published
// parser tokens. Index/role admission remains each caller's responsibility.
func originalDatatableDataExtent(token antlr.Token, prefix string, budget *parseBudget, observe func(int)) int {
	end, _, _ := originalDatatableDataExtentPositions(token, prefix, budget, observe)
	return end
}

func originalDatatableDataExtentPositions(token antlr.Token, prefix string, budget *parseBudget, observe func(int)) (int, int, int) {
	input := token.GetInputStream()
	var suffix string
	byteStart := -1
	if owned, ok := input.(*budgetCharStream); ok && owned.sourceOwned {
		lo, _ := kqlRuneSpanToBytes(owned.original, token.GetStart(), token.GetStart(), budget)
		if lo < 0 {
			sourceAbort(invalidDatatableExtent)
		}
		byteStart = lo
		suffix = owned.original[lo:]
	} else {
		suffix = constructorInputText(input, token.GetStart(), input.Size()-1, budget)
	}
	if !strings.HasPrefix(suffix, prefix) {
		sourceAbort(invalidDatatableExtent)
	}
	start, end := membershipConstructorDataObserved(suffix, 0, budget, observe)
	if start != 0 || end < len(prefix) || end > len(suffix) {
		sourceAbort(invalidDatatableExtent)
	}
	// Original prefix authentication already establishes this native rune endpoint.
	if end == len(prefix) {
		return token.GetStop() + 1, byteStart, byteStart + end
	}
	budget.reserveWork(end)
	width := utf8.RuneCountInString(suffix[:end])
	if width > input.Size()-token.GetStart() {
		sourceAbort(invalidDatatableExtent)
	}
	return token.GetStart() + width, byteStart, byteStart + end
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
