package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

const makeSeriesCommand = "make-series"

// makeSeriesPlan keeps authored metric and per-group field occurrences in order.
// Numeric-only expressions have no leaves; every name is proved before admission.
type makeSeriesPlan struct {
	outputs            []explicitOutput
	callee             string
	metricInputs       []string
	groupInputs        [][]string
	binGroup           bool
	strcatGroup        bool
	tolowerGroup       bool
	toupperGroup       bool
	replaceStringGroup bool
}

// makeSeriesOutputs proves only an authored finite output-name inventory. It
// never evaluates a duration, aggregation, array element, or input schema.
// Reading the original stage, rather than a normalized tree, excludes inserted
// steps. Alternate ranges retain their distinct authored source; no endpoint
// or binning equivalence is inferred. The same plan validates public graphs.
func makeSeriesOutputs(source string, budget *parseBudget) (makeSeriesPlan, bool) {
	var plan makeSeriesPlan
	tokens := significantKQLTokens(searchTokens(source, budget), budget)
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) < 10 {
		return plan, false
	}
	kind := func(i, t int) bool { return i >= 0 && i < len(tokens) && tokens[i].GetTokenType() == t }
	// Boundary atoms are authored source only; zero is allowed without value
	// interpretation. Native datetime literals remain main-syntax-only.
	boundAtom := func(i int, main bool) bool {
		return kind(i, KQLLexerIDENTIFIER) || kind(i, KQLLexerINT_NUMBER) || kind(i, KQLLexerLONG_NUMBER) || kind(i, KQLLexerREAL_NUMBER) || main && kind(i, KQLLexerDATETIME_LITERAL)
	}
	if !kind(0, KQLLexerMAKE_SERIES) || !kind(2, KQLLexerASSIGN) || !kind(4, KQLLexerLPAREN) {
		return plan, false
	}
	// COUNT is accepted only as the count callee. Name slots deliberately keep
	// the existing IDENTIFIER/QUOTED_IDENTIFIER envelope for all aggregates.
	name := func(i int) (string, bool) {
		if !kind(i, KQLLexerIDENTIFIER) && !kind(i, KQLLexerQUOTED_IDENTIFIER) {
			return "", false
		}
		if kind(i, KQLLexerIDENTIFIER) {
			return tokens[i].GetText(), true
		}
		return decodedColumnName(tokens[i].GetText(), budget)
	}
	plan.callee = tokens[3].GetText()
	close := 0
	arithmetic := false
	switch plan.callee {
	case "sum", "min", "max", "avg", "dcount", "stdev", "variance", "variancep":
		if !kind(3, KQLLexerIDENTIFIER) {
			return plan, false
		}
		close = matchingParen(tokens, 4, budget)
		if close < 0 {
			return plan, false
		}
		var valid bool
		plan.metricInputs, valid = makeSeriesArithmeticInputs(tokens, 5, close, name, budget)
		if !valid {
			return plan, false
		}
		arithmetic = true
	case "countif":
		if !kind(3, KQLLexerIDENTIFIER) || !kind(6, KQLLexerRPAREN) {
			return plan, false
		}
		close = 6
	case "sumif", "avgif", "minif", "maxif", "dcountif", "varianceif", "variancepif":
		if !kind(3, KQLLexerIDENTIFIER) || !kind(6, KQLLexerCOMMA) || !kind(8, KQLLexerRPAREN) {
			return plan, false
		}
		close = 8
	case "count":
		if !kind(3, KQLLexerCOUNT) || !kind(5, KQLLexerRPAREN) {
			return plan, false
		}
		close = 5
	default:
		return plan, false
	}
	budget.reserveMetadataStrings(0, plan.callee)
	// Other branches retain their exact zero/one/two direct-column arities.
	// Every repeated occurrence is proved against the same actual input.
	if !arithmetic {
		for i := 5; i < close; i += 2 {
			budget.step()
			input, ok := name(i)
			if !ok || input == "" {
				return plan, false
			}
			budget.reserveMetadataStrings(0, input)
			plan.metricInputs = appendTemporary(plan.metricInputs, budget, input)
		}
	}
	// Defaults and bounds affect values, not the finite output-name inventory.
	// One unsigned native numeric default atom, alternate bare bound names and main bare-name or
	// native datetime tokens are source shapes only, including typed-null source.
	// Valid compatible scalar bound values remain caller preconditions.
	cursor := close + 1
	if kind(cursor, KQLLexerDEFAULT) {
		if !kind(cursor+1, KQLLexerASSIGN) || cursor+2 >= len(tokens) {
			return plan, false
		}
		switch tokens[cursor+2].GetTokenType() {
		case KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerHEX_NUMBER:
		default:
			return plan, false
		}
		cursor += 3
	}
	if !kind(cursor, KQLLexerON) {
		return plan, false
	}
	axisIndex := cursor + 1
	metric, ok := name(1)
	if !ok || metric == "" {
		return plan, false
	}
	axis, ok := name(axisIndex)
	if !ok || axis == "" {
		return plan, false
	}
	cursor += 2
	var stepIndex int
	if kind(cursor, KQLLexerIN) {
		if !kind(cursor+1, KQLLexerRANGE) || !kind(cursor+2, KQLLexerLPAREN) || !boundAtom(cursor+3, false) || !kind(cursor+4, KQLLexerCOMMA) || !boundAtom(cursor+5, false) || !kind(cursor+6, KQLLexerCOMMA) || !kind(cursor+8, KQLLexerRPAREN) {
			return plan, false
		}
		stepIndex = cursor + 7
		cursor += 9
	} else {
		// Main bounds are independently optional and ordered. Consume one source
		// atom per clause without introducing a row input or evaluating its value.
		for _, clause := range [...]int{KQLLexerFROM, KQLLexerTO} {
			budget.step()
			if kind(cursor, clause) {
				if !boundAtom(cursor+1, true) {
					return plan, false
				}
				cursor += 2
			}
		}
		if !kind(cursor, KQLLexerSTEP) {
			return plan, false
		}
		stepIndex = cursor + 1
		cursor += 2
	}
	if stepIndex >= len(tokens) {
		return plan, false
	}
	step := tokens[stepIndex]
	// A bare name is source only. Compatible positive scalar-constant values
	// remain caller preconditions; neither lexical identity nor value is proved.
	if step.GetTokenType() != KQLLexerIDENTIFIER {
		switch step.GetTokenType() {
		case KQLLexerTIMESPAN_SHORT:
			if strings.HasSuffix(step.GetText(), "M") || strings.HasSuffix(step.GetText(), "y") {
				return plan, false
			}
		case KQLLexerTIMESPAN_LITERAL, KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerHEX_NUMBER:
		default:
			return plan, false
		}
		positive := false
		text := step.GetText()
		if step.GetTokenType() == KQLLexerHEX_NUMBER {
			text = text[2:]
		}
		for _, c := range text {
			budget.step()
			// REAL exponent digits do not establish a nonzero significand.
			if step.GetTokenType() == KQLLexerREAL_NUMBER && (c == 'e' || c == 'E') {
				break
			}
			if c >= '1' && c <= '9' || step.GetTokenType() == KQLLexerHEX_NUMBER && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				positive = true
			}
		}
		if !positive {
			return plan, false
		}
	}
	budget.reserveWork(len(source))
	runes := []rune(source)
	expression := func(first, last int) string {
		a, z := tokens[first].GetStart(), tokens[last].GetStop()+1
		if a < 0 || z < a || z > len(runes) {
			sourceAbort("invalid make-series expression span")
		}
		budget.reserveWork(z - a)
		value := string(runes[a:z])
		budget.reserveMetadataStrings(0, value)
		return value
	}
	budget.reserveWork(3)
	outputs := make([]explicitOutput, 0, 3)
	if cursor < len(tokens) {
		if !kind(cursor, KQLLexerBY) {
			return plan, false
		}
		cursor++
		for {
			budget.step()
			group, valid := name(cursor)
			if !valid || group == "" {
				return plan, false
			}
			first := cursor
			cursor++
			if kind(cursor, KQLLexerASSIGN) {
				first = cursor + 1
				cursor = first
				// Only top-level commas separate groups. Reuse the balanced
				// parenthesis owner for arithmetic and the bounded bin call.
				for cursor < len(tokens) && !kind(cursor, KQLLexerCOMMA) {
					budget.step()
					if kind(cursor, KQLLexerLPAREN) {
						close := matchingParen(tokens, cursor, budget)
						if close < 0 {
							return plan, false
						}
						cursor = close
					}
					cursor++
				}
			}
			inputs, groupCall, valid := makeSeriesGroupInputs(tokens, first, cursor, name, budget)
			if !valid || groupCall == makeSeriesStrcatCallee && plan.callee != "count" {
				return plan, false
			}
			plan.binGroup = plan.binGroup || groupCall == makeSeriesBinCallee
			plan.strcatGroup = plan.strcatGroup || groupCall == makeSeriesStrcatCallee
			plan.tolowerGroup = plan.tolowerGroup || groupCall == makeSeriesToLowerCallee
			plan.toupperGroup = plan.toupperGroup || groupCall == makeSeriesToUpperCallee
			plan.replaceStringGroup = plan.replaceStringGroup || groupCall == makeSeriesReplaceStringCallee
			plan.groupInputs = appendTemporary(plan.groupInputs, budget, inputs)
			outputs = appendTemporary(outputs, budget, explicitOutput{field: group, kind: "assignment", expression: expression(first, cursor-1)})
			if !kind(cursor, KQLLexerCOMMA) {
				break
			}
			cursor++
		}
	}
	if cursor != len(tokens) {
		return plan, false
	}
	outputs = appendTemporary(outputs, budget, explicitOutput{field: metric, kind: "assignment", expression: expression(3, close)}, explicitOutput{field: axis, kind: "assignment", expression: expression(axisIndex, axisIndex)})
	for i, out := range outputs {
		for j := 0; j < i; j++ {
			budget.step()
			if outputs[j].field == out.field {
				return plan, false
			}
		}
	}
	plan.outputs = outputs
	return plan, true
}

