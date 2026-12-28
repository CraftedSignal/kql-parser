package kql

import (
	"regexp"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// ScalarPredicate is a complete, unevaluated row-filter predicate. Text is
// the exact normalized input slice for ordinary scalars. Inline tabular
// membership and capped has-list predicates preserve the original authored
// predicate atom instead. Negated applies an enclosing boolean NOT;
// operator-internal !in remains in Text.
// Consumers must preserve it or explicitly reject unsupported scalar filters.
// ScalarTabularInput is shared by scalar and opaque search dependency links.
type ScalarTabularInput struct {
	InvocationID      string           `json:"invocation_id"`
	Resolution        string           `json:"resolution"`
	ColumnAlternative *FieldBindingRef `json:"column_alternative,omitempty"`
	OperandOrdinal    int              `json:"operand_ordinal"`
	ColumnOrdinal     int              `json:"column_ordinal"`
}

type ScalarPredicate struct {
	TabularInputs []ScalarTabularInput   `json:"tabular_inputs,omitempty"`
	RelativeTime  *RelativeTimePredicate `json:"relative_time,omitempty"`
	EnvironmentID string                 `json:"environment_id,omitempty"`
	StageID       string                 `json:"stage_id,omitempty"`
	InputScopeID  string                 `json:"input_scope_id,omitempty"`
	Text          string                 `json:"text"`
	Negated       bool                   `json:"negated,omitempty"`
	PipeStage     int                    `json:"pipe_stage"`
	Pipeline      int                    `json:"pipeline"`
}

type kqlOperand struct {
	text               string
	reference, literal bool
	rhs                *Operand
}

// Classify syntax, never a float approximation or a field-name guess. In
// particular INT_NUMBER is a literal even though identifier accepts it too.
func recognizeKQLOperand(tree antlr.Tree, budgets ...*parseBudget) kqlOperand {
	budget := suppliedBudget(budgets)
	budget.step()

	switch ctx := tree.(type) {
	case ILiteralContext:
		text := kqlSourceText(ctx, budget)
		return kqlOperand{text: ctx.GetText(), literal: true, rhs: literalKQLOperand(ctx.GetStart().GetTokenType(), text)}
	case IIdentifierContext:
		text := ctx.GetText()
		if numericToken.MatchString(text) {
			return kqlOperand{text: text, literal: true, rhs: &Operand{Kind: OperandNumber, Source: text, Value: text}}
		}
		if text == "true" || text == "false" {
			return kqlOperand{text: text, literal: true, rhs: &Operand{Kind: OperandBool, Source: text, Value: text}}
		}
		return kqlOperand{text: text, reference: true, rhs: &Operand{Kind: OperandField, Source: text, Value: text}}
	case IPrimaryExpressionContext:
		if token := ctx.QUOTED_IDENTIFIER(); token != nil {
			return kqlOperand{text: decodeKQLIdentifier(token.GetText(), budget), reference: true, rhs: &Operand{Kind: OperandField, Source: token.GetText(), Value: decodeKQLIdentifier(token.GetText(), budget)}}
		}
	case IUnaryExpressionContext:
		if ctx.MINUS() != nil || ctx.PLUS() != nil {
			child := recognizeKQLOperand(ctx.UnaryExpression(), budget)
			if child.literal && child.rhs != nil && (child.rhs.Kind == OperandNumber || child.rhs.Kind == OperandTyped && child.rhs.Type == "timespan") {
				child.text = kqlSourceText(ctx, budget)
				if child.rhs != nil {
					copy := *child.rhs
					copy.Source = child.text
					if copy.Kind == OperandNumber {
						copy.Value = child.text
					}
					child.rhs = &copy
				}
				return child
			}
			return kqlOperand{}
		}
	case IPostfixExpressionContext:
		if len(ctx.AllPostfixOperator()) > 0 {
			if base := recognizeKQLOperand(ctx.PrimaryExpression(), budget); base.reference && isValidFieldName(ctx.GetText()) {
				return kqlOperand{text: ctx.GetText(), reference: true, rhs: &Operand{Kind: OperandField, Source: kqlSourceText(ctx, budget), Value: ctx.GetText()}}
			}
			return kqlOperand{}
		}
	case IFunctionCallContext:
		text := kqlSourceText(ctx, budget)
		name := ""
		if ctx.Identifier() != nil {
			// Type keywords have exact spellings; differently cased names may
			// resolve to stored functions and must remain opaque scalar syntax.
			name = ctx.Identifier().GetText()
		}
		switch name {
		case "int", "long", "real", "double", "decimal", "bool", "boolean", "string", "datetime", "date", "timespan", "time", "guid", "dynamic":
			if args := ctx.ArgumentList(); args != nil && len(args.AllArgument()) == 1 {
				argument := args.AllArgument()[0]
				if argument.ASSIGN() != nil || argument.Expression() == nil {
					return kqlOperand{}
				}
				// These documented real literals have identifier-shaped payloads,
				// but nan and signed inf do not refer to query columns here.
				if name == "real" {
					switch argument.Expression().GetText() {
					case "nan", "+inf", "-inf":
						return kqlOperand{text: text, literal: true, rhs: &Operand{Kind: OperandTyped, Source: text, Type: name}}
					}
				}
				if child := recognizeKQLOperand(argument.Expression(), budget); child.literal && child.rhs != nil {
					return kqlOperand{text: text, literal: true, rhs: &Operand{Kind: OperandTyped, Source: text, Type: name, Items: []Operand{*child.rhs}}}
				}
			}
		}
		return kqlOperand{}
	}
	if child := kqlTransparentScalarChild(tree, budget); child != nil {
		operand := recognizeKQLOperand(child, budget)
		if operand.rhs != nil {
			ctx, parentOK := tree.(antlr.ParserRuleContext)
			childCtx, childOK := child.(antlr.ParserRuleContext)
			if parentOK && childOK && ctx.GetStart() != nil && ctx.GetStop() != nil && ctx.GetStart() != childCtx.GetStart() {
				copy := *operand.rhs
				copy.Source = kqlSourceText(ctx, budget)
				if copy.Kind == OperandNumber {
					copy.Value = copy.Source
				}
				operand.rhs = &copy
			}
		}
		return operand
	}
	return kqlOperand{}
}

var numericToken = regexp.MustCompile(`(?i)^(?:0x[0-9a-f]+|(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:e[+-]?[0-9]+)?[lm]?)$`)
var numericPrefix = regexp.MustCompile(`(?i)^(?:0x[0-9a-f]+|(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:e[+-]?[0-9]+)?[lm]?)`)

func decodeKQLIdentifier(text string, budgets ...*parseBudget) string {
	budget := suppliedBudget(budgets)
	budget.step()

	if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
		if value, valid := decodedColumnName(text, budget); valid {
			return value
		}
		body := text[1 : len(text)-1]
		if quotedIdentityPrefix(body) {
			sourceAbort("unsupported quoted field identity literal")
		}
		text = body
	}
	return text
}

