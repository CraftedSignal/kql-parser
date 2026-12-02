package kql

import "github.com/antlr4-go/antlr/v4"

// The extraction lexer also accepts legacy bare bracket selectors. A binding
// name must contain a complete Kusto bracket-quoted string instead.
func validateQuotedLetBinding(parser *KQLParser, name antlr.TerminalNode) {
	if name == nil {
		return
	}
	var budget *parseBudget
	if stream, ok := parser.GetTokenStream().(*budgetTokenStream); ok {
		budget = stream.budget
	}
	if _, valid := decodedColumnName(name.GetText(), budget); !valid {
		parser.NotifyErrorListeners("invalid quoted column name in let binding", name.GetSymbol(), nil)
	}
}