func (b *kqlDataflowBuilder) planMakeSeries(source, input string) ([]explicitOutput, bool) {
	plan, ok := makeSeriesOutputs(source, b.budget)
	if !ok {
		return nil, false
	}
	// Guard only the actual authored callee; unrelated lexical bindings do not
	// change another aggregate's builtin identity.
	if scalar, uncertain := b.lexicalScalar(plan.callee); scalar || uncertain {
		return nil, false
	}
	if plan.binGroup {
		if scalar, uncertain := b.lexicalScalar(makeSeriesBinCallee); scalar || uncertain {
			return nil, false
		}
	}
	if plan.strcatGroup {
		if scalar, uncertain := b.lexicalScalar(makeSeriesStrcatCallee); scalar || uncertain {
			return nil, false
		}
	}
	if plan.tolowerGroup {
		if scalar, uncertain := b.lexicalScalar(makeSeriesToLowerCallee); scalar || uncertain {
			return nil, false
		}
	}
	if plan.toupperGroup {
		if scalar, uncertain := b.lexicalScalar(makeSeriesToUpperCallee); scalar || uncertain {
			return nil, false
		}
	}
	if plan.replaceStringGroup {
		if scalar, uncertain := b.lexicalScalar(makeSeriesReplaceStringCallee); scalar || uncertain {
			return nil, false
		}
	}
	proveInputs := func(names []string) bool {
		for _, name := range names {
			b.budget.step()
			kind, scalar, valid := b.explicitReference(name, input)
			if !valid || scalar || kind != "passthrough" {
				return false
			}
		}
		return true
	}
	for i, out := range plan.outputs {
		switch {
		case i < len(plan.groupInputs):
			if !proveInputs(plan.groupInputs[i]) {
				return nil, false
			}
		case i == len(plan.outputs)-2:
			if !proveInputs(plan.metricInputs) {
				return nil, false
			}
		default:
			name := decodeKQLIdentifier(out.expression, b.budget)
			kind, scalar, valid := b.explicitReference(name, input)
			if !valid || scalar || kind != "passthrough" {
				return nil, false
			}
		}
	}
	return plan.outputs, true
}

