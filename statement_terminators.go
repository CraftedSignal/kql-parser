package kql

import "github.com/antlr4-go/antlr/v4"

// Normalization removes leading let declarations, so detect adjacent authored
// declaration headers before that information disappears. Nesting protects
// function bodies and collection values; lexer tokens protect strings/comments.
func adjacentStatementDeclarations(tokens []antlr.Token, budget *parseBudget) bool {
	depth, previous := 0, antlr.TokenEOF
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if depth == 0 && (kind == KQLLexerLET || kind == KQLLexerSET) && previous != antlr.TokenEOF && previous != KQLLexerSEMICOLON {
			header := 0
			for _, next := range tokens[i+1:] {
				budget.step()
				if next.GetChannel() != antlr.TokenDefaultChannel {
					continue
				}
				if header == 0 {
					// A declaration has a name before its assignment. Do not mistake
					// an expression's keyword-named field followed directly by '='.
					if next.GetTokenType() == KQLLexerASSIGN {
						break
					}
					header++
					continue
				}
				if next.GetTokenType() == KQLLexerASSIGN || (kind == KQLLexerSET && next.GetTokenType() == KQLLexerSEMICOLON) {
					return true
				}
				break
			}
		}
		switch kind {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			depth--
		}
		previous = kind
	}
	return false
}
