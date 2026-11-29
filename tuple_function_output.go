package kql

import "github.com/antlr4-go/antlr/v4"

// These scalar functions return TupleSymbol in Microsoft's reference binder:
// https://github.com/microsoft/Kusto-Query-Language/blob/18b93df72dfc77f9bd396e87412fc2ff35a090e2/src/Kusto.Language/Functions.cs
// A single declared name changes only the first member, not the output arity.
// Until member projections/names are represented, the entire owning stage must
// be opaque. Unknown, qualified and case-distinct functions keep their existing
// behavior; this is not a general function/type resolver.
func unrepresentedTupleFunctionOutput(tree antlr.Tree, budget *parseBudget) bool {
	for tree != nil {
		budget.step()
		if call, ok := tree.(IFunctionCallContext); ok {
			if call.Identifier() == nil || call.Identifier().IDENTIFIER() == nil {
				return false
			}
			token := call.Identifier().IDENTIFIER().GetSymbol()
			budget.reserveWork(token.GetStop() - token.GetStart() + 1)
			switch token.GetText() {
			case "array_sort_asc", "array_sort_desc":
				return !singleArraySortOutput(call.ArgumentList(), budget)
			case "series_stats", "series_fft", "series_ifft", "series_fit_poly", "series_fit_line", "series_fit_2lines",
				"series_periods_detect", "series_periods_validate", "series_decompose", "series_decompose_anomalies",
				"series_decompose_forecast":
				// Forecast's public docs describe one array, while the pinned reference
				// reuses the four-member decomposition tuple. Do not invent a schema.
				return true
			default:
				return false
			}
		}
		// Function arguments, arithmetic, member access and indexing are not output
		// expansion: only the result of this direct call reaches the projection.
		tree = kqlTransparentScalarChild(tree, budget)
	}
	return false
}

// Array sort returns one array per array argument, plus an optional final bool.
// One positional argument, or one followed by a Boolean literal, has one output.
// With an unknown final argument its type could be either bool or another array.
func singleArraySortOutput(list IArgumentListContext, budget *parseBudget) bool {
	if list == nil {
		return false
	}
	count := 0
	var last IExpressionContext
	for _, child := range list.GetChildren() {
		budget.step()
		arg, ok := child.(IArgumentContext)
		if !ok {
			continue
		}
		if arg.ASSIGN() != nil || arg.Expression() == nil {
			return false
		}
		count++
		if count > 2 {
			return false
		}
		last = arg.Expression()
	}
	if count == 1 {
		return true
	}
	if count != 2 {
		return false
	}
	var tree antlr.Tree = last
	for tree != nil {
		budget.step()
		if literal, ok := tree.(ILiteralContext); ok {
			return literal.BooleanLiteral() != nil
		}
		tree = kqlTransparentScalarChild(tree, budget)
	}
	return false
}