func validateMakeSeriesStage(flow *QueryDataflow, stage DataflowStage, scope FieldScope, outputOwners, bindingOwners int, budget *parseBudget) {
	// The caller already indexes scopes and counts owners for all stages. Both
	// represented and opaque outputs must belong to this pipeline and one stage.
	if scope.Pipeline != stage.Pipeline || outputOwners != 1 || len(stage.Inputs) != 1 || stage.Inputs[0].QueryPath != "" || scope.ParentID != stage.Inputs[0].ScopeID || scope.Source != "" || scope.Target != nil || scope.SchemaUnknown || len(scope.RemovedFields) != 0 {
		sourceAbort("invalid make-series output owner")
	}
	if stage.Effect == "opaque" {
		if flow.Complete || scope.Mode != "opaque" || len(stage.BindingIDs) != 0 || len(scope.BindingIDs) != 0 || bindingOwners != 0 {
			sourceAbort("opaque make-series retained output bindings")
		}
		for _, diagnostic := range flow.Diagnostics {
			budget.step()
			if diagnostic.StageID == stage.ID && diagnostic.Code == "unsupported_stage_dataflow" {
				return
			}
		}
		sourceAbort("opaque make-series lacks unsupported-stage diagnostic")
	}
	plan, ok := makeSeriesOutputs(stage.Source, budget)
	outputs := plan.outputs
	if !ok || stage.Effect != "project" || scope.Mode != "closed" || len(stage.BindingIDs) != len(outputs) || len(scope.BindingIDs) != len(outputs) || bindingOwners != len(outputs) {
		sourceAbort("invalid represented make-series inventory")
	}
	for _, binding := range flow.Bindings {
		budget.step()
		if binding.StageID != stage.ID {
			continue
		}
		i := binding.Ordinal
		if i < 0 || i >= len(outputs) || stage.BindingIDs[i] != binding.ID || scope.BindingIDs[i] != binding.ID || binding.Kind != "assignment" || binding.Field != outputs[i].field || binding.Expression != outputs[i].expression || binding.InputScopeID != stage.Inputs[0].ScopeID || binding.DeclaredType != "" {
			sourceAbort("invalid make-series output binding")
		}
	}
}
