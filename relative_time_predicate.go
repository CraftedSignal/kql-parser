package kql

import "github.com/antlr4-go/antlr/v4"

// RelativeTimeForm identifies one bounded native KQL filter shape.
type RelativeTimeForm string

const (
	RelativeTimeAfterAgo      RelativeTimeForm = "after_ago"
	RelativeTimeBetweenAgoNow RelativeTimeForm = "between_ago_now"
)

// RelativeTimePredicate is syntax evidence attached to an opaque scalar leaf.
// It does not prove a query-wide window, schema type, or backend evaluation.
type RelativeTimePredicate struct {
	Form          RelativeTimeForm `json:"form"`
	Field         string           `json:"field"`
	FieldBinding  *FieldBindingRef `json:"field_binding,omitempty"`
	Operator      string           `json:"operator"`
	Duration      Operand          `json:"duration"`
	DurationTicks string           `json:"duration_ticks,omitempty"`
}

func recognizeRelativeTimePredicate(ctx IComparisonExpressionContext, binding *kqlBindingContext, rootScopeKnown bool, budget *parseBudget) *RelativeTimePredicate {
	budget.step()
	if ctx == nil || binding == nil && !rootScopeKnown || len(ctx.AllAdditiveExpression()) < 2 {
		return nil
	}
	additive := ctx.AllAdditiveExpression()
	left := recognizeKQLOperand(additive[0], budget)
	if !left.reference || left.rhs == nil || left.rhs.Kind != OperandField {
		return nil
	}
	var fact *RelativeTimePredicate
	if ctx.ComparisonOperator() != nil && len(additive) == 2 {
		op := ctx.ComparisonOperator().GetText()
		if op != ">" && op != ">=" {
			return nil
		}
		ago := directRelativeCall(additive[1], "ago", 1, binding, budget)
		if ago == nil {
			return nil
		}
		duration, durationTicks := relativeDuration(ago.ArgumentList().Argument(0).Expression(), budget)
		if duration == nil {
			return nil
		}
		fact = &RelativeTimePredicate{Form: RelativeTimeAfterAgo, Field: left.rhs.Value, Operator: op, Duration: *duration, DurationTicks: durationTicks}
	} else if ctx.BETWEEN() != nil && len(additive) == 3 {
		ago := directRelativeCall(additive[1], "ago", 1, binding, budget)
		now := directRelativeCall(additive[2], "now", 0, binding, budget)
		if ago == nil || now == nil {
			return nil
		}
		duration, durationTicks := relativeDuration(ago.ArgumentList().Argument(0).Expression(), budget)
		if duration == nil {
			return nil
		}
		fact = &RelativeTimePredicate{Form: RelativeTimeBetweenAgoNow, Field: left.rhs.Value, Operator: "between", Duration: *duration, DurationTicks: durationTicks}
	} else {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(0, string(fact.Form), fact.Field, fact.Operator, fact.Duration.Source, fact.Duration.Value, fact.Duration.Type, fact.DurationTicks)
	return fact
}

func directRelativeCall(tree antlr.Tree, name string, arity int, binding *kqlBindingContext, budget *parseBudget) IFunctionCallContext {
	budget.step()
	for tree != nil {
		if call, ok := tree.(IFunctionCallContext); ok {
			if call.Identifier() == nil || call.Identifier().GetText() != name || call.QUOTED_IDENTIFIER() != nil || call.BuiltinFunction() != nil || call.DynamicCallContent() != nil {
				return nil
			}
			args := call.ArgumentList()
			if arity == 0 {
				if args != nil && len(args.AllArgument()) != 0 {
					return nil
				}
			} else if args == nil || len(args.AllArgument()) != arity {
				return nil
			} else {
				for _, arg := range args.AllArgument() {
					budget.step()
					if arg.ASSIGN() != nil || arg.Expression() == nil {
						return nil
					}
				}
			}
			callee := scalarBodyName(call.Identifier().GetStart(), budget)
			if binding != nil {
				if _, _, found := scalarSubqueryLookupScope(binding.locals, callee, budget); found {
					return nil
				}
				if _, _, found := scalarSubqueryLookupScope(binding.env, callee, budget); found {
					return nil
				}
			}
			return call
		}
		tree = kqlTransparentScalarChild(tree, budget)
	}
	return nil
}

func relativeDuration(expression IExpressionContext, budget *parseBudget) (*Operand, string) {
	budget.step()
	if expression == nil {
		return nil, ""
	}
	operand := recognizeKQLOperand(expression, budget)
	if operand.rhs == nil || !operand.literal || operand.rhs.Kind != OperandTyped || operand.rhs.Type != "timespan" {
		return nil, ""
	}
	literal := directTimespanShort(expression, budget)
	if literal == nil {
		return nil, ""
	}
	return operand.rhs, exactDurationTicks(literal.GetText(), budget)
}

func directTimespanShort(tree antlr.Tree, budget *parseBudget) antlr.Token {
	budget.step()
	if literal, ok := tree.(ILiteralContext); ok {
		if start := literal.GetStart(); start != nil && start.GetTokenType() == KQLLexerTIMESPAN_SHORT {
			return start
		}
		return nil
	}
	child := kqlTransparentScalarChild(tree, budget)
	if child == nil {
		return nil
	}
	return directTimespanShort(child, budget)
}

func equalRelativeTimePredicate(a, b *RelativeTimePredicate, budget *parseBudget) bool {
	budget.step()
	if a == nil || b == nil {
		return a == b
	}
	return a.Form == b.Form && a.Field == b.Field && fieldBindingIdentity(a.FieldBinding) == fieldBindingIdentity(b.FieldBinding) && a.Operator == b.Operator && a.DurationTicks == b.DurationTicks && equalDirectTimespanOperand(&a.Duration, &b.Duration, budget)
}

func equalDirectTimespanOperand(a, b *Operand, budget *parseBudget) bool {
	budget.step()
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Source != b.Source || a.Value != b.Value || a.Type != b.Type || a.Binding != b.Binding || len(a.Items) != len(b.Items) || a.FieldBinding != nil || b.FieldBinding != nil {
		return false
	}
	for i := range a.Items {
		budget.step()
		if !equalDirectTimespanOperand(&a.Items[i], &b.Items[i], budget) {
			return false
		}
	}
	return true
}

func cloneRelativeTimePredicate(fact *RelativeTimePredicate, budget *parseBudget) *RelativeTimePredicate {
	budget.step()
	if fact == nil {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(0, string(fact.Form), fact.Field, fact.Operator, fact.DurationTicks)
	copy := *fact
	copy.FieldBinding = cloneFieldBindingRef(fact.FieldBinding, budget)
	if duration := cloneOperand(&fact.Duration, budget); duration != nil {
		copy.Duration = *duration
	}
	return &copy
}
