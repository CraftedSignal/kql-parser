package kql

import "github.com/antlr4-go/antlr/v4"

// makeSeriesArithmeticInputs authenticates one complete arithmetic token span,
// retaining field occurrences in authored order. It does not evaluate operators,
// literal ranges, precedence, types or values. Calls and other expression forms
// cannot pass the operand/operator alternation, even inside parentheses.
func makeSeriesArithmeticInputs(tokens []antlr.Token, first, end int, name func(int) (string, bool), budget *parseBudget) ([]string, bool) {
	var inputs []string
	operand, depth := true, 0
	for i := first; i < end; i++ {
		budget.step()
		kind := tokens[i].GetTokenType()
		if operand {
			switch kind {
			case KQLLexerPLUS, KQLLexerMINUS:
				continue
			case KQLLexerLPAREN:
				depth++
				continue
			case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER:
				input, ok := name(i)
				if !ok || input == "" {
					return nil, false
				}
				budget.reserveMetadataStrings(0, input)
				inputs = appendTemporary(inputs, budget, input)
			case KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerHEX_NUMBER:
			default:
				return nil, false
			}
			operand = false
			continue
		}
		switch kind {
		case KQLLexerPLUS, KQLLexerMINUS, KQLLexerSTAR, KQLLexerSLASH, KQLLexerPERCENT:
			operand = true
		case KQLLexerRPAREN:
			if depth == 0 {
				return nil, false
			}
			depth--
		default:
			return nil, false
		}
	}
	return inputs, !operand && depth == 0
}