// Shared by extraction and expression building: only a reference compared
// with a reference or literal becomes a Condition. Everything else stays scalar.
func kqlComparisonOperands(ctx IComparisonExpressionContext, budgets ...*parseBudget) (kqlOperand, string, kqlOperand, bool) {
	budget := suppliedBudget(budgets)
	budget.step()

	values := ctx.AllAdditiveExpression()
	if len(values) != 2 {
		return kqlOperand{}, "", kqlOperand{}, false
	}
	op := ""
	if ctx.ComparisonOperator() != nil {
		op = ctx.ComparisonOperator().GetText()
	} else if ctx.StringOperator() != nil {
		op = ctx.StringOperator().GetText()
		if ctx.StringOperator().MATCHES_REGEX() != nil {
			// Whitespace inside the multi-word token is trivia, not operator identity.
			op = "matches regex"
		}
	} else {
		return kqlOperand{}, "", kqlOperand{}, false
	}
	left, right := recognizeKQLOperand(values[0], budget), recognizeKQLOperand(values[1], budget)
	if !left.reference && left.literal && right.reference && ctx.ComparisonOperator() != nil {
		left, right = right, left
		switch op {
		case "<":
			op = ">"
		case "<=":
			op = ">="
		case ">":
			op = "<"
		case ">=":
			op = "<="
		}
	}
	return left, op, right, left.reference && (right.reference || right.literal)
}

func kqlSourceText(ctx antlr.ParserRuleContext, budgets ...*parseBudget) string {
	text, _ := kqlSourceTextWithStatus(ctx, suppliedBudget(budgets))
	return text
}

// kqlSourceTextWithStatus reports a source-backed invalid interval separately
// from absent tokens, missing streams and otherwise empty text.
func kqlSourceTextWithStatus(ctx antlr.ParserRuleContext, budget *parseBudget) (string, bool) {
	budget.step()
	if ctx == nil {
		return "", false
	}

	start, stop := ctx.GetStart(), ctx.GetStop()
	if start == nil || stop == nil || start.GetInputStream() == nil {
		return ctx.GetText(), false
	}
	stream := start.GetInputStream()
	first, last := start.GetStart(), stop.GetStop()
	if first < 0 || last < first || first >= stream.Size() || last >= stream.Size() {
		return "", true
	}
	return stream.GetText(first, last), false
}

func equalScalarPredicate(a, b *ScalarPredicate, budget *parseBudget) bool {
	budget.step()
	if a == nil || b == nil {
		return a == b
	}
	if a.EnvironmentID != b.EnvironmentID || a.StageID != b.StageID || a.InputScopeID != b.InputScopeID || a.Text != b.Text || a.Negated != b.Negated || a.PipeStage != b.PipeStage || a.Pipeline != b.Pipeline || len(a.TabularInputs) != len(b.TabularInputs) {
		return false
	}
	if !equalRelativeTimePredicate(a.RelativeTime, b.RelativeTime, budget) {
		return false
	}
	return equalPredicateTabularInputs(a.TabularInputs, b.TabularInputs, budget)
}

