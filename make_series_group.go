package kql

import "github.com/antlr4-go/antlr/v4"

const makeSeriesBinCallee = "bin"

// makeSeriesGroupInputs adds only a complete raw builtin bin call to the
// existing arithmetic envelope. Both arguments retain ordered row occurrences;
// neither the callee nor numerical atoms are row inputs or evaluated values.
func makeSeriesGroupInputs(tokens []antlr.Token, first, end int, name func(int) (string, bool), budget *parseBudget) ([]string, bool, bool) {
	if end-first < 2 || tokens[first].GetTokenType() != KQLLexerIDENTIFIER || tokens[first].GetText() != makeSeriesBinCallee || tokens[first+1].GetTokenType() != KQLLexerLPAREN {
		inputs, ok := makeSeriesArithmeticInputs(tokens, first, end, name, budget)
		return inputs, false, ok
	}
	if matchingParen(tokens, first+1, budget) != end-1 {
		return nil, false, false
	}
	args, ok := scalarCallArguments(tokens[first:end], 0, budget)
	if !ok || len(args) != 2 {
		return nil, false, false
	}
	var inputs []string
	cursor := first + 2
	for _, arg := range args {
		budget.step()
		leaves, valid := makeSeriesArithmeticInputs(tokens, cursor, cursor+len(arg), name, budget)
		if !valid {
			return nil, false, false
		}
		inputs = appendTemporary(inputs, budget, leaves...)
		cursor += len(arg) + 1
	}
	return inputs, true, true
}
