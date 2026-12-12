package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// Invocation children are occurrence-owned and therefore are not root
// predicates. Inspect their lexical read environments without flattening them.
func bindingGraphReferencesParameters(graph *QueryBindingGraph, parameters, exactParameters map[string]bool, budget *parseBudget) bool {
	budget.step()
	if graph == nil || len(parameters) == 0 {
		return false
	}
	environments := make(map[string]BindingEnvironment, len(graph.Environments))
	budget.reserveWork(len(graph.Environments))
	for _, env := range graph.Environments {
		budget.step()
		environments[env.ID] = env
	}
	scopedParameters := func(environment string) map[string]bool {
		scoped := make(map[string]bool, len(parameters))
		budget.reserveWork(len(parameters))
		for name := range parameters {
			budget.step()
			scoped[name] = true
		}
		seen := map[string]bool{}
		for id := environment; id != "" && !seen[id]; id = environments[id].ParentID {
			budget.step()
			budget.reserveWork(1)
			seen[id] = true
			env := environments[id]
			// Unresolved external query parameters have no declaration/formal owner;
			// they must never be treated as lexical shadowing declarations.
			if (env.DeclarationID != "" || env.FormalOrdinal != nil) && exactParameters[env.Name] {
				delete(scoped, strings.ToLower(env.Name))
			}
		}
		return scoped
	}
	for _, invocation := range graph.Invocations {
		budget.step()
		if parseResultReferencesParameters(invocation.Body, scopedParameters(invocation.EnvironmentID), budget) {
			return true
		}
		for _, argument := range invocation.Arguments {
			budget.step()
			scoped := scopedParameters(argument.EnvironmentID)
			if argument.Kind == "scalar" && invocationArgumentReferencesParameters(argument.Expression, scoped, budget) {
				return true
			}
			if parseResultReferencesParameters(argument.Query, scoped, budget) {
				return true
			}
		}
	}
	return false
}

// Reuse the existing lexical expression walker so callee names, named labels
// and literal property selectors do not become variable references.
func invocationArgumentReferencesParameters(expression string, parameters map[string]bool, budget *parseBudget) bool {
	budget.step()
	if expression == "" || len(parameters) == 0 {
		return false
	}
	const prefix = "(){T | invoke __query_parameter_argument("
	const suffix = ")}"
	budget.reserveWork(len(prefix) + len(expression) + len(suffix))
	found, complete := functionExpressionReferencesParameters(prefix+expression+suffix, parameters, budget)
	if complete {
		return found
	}
	return expressionReferencesAnyParameter(expression, parameters, budget)
}

// mv-apply normalization intentionally removes its body from the parent parse.
// Its authored stage remains available even when lexical dependencies prevent
// publishing local predicates. Reuse its header and local-stage recognizers.
func queryParameterMvApplyReferences(source string, parameters map[string]bool, budget *parseBudget) bool {
	budget.step()
	if source == "" || len(parameters) == 0 {
		return false
	}
	scope, body, _ := mvApplyScopeHeader(mvApplyScopeCandidate{text: source}, budget)
	for _, column := range scope.ExpandedColumns {
		budget.step()
		if invocationArgumentReferencesParameters(column.Expression, parameters, budget) {
			return true
		}
	}
	return queryParameterBodyReferences(body, parameters, budget)
}
func queryParameterBodyReferences(body string, parameters map[string]bool, budget *parseBudget) bool {
	budget.step()
	if body == "" || len(parameters) == 0 {
		return false
	}
	offsets := newKQLRuneByteIndex(body, budget)
	var tokens []antlr.Token
	for _, token := range searchTokens(body, budget) {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			tokens = appendTemporary(tokens, budget, token)
		}
	}
	check := func(stage []antlr.Token) bool {
		budget.step()
		if len(stage) == 0 {
			return false
		}
		command := strings.ToLower(stage[0].GetText())
		source := body[offsets[stage[0].GetStart()]:offsets[stage[len(stage)-1].GetStop()+1]]
		if command == "mv-apply" {
			return queryParameterMvApplyReferences(source, parameters, budget)
		}
		if command == "partition" {
			return queryParameterPartitionReferences(source, parameters, budget)
		}
		return mvApplyStageReferencesParameters(MvApplyLocalStage{Command: command, Source: source}, parameters, budget)
	}
	start, depth := 0, 0
	for i, token := range tokens {
		budget.step()
		switch token.GetTokenType() {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			depth--
		case KQLLexerPIPE:
			if depth == 0 {
				if check(tokens[start:i]) {
					return true
				}
				start = i + 1
			}
		}
	}
	return check(tokens[start:])
}

func queryParameterPartitionReferences(source string, parameters map[string]bool, budget *parseBudget) bool {
	budget.step()
	if source == "" || len(parameters) == 0 {
		return false
	}
	tokens := searchTokens(source, budget)
	offsets := newKQLRuneByteIndex(source, budget)
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() == KQLLexerPARTITION {
			candidate, _, ok := partitionPredicateCandidateAt(source, tokens, i, offsets, true, true, budget)
			if ok {
				return queryParameterBodyReferences(candidate.body, parameters, budget)
			}
			return false
		}
	}
	return false
}
func queryParameterLocalScope(parameters map[string]bool, lets []LetStatement, budget *parseBudget) map[string]bool {
	scoped := make(map[string]bool, len(parameters))
	budget.reserveWork(len(parameters))
	for name := range parameters {
		budget.step()
		scoped[name] = true
	}
	for _, statement := range lets {
		budget.step()
		delete(scoped, statement.Name)
	}
	return scoped
}