func cloneScalarPredicate(scalar *ScalarPredicate, budgets ...*parseBudget) *ScalarPredicate {
	budget := suppliedBudget(budgets)
	budget.step()

	if scalar == nil {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(0, scalar.StageID, scalar.InputScopeID, scalar.EnvironmentID)
	copy := *scalar
	copy.TabularInputs = clonePredicateTabularInputs(scalar.TabularInputs, budget)
	copy.RelativeTime = cloneRelativeTimePredicate(scalar.RelativeTime, budget)
	return &copy
}

func kqlContainsLetReference(tree antlr.Tree, names map[string]bool, budgets ...*parseBudget) bool {
	budget := suppliedBudget(budgets)
	return kqlContainsLetReferenceWithIdentity(tree, names, budget, func(ctx antlr.ParserRuleContext) string { return decodeKQLIdentifier(ctx.GetText(), budget) })
}

// Authored identity keeps normalized compound references in the same lexical
// namespace as their declarations. It never searches string-literal contents.
func kqlContainsLetReferenceWithIdentity(tree antlr.Tree, names map[string]bool, budget *parseBudget, identity func(antlr.ParserRuleContext) string) bool {
	budget.step()
	if len(names) == 0 {
		return false
	}
	if primary, ok := tree.(IPrimaryExpressionContext); ok && primary.QUOTED_IDENTIFIER() != nil && names[identity(primary)] {
		return true
	}
	if identifier, ok := tree.(IIdentifierContext); ok && names[identity(identifier)] {
		return true
	}
	for i := 0; i < tree.GetChildCount(); i++ {
		budget.step()
		if kqlContainsLetReferenceWithIdentity(tree.GetChild(i), names, budget, identity) {
			return true
		}
	}
	return false
}

// A parenthesized boolean group is transparent; function arguments and
// arithmetic containing expressions are not boolean groups.
func groupedKQLExpression(tree antlr.Tree, budgets ...*parseBudget) IExpressionContext {
	budget := suppliedBudget(budgets)
	budget.step()

	for tree != nil {
		budget.step()
		tree = kqlTransparentScalarChild(tree, budget)
		if expression, ok := tree.(IExpressionContext); ok {
			return expression
		}
	}
	return nil
}

func containsScalarExpression(expression *ConditionExpression, budgets ...*parseBudget) bool {
	budget := suppliedBudget(budgets)
	budget.step()

	if expression == nil {
		return false
	}
	if expression.Operator == BooleanScalar || expression.Operator == BooleanSearch {
		return true
	}
	for _, child := range expression.Children {
		budget.step()
		if containsScalarExpression(child, budget) {
			return true
		}
	}
	return false
}

// Field types are unavailable without a schema. Keep ranges opaque whenever
// datetime/datetime/timespan remains a possible overload, while definite
// numeric and timespan starts or numeric/datetime ends retain ordinary bounds.
func kqlBetweenMayUseDurationEnd(low, high kqlOperand) bool {
	isType := func(operand kqlOperand, names ...string) bool {
		if operand.rhs == nil || operand.rhs.Kind != OperandTyped {
			return false
		}
		for _, name := range names {
			if operand.rhs.Type == name {
				return true
			}
		}
		return false
	}
	return (low.reference || isType(low, "datetime", "date")) &&
		(high.reference || isType(high, "timespan", "time"))
}

// Predicate link metadata is shared by scalar and opaque search predicates.
func equalPredicateTabularInputs(a, b []ScalarTabularInput, budget *parseBudget) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		budget.step()
		left, right := a[i], b[i]
		if left.InvocationID != right.InvocationID || left.OperandOrdinal != right.OperandOrdinal || left.ColumnOrdinal != right.ColumnOrdinal || left.Resolution != right.Resolution || (left.ColumnAlternative == nil) != (right.ColumnAlternative == nil) || left.ColumnAlternative != nil && *left.ColumnAlternative != *right.ColumnAlternative {
			return false
		}
	}
	return true
}
func clonePredicateTabularInputs(inputs []ScalarTabularInput, budget *parseBudget) []ScalarTabularInput {
	if len(inputs) == 0 {
		return nil
	}
	budget.reserveOutput(len(inputs))
	copy := append([]ScalarTabularInput(nil), inputs...)
	for i, input := range copy {
		budget.step()
		budget.reserveMetadataStrings(0, input.InvocationID, input.Resolution)
		copy[i].ColumnAlternative = cloneFieldBindingRef(input.ColumnAlternative, budget)
	}
	return copy
}
