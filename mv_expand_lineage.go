package kql

import "github.com/antlr4-go/antlr/v4"

const mvExpandCommand = "mv-expand"
const mvExpandLegacyCommand = "mvexpand"

func isMVExpandCommand(command string) bool {
	return command == mvExpandCommand || command == mvExpandLegacyCommand
}

type mvExpandPlan struct {
	command string
	outputs []explicitOutput
	inputs  []mvExpandInput
	index   string
}

type mvExpandInput struct {
	name     string
	computed bool
}

// mvExpandSourceOutputs proves only the retained source's finite direct-column
// inventory. Explicit per-item type tokens remain source metadata, never inferred
// schema or row execution. Admission and public graph validation share this plan.
func mvExpandSourceOutputs(source string, budget *parseBudget) (mvExpandPlan, bool) {
	var plan mvExpandPlan
	tokens := significantKQLTokens(searchTokens(source, budget), budget)
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	kind := func(i, t int) bool { return i >= 0 && i < len(tokens) && tokens[i].GetTokenType() == t }
	name := func(i int) (string, bool) {
		budget.step()
		if kind(i, KQLLexerIDENTIFIER) {
			return tokens[i].GetText(), tokens[i].GetText() != ""
		}
		if kind(i, KQLLexerQUOTED_IDENTIFIER) {
			n, ok := decodedColumnName(tokens[i].GetText(), budget)
			return n, ok && n != ""
		}
		return "", false
	}
	if len(tokens) == 0 || !isMVExpandCommand(tokens[0].GetText()) || !kind(0, KQLLexerMV_EXPAND) && !kind(0, KQLLexerIDENTIFIER) {
		return plan, false
	}
	plan.command = tokens[0].GetText()
	cursor := 1
	legacyBag := false
	if kind(cursor, KQLLexerKIND) || kind(cursor, KQLLexerBAG_EXPANSION) {
		legacyBag = kind(cursor, KQLLexerBAG_EXPANSION)
		if !kind(cursor+1, KQLLexerASSIGN) || !kind(cursor+2, KQLLexerIDENTIFIER) {
			return plan, false
		}
		mode := tokens[cursor+2].GetText()
		if mode != "bag" && mode != "array" {
			return plan, false
		}
		cursor += 3
	}
	if kind(cursor, KQLLexerWITH_ITEMINDEX) {
		if legacyBag || !kind(cursor+1, KQLLexerASSIGN) {
			return plan, false
		}
		index, ok := name(cursor + 2)
		if !ok {
			return plan, false
		}
		plan.index = index
		cursor += 3
	}
	budget.reserveWork(1)
	seen := map[string]bool{}
	for {
		field, ok := name(cursor)
		if !ok {
			return plan, false
		}
		inputName := field
		computed := false
		expression := tokens[cursor].GetText()
		cursor++
		if kind(cursor, KQLLexerASSIGN) {
			var next int
			inputName, expression, next, computed, ok = mvExpandInputExpression(tokens, cursor+1, budget)
			if !ok {
				return plan, false
			}
			cursor = next
		}
		if seen[field] {
			return plan, false
		}
		budget.reserveWork(1)
		seen[field] = true
		budget.reserveMetadataStrings(0, field, expression)
		plan.outputs = appendTemporary(plan.outputs, budget, explicitOutput{field: field, kind: "assignment", expression: expression})
		plan.inputs = appendTemporary(plan.inputs, budget, mvExpandInput{name: inputName, computed: computed})
		if kind(cursor, KQLLexerTO) {
			if !kind(cursor+1, KQLLexerTYPEOF) || !kind(cursor+2, KQLLexerLPAREN) || cursor+3 >= len(tokens) || !constructorScalarType(tokens[cursor+3].GetText()) || !kind(cursor+4, KQLLexerRPAREN) {
				return plan, false
			}
			plan.outputs[len(plan.outputs)-1].declaredType = tokens[cursor+3].GetText()
			budget.reserveMetadataStrings(0, tokens[cursor+3].GetText())
			cursor += 5
		}
		if !kind(cursor, KQLLexerCOMMA) {
			break
		}
		cursor++
	}
	if kind(cursor, KQLLexerLIMIT) {
		if !kind(cursor+1, KQLLexerINT_NUMBER) {
			return plan, false
		}
		// Check source shape without machine-width conversion or a backend bound.
		positive := false
		for _, digit := range tokens[cursor+1].GetText() {
			budget.step()
			if digit < '0' || digit > '9' {
				return plan, false
			}
			positive = positive || digit != '0'
		}
		if !positive {
			return plan, false
		}
		cursor += 2
	}
	if cursor != len(tokens) {
		return plan, false
	}
	if plan.index != "" {
		if seen[plan.index] {
			return plan, false
		}
		budget.reserveMetadataStrings(0, plan.index)
		plan.outputs = appendTemporary(plan.outputs, budget, explicitOutput{field: plan.index, kind: "assignment"})
	}
	return plan, true
}

