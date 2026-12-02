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
			shadowed := w.shadowedForFunctionScope(invoke)
			argumentWalker := *w
			argumentWalker.shadowed = shadowed
			for _, argument := range call.ArgumentList().AllArgument() {
				w.step()
				// Argument labels are sibling identifiers on ArgumentContext;
				// only the Expression subtree can contain a scalar name reference.
				if argument.Expression() != nil && (argumentWalker.expression(argument.Expression()) || argumentWalker.opaqueBracketExpressionReferences(argument.Expression())) {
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

// Function formals bind names throughout their function body. The body and its
// parameter list are siblings in the grammar, so collect formals from enclosing
// let declarations when inspecting an invoke argument.
func (w *invokeParameterReferenceWalker) shadowedForFunctionScope(tree antlr.Tree) map[string]bool {
	if w.budget != nil {
		w.budget.reserveMetadata(len(w.shadowed), 0)
	}
	shadowed := make(map[string]bool, len(w.shadowed))
	for name := range w.shadowed {
		w.step()
		shadowed[name] = true
	}
	for node := tree.GetParent(); node != nil; node = node.GetParent() {
		w.step()
		if body, ok := node.(IFunctionBodyContext); ok {
			position := -1
			if context, ok := tree.(antlr.ParserRuleContext); ok && context.GetStart() != nil {
				position = context.GetStart().GetTokenIndex()
			}
			for _, local := range body.AllFunctionBodyLet() {
				w.step()
				if position >= 0 && local.GetStart() != nil && local.GetStart().GetTokenIndex() < position {
					name := functionBodyLetName(local)
					if name != "" {
						if w.budget != nil {
							w.budget.reserveMetadata(1, len(name))
						}
						shadowed[name] = true
					}
				}
			}
		}
		var parameters IFunctionParametersContext
		switch function := node.(type) {
		case ILetStatementContext:
			parameters = function.FunctionParameters()
		case IFunctionBodyLetContext:
			parameters = function.FunctionParameters()
		}
		if parameters == nil {
			continue
		}
		for _, parameter := range parameters.AllFunctionParameter() {
			w.step()
			if parameter.Identifier() != nil {
				if w.budget != nil {
					w.budget.reserveMetadata(1, len(parameter.Identifier().GetText()))
				}
				shadowed[parameter.Identifier().GetText()] = true
			}
		}
	}
	return shadowed
}

func functionBodyLetName(local IFunctionBodyLetContext) string {
	if local == nil {
		return ""
	}
	if local.Identifier() != nil {
		return strings.Trim(strings.Trim(local.Identifier().GetText(), "[]"), "'\"")
	}
	if local.QUOTED_IDENTIFIER() != nil {
		return strings.Trim(local.QUOTED_IDENTIFIER().GetText(), "[]'\"")
	}
	return ""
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

func (w *invokeParameterReferenceWalker) functionBodyReferences(tree antlr.Tree) bool {
	return w.functionBodyReferencesInScope(tree, w.shadowed)
}

func (w *invokeParameterReferenceWalker) functionBodyReferencesInScope(tree antlr.Tree, inherited map[string]bool) bool {
	if tree == nil {
		return false
	}
	w.step()
	scope := inherited
	if declaration, ok := tree.(ILetStatementContext); ok && declaration.FunctionParameters() != nil {
		scope = cloneQueryParameterScope(inherited, w.budget)
		addFunctionParameterNames(scope, declaration.FunctionParameters(), w.budget)
	}
	if declaration, ok := tree.(IFunctionBodyLetContext); ok && declaration.FunctionParameters() != nil {
		scope = cloneQueryParameterScope(inherited, w.budget)
		addFunctionParameterNames(scope, declaration.FunctionParameters(), w.budget)
	}
	if body, ok := tree.(IFunctionBodyContext); ok {
		scope = cloneQueryParameterScope(scope, w.budget)
		for i := 0; i < tree.GetChildCount(); i++ {
			child := tree.GetChild(i)
			if local, ok := child.(IFunctionBodyLetContext); ok {
				name := functionBodyLetName(local)
				if name != "" {
					if w.budget != nil {
						w.budget.reserveMetadata(1, len(name))
					}
					scope[name] = true
				}
			}
			if w.functionBodyReferencesInScope(child, scope) {
				return true
			}
		}
		_ = body
		return false
	}
	if expression, ok := tree.(IExpressionContext); ok {
		scoped := *w
		scoped.shadowed = scope
		if scoped.opaqueBracketExpressionReferences(expression) {
			return true
		}
	}
	if primary, ok := tree.(IPrimaryExpressionContext); ok {
		name := ""
		if primary.Identifier() != nil {
			name = primary.Identifier().GetText()
		} else if quoted := primary.QUOTED_IDENTIFIER(); quoted != nil {
			name = strings.Trim(quoted.GetText(), "[]'\"")
		}
		if name != "" && w.parameters[strings.ToLower(name)] && !scope[name] {
			return true
		}
	}
	for i := 0; i < tree.GetChildCount(); i++ {
		if w.functionBodyReferencesInScope(tree.GetChild(i), scope) {
			return true
		}
	}
	return false
}

func cloneQueryParameterScope(source map[string]bool, budget *parseBudget) map[string]bool {
	if budget != nil {
		budget.reserveMetadata(len(source), 0)
	}
	cloned := make(map[string]bool, len(source))
	for name := range source {
		if budget != nil {
			budget.step()
		}
		cloned[name] = true
	}
	return cloned
}

func addFunctionParameterNames(scope map[string]bool, parameters IFunctionParametersContext, budget *parseBudget) {
	if parameters == nil {
		return
	}
	for _, parameter := range parameters.AllFunctionParameter() {
		if budget != nil {
			budget.step()
		}
		if parameter.Identifier() == nil {
			continue
		}
		name := parameter.Identifier().GetText()
		if budget != nil {
			budget.reserveMetadata(1, len(name))
		}
		scope[name] = true
	}
}
