package kql

import "github.com/antlr4-go/antlr/v4"

const (
	makeSeriesBinCallee    = "bin"
	makeSeriesStrcatCallee = "strcat"
)

// makeSeriesGroupInputs adds only complete raw builtin calls to the existing
// arithmetic envelope. The call text remains authored source; these are only
// ordered direct row-field occurrences, not evaluated values.
func makeSeriesGroupInputs(tokens []antlr.Token, first, end int, name func(int) (string, bool), budget *parseBudget) ([]string, string, bool) {
	if end-first < 2 || tokens[first].GetTokenType() != KQLLexerIDENTIFIER || tokens[first+1].GetTokenType() != KQLLexerLPAREN {
		inputs, ok := makeSeriesArithmeticInputs(tokens, first, end, name, budget)
		return inputs, "", ok
	}
	callee := tokens[first].GetText()
	if callee != makeSeriesBinCallee && callee != makeSeriesStrcatCallee {
		return nil, "", false
	}
	if matchingParen(tokens, first+1, budget) != end-1 {
		return nil, "", false
	}
	args, ok := scalarCallArguments(tokens[first:end], 0, budget)
	if !ok || len(args) != 2 {
		return nil, "", false
	}
	if callee == makeSeriesStrcatCallee {
		if len(args[0]) != 1 || args[0][0].GetTokenType() != KQLLexerIDENTIFIER || len(args[1]) != 1 || args[1][0].GetTokenType() != KQLLexerSTRING_LITERAL {
			return nil, "", false
		}
		input, valid := name(first + 2)
		return []string{input}, callee, valid && input != ""
	}
	var inputs []string
	cursor := first + 2
	for _, arg := range args {
		budget.step()
		leaves, valid := makeSeriesArithmeticInputs(tokens, cursor, cursor+len(arg), name, budget)
		if !valid {
			return nil, "", false
		}
		inputs = appendTemporary(inputs, budget, leaves...)
		cursor += len(arg) + 1
	}
	return inputs, callee, true
}
