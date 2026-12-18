package kql

import "github.com/antlr4-go/antlr/v4"

// Construction and retained-text validation accept the same direct native role.
// Descendant comparisons in function arguments/selectors are not SearchAtoms.
func directSearchBindingOperand(ctx *ComparisonExpressionContext, budget *parseBudget) IExpressionContext {
	budget.step()
	if ctx == nil || ctx.HAS_ANY() == nil || ctx.ExpressionList() == nil {
		return nil
	}
	if _, direct := ctx.GetParent().(*SearchAtomContext); !direct {
		return nil
	}
	var operand IExpressionContext
	for _, child := range ctx.ExpressionList().GetChildren() {
		budget.step()
		if expression, ok := child.(IExpressionContext); ok {
			if operand != nil {
				return nil
			}
			operand = expression
		}
	}
	return operand
}

func barePredicateBindingOperand(tokens []antlr.Token, budget *parseBudget) []antlr.Token {
	tokens = significantKQLTokens(tokens, budget)
	for len(tokens) > 1 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingParen(tokens, 0, budget) == len(tokens)-1 {
		tokens = tokens[1 : len(tokens)-1]
	}
	if len(tokens) != 1 || !isKQLNameToken(tokens[0]) {
		return nil
	}
	return tokens
}

// This is structural parsing of already-counted retained source within the same
// request, not another extraction/evaluation session. The existing preflight and
// token stream retain shared work, cancellation, input, nesting and token bounds.
func nativeSearchBindingRoles(text string, budget *parseBudget) map[AuthoredSourceSpan]antlr.Token {
	budget.reserveWork(len(text))
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(text, budget, false, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{budget: budget}
	parser.AddErrorListener(parserErrors)
	tree := parser.SearchPredicate()
	if len(lexerErrors.errors) > 0 || len(parserErrors.errors) > 0 || tree == nil || parser.GetCurrentToken() == nil || parser.GetCurrentToken().GetTokenType() != antlr.TokenEOF {
		sourceAbort("retained search predicate lacks complete native syntax")
	}
	positions := newKQLRuneByteIndex(text, budget)
	tokens := stream.GetAllTokens()
	budget.reserveMetadata(1, 0)
	roles := map[AuthoredSourceSpan]antlr.Token{}
	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		budget.step()
		// Nested searches own separate predicates and are not this owner's roles.
		if _, nested := node.(*SearchOperatorContext); nested {
			return
		}
		if comparison, ok := node.(*ComparisonExpressionContext); ok {
			if operand := directSearchBindingOperand(comparison, budget); operand != nil {
				start, end := operand.GetStart().GetTokenIndex(), operand.GetStop().GetTokenIndex()
				if start < 0 || end < start || end >= len(tokens) {
					sourceAbort("invalid native search operand interval")
				}
				if bare := barePredicateBindingOperand(tokens[start:end+1], budget); len(bare) == 1 {
					token := bare[0]
					a, z := token.GetStart(), token.GetStop()+1
					if a < 0 || z >= len(positions) {
						sourceAbort("invalid native search operand coordinates")
					}
					span := AuthoredSourceSpan{StartByte: positions[a], EndByte: positions[z]}
					if _, exists := roles[span]; exists {
						sourceAbort("duplicate native search operand occurrence")
					}
					budget.reserveMetadata(1, 0)
					roles[span] = token
				}
			}
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(tree)
	return roles
}
