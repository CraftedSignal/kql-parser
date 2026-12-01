package kql

import "github.com/antlr4-go/antlr/v4"

// Join keys are roles in a conjunction, not proof of output schema. Preserve
// authored order within each public list and keep the two qualified sides paired.
type joinConditionKeys struct{ common, left, right []string }

func collectJoinConditionKeys(ctx IJoinConditionContext, budget *parseBudget, identities ...func(antlr.Tree) (string, bool)) (joinConditionKeys, bool) {
	var keys joinConditionKeys
	if ctx == nil || ctx.Expression() != nil {
		return keys, false
	}
	var visit func(IJoinAttributeContext) bool
	visit = func(attribute IJoinAttributeContext) bool {
		budget.step()
		budget.reserveWork(attribute.GetChildCount())
		children := attribute.AllJoinAttribute()
		if len(children) > 0 {
			for _, child := range children {
				if !visit(child) {
					return false
				}
			}
			return true
		}
		var names [2]string
		count := 0
		for _, child := range attribute.GetChildren() {
			budget.step()
			isName := false
			switch name := child.(type) {
			case IIdentifierContext:
				isName = true
			case antlr.TerminalNode:
				isName = name.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER
			}
			if !isName {
				continue
			}
			if count == len(names) {
				return false
			}
			identity := func(node antlr.Tree) (string, bool) { return nativeJoinKeyIdentity(node, budget) }
			if len(identities) > 0 {
				identity = identities[0]
			}
			name, valid := identity(child)
			if !valid {
				return false
			}
			names[count] = name
			count++
		}
		if len(attribute.AllDOLLAR()) == 2 && count == 2 {
			left, right := names[0], names[1]
			budget.reserveMetadataStrings(2, left, right)
			keys.left = append(keys.left, left)
			keys.right = append(keys.right, right)
		} else if len(attribute.AllDOLLAR()) == 0 && count == 1 {
			name := names[0]
			budget.reserveMetadataStrings(1, name)
			keys.common = append(keys.common, name)
		} else {
			return false
		}
		return true
	}
	budget.step()
	budget.reserveWork(ctx.GetChildCount())
	attributes := ctx.AllJoinAttribute()
	if len(attributes) == 0 {
		return keys, false
	}
	for _, attribute := range attributes {
		if !visit(attribute) {
			return joinConditionKeys{}, false
		}
	}
	return keys, true
}

// Check only this ON subtree and its immediate continuation: an unrelated later
// recovery does not erase independently parsed keys. Error nodes reject local
// recovery; a non-boundary continuation rejects a prematurely recovered prefix.
func joinConditionSyntaxIntact(ctx IJoinConditionContext, budget *parseBudget) bool {
	if ctx == nil || ctx.GetStop() == nil {
		return false
	}
	var intact func(antlr.Tree) bool
	intact = func(node antlr.Tree) bool {
		budget.step()
		if _, bad := node.(antlr.ErrorNode); bad {
			return false
		}
		// ANTLR can abandon a grouped rule at a pipe without attaching an
		// ErrorNode. Require both authored delimiters rather than accepting
		// the successfully parsed equality prefix inside that failed group.
		if attribute, ok := node.(IJoinAttributeContext); ok && attribute.LPAREN() != nil {
			close := attribute.RPAREN()
			if close == nil || close.GetSymbol().GetTokenIndex() < 0 || close.GetSymbol().GetTokenIndex() <= attribute.LPAREN().GetSymbol().GetTokenIndex() {
				return false
			}
		}
		for _, child := range node.GetChildren() {
			if !intact(child) {
				return false
			}
		}
		return true
	}
	if !intact(ctx) {
		return false
	}
	stream := ctx.GetParser().GetTokenStream()
	for at := ctx.GetStop().GetTokenIndex() + 1; at < stream.Size(); at++ {
		budget.step()
		token := stream.Get(at)
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerPIPE, KQLLexerRPAREN, KQLLexerSEMICOLON, antlr.TokenEOF:
			return true
		default:
			return false
		}
	}
	return false
}
