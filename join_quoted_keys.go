package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// A lexical $left/$right qualifier followed by a quoted name is a join-side
// column selector. A mapped space keeps native tokens intact through generic
// dynamic-access normalization; literals and comments cannot introduce the role.
func normalizeJoinQuotedSelectorTrivia(query string, budget *parseBudget, recorder *kqlSourceRecorder) string {
	if !strings.Contains(query, "$") || !strings.Contains(query, "[") {
		return query
	}
	tokens := searchTokens(query, budget)
	var previous [3]int
	count := 0
	var offsets []int
	var out strings.Builder
	last := 0
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if kind == KQLLexerQUOTED_IDENTIFIER && count >= 3 && previous[0] == KQLLexerDOLLAR && (previous[1] == KQLLexerLEFT || previous[1] == KQLLexerRIGHT) && previous[2] == KQLLexerDOT {
			if offsets == nil {
				offsets = newKQLRuneByteIndex(query, budget)
			}
			at := offsets[token.GetStart()]
			if at > 0 && query[at-1] == '.' {
				budget.reserveWork(at - last + 1)
				out.WriteString(query[last:at])
				out.WriteByte(' ')
				recordKQLInsertion(recorder, at, " ", "")
				last = at
			}
		}
		previous[0], previous[1], previous[2] = previous[1], previous[2], kind
		count++
	}
	if last == 0 {
		return query
	}
	budget.reserveWork(len(query) - last)
	out.WriteString(query[last:])
	return finishKQLRecorded(query, out.String(), recorder)
}

func nativeJoinKeyIdentity(node antlr.Tree, budget *parseBudget) (string, bool) {
	switch name := node.(type) {
	case IIdentifierContext:
		return decodeKQLIdentifier(name.GetText(), budget), true
	case antlr.TerminalNode:
		if name.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
			decoded, valid := decodedColumnName(name.GetText(), budget)
			return decoded, valid && decoded != ""
		}
	}
	return "", false
}

func (e *conditionExtractor) joinKeyIdentity(node antlr.Tree) (string, bool) {
	if name, ok := node.(IIdentifierContext); ok {
		if e.sourceOwners != nil {
			if source, found := e.sourceOwners.authoredContext(name, e.budget); found && strings.HasPrefix(source, "[") {
				decoded, valid := decodedColumnName(source, e.budget)
				return decoded, valid && decoded != ""
			}
		}
		return e.authoredIdentifier(name), true
	}
	if quoted, ok := node.(antlr.TerminalNode); ok && quoted.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
		if e.sourceOwners == nil {
			return "", false
		}
		source, found := e.sourceOwners.authoredToken(quoted.GetSymbol(), e.budget)
		if !found {
			return "", false
		}
		decoded, valid := decodedColumnName(source, e.budget)
		return decoded, valid && decoded != ""
	}
	return "", false
}