// mvExpandInputExpression retains only a direct input column or the bounded
// documented named form todynamic(column). Other computed expressions remain
// opaque until their input provenance can be established independently.
func mvExpandInputExpression(tokens []antlr.Token, start int, budget *parseBudget) (name, expression string, next int, computed, ok bool) {
	kind := func(i, typ int) bool { return i >= 0 && i < len(tokens) && tokens[i].GetTokenType() == typ }
	columnName := func(i int) (string, bool) {
		if kind(i, KQLLexerIDENTIFIER) {
			return tokens[i].GetText(), tokens[i].GetText() != ""
		}
		if kind(i, KQLLexerQUOTED_IDENTIFIER) {
			return decodedColumnName(tokens[i].GetText(), budget)
		}
		return "", false
	}
	if start < 0 || start >= len(tokens) {
		return "", "", start, false, false
	}
	if kind(start, KQLLexerIDENTIFIER) || kind(start, KQLLexerQUOTED_IDENTIFIER) {
		if start+1 < len(tokens) && kind(start+1, KQLLexerLPAREN) {
			if tokens[start].GetText() != "todynamic" || !kind(start+2, KQLLexerIDENTIFIER) && !kind(start+2, KQLLexerQUOTED_IDENTIFIER) || !kind(start+3, KQLLexerRPAREN) {
				return "", "", start, false, false
			}
			column, valid := columnName(start + 2)
			if !valid || column == "" {
				return "", "", start, false, false
			}
			return column, "todynamic(" + tokens[start+2].GetText() + ")", start + 4, true, true
		}
		column, valid := columnName(start)
		if !valid || column == "" {
			return "", "", start, false, false
		}
		return column, tokens[start].GetText(), start + 1, false, true
	}
	return "", "", start, false, false
}

func (b *kqlDataflowBuilder) planMVExpand(source, inputScope string) ([]explicitOutput, bool) {
	plan, ok := mvExpandSourceOutputs(source, b.budget)
	if !ok {
		return nil, false
	}
	// Every expression reads this exact upstream environment. Publication never
	// makes an earlier sibling alias visible to a later item.
	inputIndex := 0
	for _, out := range plan.outputs {
		b.budget.step()
		if out.expression == "" {
			continue
		}
		if inputIndex >= len(plan.inputs) {
			return nil, false
		}
		input := plan.inputs[inputIndex]
		inputIndex++
		if input.computed {
			scalar, uncertain := b.lexicalScalar("todynamic")
			if scalar || uncertain {
				return nil, false
			}
		}
		kind, scalar, valid := b.explicitReference(input.name, inputScope)
		if !valid || scalar || kind != "passthrough" {
			return nil, false
		}
	}
	if inputIndex != len(plan.inputs) {
		return nil, false
	}
	// An index adds a name; the primary source does not establish overwrite
	// behavior for an existing unexpanded column. Known collisions stay opaque.
	// On an open schema unknown collision absence remains a caller precondition.
	if plan.index != "" {
		ref, declared := b.lookupValueWithDeclaredName(inputScope, plan.index)
		if ref.Kind == "binding" || declared {
			return nil, false
		}
	}
	return plan.outputs, true
}

func validateMVExpandStage(flow *QueryDataflow, stage DataflowStage, scope FieldScope, outputOwners, bindingOwners int, budget *parseBudget) {
	plan, represented := mvExpandSourceOutputs(stage.Source, budget)
	if plan.command != stage.Command || scope.Pipeline != stage.Pipeline || outputOwners != 1 || len(stage.Inputs) != 1 || stage.Inputs[0].QueryPath != "" || scope.ParentID != stage.Inputs[0].ScopeID || scope.Source != "" || scope.Target != nil || scope.SchemaUnknown || len(scope.RemovedFields) != 0 {
		sourceAbort("invalid mv-expand output owner")
	}
	if stage.Effect == "opaque" {
		if flow.Complete || scope.Mode != "opaque" || len(stage.BindingIDs) != 0 || len(scope.BindingIDs) != 0 || bindingOwners != 0 {
			sourceAbort("opaque mv-expand retained output bindings")
		}
		for _, diagnostic := range flow.Diagnostics {
			budget.step()
			if diagnostic.StageID == stage.ID && diagnostic.Code == "unsupported_stage_dataflow" {
				return
			}
		}
		sourceAbort("opaque mv-expand lacks unsupported-stage diagnostic")
	}
	outputs := plan.outputs
	if !represented || stage.Effect != "assign" || scope.Mode != "inherit" || len(stage.BindingIDs) != len(outputs) || len(scope.BindingIDs) != len(outputs) || bindingOwners != len(outputs) {
		sourceAbort("invalid represented mv-expand inventory")
	}
	for _, binding := range flow.Bindings {
		budget.step()
		if binding.StageID != stage.ID {
			continue
		}
		i := binding.Ordinal
		if i < 0 || i >= len(outputs) || stage.BindingIDs[i] != binding.ID || scope.BindingIDs[i] != binding.ID || binding.Kind != "assignment" || binding.Field != outputs[i].field || binding.Expression != outputs[i].expression || binding.InputScopeID != stage.Inputs[0].ScopeID || binding.DeclaredType != outputs[i].declaredType {
			sourceAbort("invalid mv-expand output binding")
		}
	}
}
