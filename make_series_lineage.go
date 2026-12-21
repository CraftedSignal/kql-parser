package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

const makeSeriesCommand = "make-series"

// makeSeriesPlan keeps authored metric inputs in argument order. Only count()
// has no inputs; every present name is validated independently before admission.
type makeSeriesPlan struct {
	outputs      []explicitOutput
	callee       string
	metricInputs []string
}

// makeSeriesOutputs proves only an authored finite output-name inventory. It
// never evaluates a duration, aggregation, array element, or input schema.
// Reading the original stage, rather than a normalized tree, excludes inserted
// steps and the alternate range syntax. The same plan validates public graphs.
func makeSeriesOutputs(source string, budget *parseBudget) (makeSeriesPlan, bool) {
	var plan makeSeriesPlan
	tokens := significantKQLTokens(searchTokens(source, budget), budget)
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) < 10 || len(tokens) > 17 {
		return plan, false
	}
	kind := func(i, t int) bool { return tokens[i].GetTokenType() == t }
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
	switch plan.callee {
	case "sum", "min", "max", "avg", "dcount", "stdev", "variance", "variancep", "countif":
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
	// The admitted shapes have zero, one or two direct-column arguments. Keep
	// repeated authored occurrences and prove each role against the same input.
	for i := 5; i < close; i += 2 {
		budget.step()
		input, ok := name(i)
		if !ok || input == "" {
			return plan, false
		}
		budget.reserveMetadataStrings(0, input)
		plan.metricInputs = appendTemporary(plan.metricInputs, budget, input)
	}
	suffixEnd := close + 5
	if len(tokens) != suffixEnd && len(tokens) != suffixEnd+4 {
		return plan, false
	}
	if !kind(close+1, KQLLexerON) || !kind(close+3, KQLLexerSTEP) {
		return plan, false
	}
	metric, ok := name(1)
	if !ok || metric == "" {
		return plan, false
	}
	axis, ok := name(close + 2)
	if !ok || axis == "" {
		return plan, false
	}
	step := tokens[close+4]
	switch step.GetTokenType() {
	case KQLLexerTIMESPAN_SHORT:
		if strings.HasSuffix(step.GetText(), "M") || strings.HasSuffix(step.GetText(), "y") {
			return plan, false
		}
	case KQLLexerTIMESPAN_LITERAL:
	default:
		return plan, false
	}
	positive := false
	for _, c := range step.GetText() {
		budget.step()
		if c >= '1' && c <= '9' {
			positive = true
		}
	}
	if !positive {
		return plan, false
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
	if len(tokens) == suffixEnd+4 {
		if !kind(suffixEnd, KQLLexerBY) || !kind(suffixEnd+2, KQLLexerASSIGN) {
			return plan, false
		}
		group, valid := name(suffixEnd + 1)
		if !valid || group == "" {
			return plan, false
		}
		if _, valid = name(suffixEnd + 3); !valid {
			return plan, false
		}
		outputs = append(outputs, explicitOutput{field: group, kind: "assignment", expression: expression(suffixEnd+3, suffixEnd+3)})
	}
	outputs = append(outputs, explicitOutput{field: metric, kind: "assignment", expression: expression(3, close)}, explicitOutput{field: axis, kind: "assignment", expression: expression(close+2, close+2)})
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
	for i, out := range plan.outputs {
		if i == len(plan.outputs)-2 {
			for _, name := range plan.metricInputs {
				b.budget.step()
				kind, scalar, valid := b.explicitReference(name, input)
				if !valid || scalar || kind != "passthrough" {
					return nil, false
				}
			}
			continue
		}
		name := decodeKQLIdentifier(out.expression, b.budget)
		kind, scalar, valid := b.explicitReference(name, input)
		if !valid || scalar || kind != "passthrough" {
			return nil, false
		}
	}
	return plan.outputs, true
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
