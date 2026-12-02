package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// normalizedInvokeArgumentsReferenceParameters recognizes scalar references in
// invoke's argument expressions. It walks the existing parser tree and uses
// typed source provenance for dynamic subscripts rewritten during normalization.
// Only a complete, unrecovered parse is authoritative.
func normalizedInvokeArgumentsReferenceParameters(tree antlr.Tree, typed *typedProtection, parameters map[string]bool, lets []LetStatement, budget *parseBudget) bool {
	if tree == nil {
		return false
	}
	shadowed := make(map[string]bool, len(lets))
	for _, let := range lets {
		budget.step()
		shadowed[let.Name] = true
	}
	walker := invokeParameterReferenceWalker{parameters: parameters, shadowed: shadowed, typed: typed, budget: budget}
	return walker.walk(tree)
}

type invokeParameterReferenceWalker struct {
	parameters map[string]bool
	shadowed   map[string]bool
	typed      *typedProtection
	budget     *parseBudget
}

func (w *invokeParameterReferenceWalker) step() {
	if w.budget != nil {
		w.budget.step()
	}
}

func (w *invokeParameterReferenceWalker) walk(tree antlr.Tree) bool {
	if tree == nil {
		return false
	}
	w.step()
	if invoke, ok := tree.(IInvokeOperatorContext); ok {
		if call := invoke.FunctionCall(); call != nil && call.ArgumentList() != nil {
			for _, argument := range call.ArgumentList().AllArgument() {
				w.step()
				// Argument labels are sibling identifiers on ArgumentContext;
				// only the Expression subtree can contain a scalar name reference.
				if argument.Expression() != nil && (w.expression(argument.Expression()) || w.opaqueBracketExpressionReferences(argument.Expression())) {
					return true
				}
			}
		}
	}
	for i := 0; i < tree.GetChildCount(); i++ {
		if w.walk(tree.GetChild(i)) {
			return true
		}
	}
	return false
}

func (w *invokeParameterReferenceWalker) opaqueBracketExpressionReferences(expression antlr.ParserRuleContext) bool {
	if w.typed == nil || expression == nil || expression.GetStart() == nil || expression.GetStop() == nil {
		return false
	}
	start, stop := expression.GetStart().GetStart(), expression.GetStop().GetStop()
	for i := sort.SearchInts(w.typed.starts, start); i < len(w.typed.starts) && w.typed.starts[i] <= stop; i++ {
		w.step()
		at := w.typed.starts[i]
		origin := w.typed.byStart[at]
		if origin.bracketReference && bracketExpressionReferencesParameters(origin.source, w.parameters, w.shadowed, w.budget) {
			return true
		}
	}
	return false
}

func bracketExpressionReferencesParameters(source string, parameters, shadowed map[string]bool, budget *parseBudget) bool {
	if len(source) < 2 || source[0] != '[' || source[len(source)-1] != ']' {
		return false
	}
	inner := source[1 : len(source)-1]
	lexerErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	stream := preflight(inner, budget, false, lexerErrors)
	if len(lexerErrors.errors) != 0 {
		return false
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parseErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	parser.AddErrorListener(parseErrors)
	expression := parser.Expression()
	if len(parseErrors.errors) != 0 || parser.GetCurrentToken() == nil || parser.GetCurrentToken().GetTokenType() != antlr.TokenEOF {
		return false
	}
	walker := invokeParameterReferenceWalker{parameters: parameters, shadowed: shadowed, budget: budget}
	return walker.expression(expression)
}

func (w *invokeParameterReferenceWalker) expression(tree antlr.Tree) bool {
	if tree == nil {
		return false
	}
	w.step()
	if primary, ok := tree.(IPrimaryExpressionContext); ok {
		name := ""
		if primary.Identifier() != nil {
			name = primary.Identifier().GetText()
		} else if quoted := primary.QUOTED_IDENTIFIER(); quoted != nil {
			name = strings.Trim(quoted.GetText(), "[]'\"")
		}
		if name != "" && w.parameters[name] && !w.shadowed[name] {
			return true
		}
	}
	for i := 0; i < tree.GetChildCount(); i++ {
		if w.expression(tree.GetChild(i)) {
			return true
		}
	}
	return false
}
