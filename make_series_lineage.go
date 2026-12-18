package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

const makeSeriesCommand = "make-series"

// makeSeriesOutputs proves only an authored finite output-name inventory. It
// never evaluates a duration, aggregation, array element, or input schema.
// Reading the original stage, rather than a normalized tree, excludes inserted
// steps and the alternate range syntax. The same plan validates public graphs.
func makeSeriesOutputs(source string, budget *parseBudget) ([]explicitOutput, bool) {
	tokens := significantKQLTokens(searchTokens(source, budget), budget)
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) != 11 && len(tokens) != 15 {
		return nil, false
	}
	kind := func(i, t int) bool { return tokens[i].GetTokenType() == t }
	if !kind(0, KQLLexerMAKE_SERIES) || !kind(2, KQLLexerASSIGN) || tokens[3].GetText() != "sum" || !kind(3, KQLLexerIDENTIFIER) || !kind(4, KQLLexerLPAREN) || !kind(6, KQLLexerRPAREN) || !kind(7, KQLLexerON) || !kind(9, KQLLexerSTEP) {
		return nil, false
	}
	name := func(i int) (string, bool) {
		if !kind(i, KQLLexerIDENTIFIER) && !kind(i, KQLLexerQUOTED_IDENTIFIER) {
			return "", false
		}
		if kind(i, KQLLexerIDENTIFIER) {
			return tokens[i].GetText(), true
		}
		return decodedColumnName(tokens[i].GetText(), budget)
	}
	metric, ok := name(1)
	if !ok || metric == "" {
		return nil, false
	}
	_, ok = name(5)
	if !ok {
		return nil, false
	}
	axis, ok := name(8)
	if !ok || axis == "" {
		return nil, false
	}
	step := tokens[10]
	switch step.GetTokenType() {
	case KQLLexerTIMESPAN_SHORT:
		if strings.HasSuffix(step.GetText(), "M") || strings.HasSuffix(step.GetText(), "y") {
			return nil, false
		}
	case KQLLexerTIMESPAN_LITERAL:
	default:
		return nil, false
	}
	positive := false
	for _, c := range step.GetText() {
		budget.step()
		if c >= '1' && c <= '9' {
			positive = true
		}
	}
	if !positive {
		return nil, false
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
	if len(tokens) == 15 {
		if !kind(11, KQLLexerBY) || !kind(13, KQLLexerASSIGN) {
			return nil, false
		}
		group, valid := name(12)
		if !valid || group == "" {
			return nil, false
		}
		if _, valid = name(14); !valid {
			return nil, false
		}
		outputs = append(outputs, explicitOutput{field: group, kind: "assignment", expression: expression(14, 14)})
	}
	outputs = append(outputs, explicitOutput{field: metric, kind: "assignment", expression: expression(3, 6)}, explicitOutput{field: axis, kind: "assignment", expression: expression(8, 8)})
	for i, out := range outputs {
		for j := 0; j < i; j++ {
			budget.step()
			if outputs[j].field == out.field {
				return nil, false
			}
		}
	}
	return outputs, true
}

func (b *kqlDataflowBuilder) planMakeSeries(source, input string) ([]explicitOutput, bool) {
	outputs, ok := makeSeriesOutputs(source, b.budget)
	if !ok {
		return nil, false
	}
	// A user binding named sum must not silently become the documented builtin.
	if scalar, uncertain := b.lexicalScalar("sum"); scalar || uncertain {
		return nil, false
	}
	for i, out := range outputs {
		expression := out.expression
		if i == len(outputs)-2 {
			tokens := significantKQLTokens(searchTokens(expression, b.budget), b.budget)
			expression = tokens[2].GetText()
		}
		name := decodeKQLIdentifier(expression, b.budget)
		kind, scalar, valid := b.explicitReference(name, input)
		if !valid || scalar || kind != "passthrough" {
			return nil, false
		}
	}
	return outputs, true
}

func makeSeriesBinding(flow *QueryDataflow, binding FieldBinding, budget *parseBudget) bool {
	for _, stage := range flow.Stages {
		budget.step()
		if stage.ID == binding.StageID {
			return stage.Command == makeSeriesCommand
		}
	}
	return false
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
	outputs, ok := makeSeriesOutputs(stage.Source, budget)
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
