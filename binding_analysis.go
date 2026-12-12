package kql

import (
	"strconv"

	"github.com/antlr4-go/antlr/v4"
)

// kqlDeclarationAnalysis is built once per extraction from authored tokens and
// declaration contexts. Consumers treat its bindings and lexical scopes as
// immutable; invocation actuals belong only to cloned scopes.
// Declaration token indexes identify bindings independently of shadowed names.
type kqlDeclarationAnalysis struct {
	tokens     []antlr.Token
	usageStart int
	scope      *scalarSubqueryScope
	// Declarations appear in authored token order, including nested local lets.
	declarations []*scalarSubqueryScope
	contexts     map[int]antlr.Tree
}

func analyzeKQLDeclarations(tree antlr.Tree, tokens []antlr.Token, budget *parseBudget) *kqlDeclarationAnalysis {
	analysis := &kqlDeclarationAnalysis{tokens: tokens, contexts: make(map[int]antlr.Tree)}
	viewDefinitions := make(map[int]bool)
	astScalarFormal := make(map[int]bool)
	var parameterScope *scalarSubqueryScope
	if query, ok := tree.(*QueryContext); ok {
		budget.reserveWork(len(query.AllStatement()))
		for _, statement := range query.AllStatement() {
			budget.step()
			if declaration := statement.DeclareStatement(); declaration != nil {
				for _, parameter := range declaration.AllQueryParameterDeclaration() {
					budget.step()
					if parameter == nil || parameter.QueryParameterName() == nil {
						continue
					}
					parameterName := parameter.QueryParameterName()
					name := ""
					if parameterName.Identifier() != nil {
						name = parameterName.Identifier().GetText()
					} else if parameterName.QUOTED_IDENTIFIER() != nil {
						name = parameterName.QUOTED_IDENTIFIER().GetText()
					}
					if name != "" {
						name = tabularBindingName(name, budget)
						budget.reserveMetadata(1, len(name))
						parameterScope = &scalarSubqueryScope{parent: parameterScope, name: name, binding: scalarSubqueryBinding{formal: true}}
					}
				}
			}
			let := statement.LetStatement()
			if let == nil {
				continue
			}
			var nameToken antlr.Token
			if let.Identifier() != nil {
				nameToken = let.Identifier().GetStart()
			} else if let.QUOTED_IDENTIFIER() != nil {
				nameToken = let.QUOTED_IDENTIFIER().GetSymbol()
			}
			if nameToken != nil {
				budget.reserveMetadata(3, 0)
				index := nameToken.GetTokenIndex()
				scalarFormal := returnsScalarFormal(let)
				analysis.contexts[index] = let
				viewDefinitions[index] = let.ViewExpression() != nil
				astScalarFormal[index] = scalarFormal
			}
		}
	}
	var collectLocalContexts func(antlr.Tree)
	collectLocalContexts = func(node antlr.Tree) {
		budget.step()
		if declaration, ok := node.(*FunctionBodyLetContext); ok {
			var nameToken antlr.Token
			if declaration.Identifier() != nil {
				nameToken = declaration.Identifier().GetStart()
			} else if declaration.QUOTED_IDENTIFIER() != nil {
				nameToken = declaration.QUOTED_IDENTIFIER().GetSymbol()
			}
			if nameToken != nil {
				budget.reserveMetadata(2, 0)
				analysis.contexts[nameToken.GetTokenIndex()] = declaration
				viewDefinitions[nameToken.GetTokenIndex()] = declaration.ViewExpression() != nil
			}
		}
		for i := 0; i < node.GetChildCount(); i++ {
			collectLocalContexts(node.GetChild(i))
		}
	}
	if tree != nil {
		collectLocalContexts(tree)
	}
	var parseBinding func([]antlr.Token, *scalarSubqueryScope, string, *scalarSubqueryScope) scalarSubqueryBinding
	parseBinding = func(rhs []antlr.Token, env *scalarSubqueryScope, id string, captured *scalarSubqueryScope) scalarSubqueryBinding {
		budget.reserveMetadata(3, 0)
		entry := scalarSubqueryBinding{rhs: rhs, env: env, localEnv: captured, captureEnv: captured, id: id}
		if open, close, bodyClose, candidate := tabularFunctionShape(rhs, budget); candidate {
			entry.function = true
			entry.bareCall = parametersAllowBareCall(rhs[open+1:close], budget)
			entry.tabular = provenTabularFunctionBody(rhs, close, bodyClose, budget)
			paramExpected, depth := true, 0
			for j := open + 1; j < close; j++ {
				budget.step()
				typeOf := rhs[j].GetTokenType()
				if typeOf == KQLLexerLPAREN || typeOf == KQLLexerLBRACKET || typeOf == KQLLexerLBRACE {
					depth++
				}
				if typeOf == KQLLexerRPAREN || typeOf == KQLLexerRBRACKET || typeOf == KQLLexerRBRACE {
					depth--
				}
				if depth == 0 && typeOf == KQLLexerCOMMA {
					paramExpected = true
					continue
				}
				if paramExpected && depth == 0 && isKQLNameToken(rhs[j]) {
					name := tabularBindingName(rhs[j].GetText(), budget)
					tabularFormal := j+2 < close && rhs[j+1].GetTokenType() == KQLLexerCOLON && rhs[j+2].GetTokenType() == KQLLexerLPAREN
					budget.reserveMetadata(1, len(name))
					budget.reserveMetadataStrings(1, name)
					entry.formals = append(entry.formals, scalarSubqueryFormal{name: name, tabular: tabularFormal})
					formal := scalarSubqueryBinding{formal: true, tabular: tabularFormal}
					entry.localEnv = &scalarSubqueryScope{parent: entry.localEnv, name: name, binding: formal}
					paramExpected = false
				}
			}
			bodyStart, bodyEnd := close+2, bodyClose
			if bodyClose == close+1 && bodyClose < len(rhs) && rhs[bodyClose].GetTokenType() == KQLLexerCLIENT_PARAMETER {
				// The lexer coalesces a compact single-name body (`{Q}`) into one
				// CLIENT_PARAMETER token. Keep that token in the body so normal
				// binding lookup can resolve it against the captured lexical scope.
				bodyStart, bodyEnd = close+1, bodyClose+1
			}
			if bodyClose >= bodyStart {
				body := rhs[bodyStart:bodyEnd]
				for i := 0; i < len(body); {
					budget.step()
					if body[i].GetTokenType() != KQLLexerLET || i+2 >= len(body) || body[i+2].GetTokenType() != KQLLexerASSIGN {
						break
					}
					localName := tabularBindingName(body[i+1].GetText(), budget)
					localStart := i + 3
					localEnd := findLetRHSBoundary(body, localStart, budget)
					if localEnd < localStart {
						break
					}
					// Token indexes are unique in the original query, so keep binding
					// identities flat instead of retaining every ancestor function ID.
					budget.reserveMetadata(1, len(localName)+26)
					localID := "local@" + strconv.Itoa(body[localStart].GetTokenIndex()) + ":" + localName
					budget.reserveMetadata(1, 0)
					declarationIndex := len(analysis.declarations)
					analysis.declarations = append(analysis.declarations, nil)
					local := parseBinding(body[localStart:localEnd], env, localID, entry.localEnv)
					local.declarationToken = body[i+1].GetTokenIndex()
					local.tabular = local.tabular || (local.function && viewDefinitions[local.declarationToken])
					entry.localEnv = &scalarSubqueryScope{parent: entry.localEnv, name: localName, binding: local}
					analysis.declarations[declarationIndex] = entry.localEnv
					i = localEnd
					if i < len(body) && body[i].GetTokenType() == KQLLexerSEMICOLON {
						i++
						continue
					}
					break
				}
				bodyStart := 0
				for bodyStart < len(body) && body[bodyStart].GetTokenType() == KQLLexerLET {
					end := findLetRHSBoundary(body, bodyStart+3, budget)
					if end >= len(body) || body[end].GetTokenType() != KQLLexerSEMICOLON {
						bodyStart = len(body)
						break
					}
					bodyStart = end + 1
				}
				entry.body = body[bodyStart:]
				entry.tabular = expressionIsTabular(entry.body, env, entry.localEnv, budget)
				if len(entry.body) == 1 && (isKQLNameToken(entry.body[0]) || entry.body[0].GetTokenType() == KQLLexerCLIENT_PARAMETER) {
					bodyName := scalarBodyName(entry.body[0], budget)
					binding, found := scalarSubqueryLookup(entry.localEnv, bodyName, budget)
					if !found {
						binding, found = scalarSubqueryLookup(env, bodyName, budget)
					}
					entry.boundBareResult = found
					if !found && entry.tabular {
						budget.reserveMetadataStrings(0, bodyName)
						entry.barePhysicalSource = bodyName
					}
					if found && !binding.tabular {
						entry.tabular = false
						entry.scalarFormalResult = binding.formal || binding.scalarFormalResult
					}
				}
			}
		} else {
			entry.tabular = expressionIsTabular(rhs, env, captured, budget)
			if len(rhs) == 1 && (isKQLNameToken(rhs[0]) || rhs[0].GetTokenType() == KQLLexerCLIENT_PARAMETER) {
				name := scalarBodyName(rhs[0], budget)
				binding, found := scalarSubqueryLookup(captured, name, budget)
				if !found {
					binding, found = scalarSubqueryLookup(env, name, budget)
				}
				entry.scalarFormalResult = found && !binding.tabular && (binding.formal || binding.scalarFormalResult)
			}
		}
		return entry
	}
	scalarSubqueryBindings := parameterScope
	usageStart := len(tokens)
	for i := 0; i < len(tokens); {
		budget.step()
		if tokens[i].GetTokenType() == KQLLexerDECLARE || tokens[i].GetTokenType() == KQLLexerSET {
			for i < len(tokens) && tokens[i].GetTokenType() != KQLLexerSEMICOLON {
				budget.step()
				i++
			}
			if i < len(tokens) {
				i++
			}
			continue
		}
		if tokens[i].GetTokenType() != KQLLexerLET {
			usageStart = i
			break
		}
		if i+2 >= len(tokens) || tokens[i+2].GetTokenType() != KQLLexerASSIGN {
			usageStart = i
			break
		}
		name := tabularBindingName(tokens[i+1].GetText(), budget)
		rhsStart := i + 3
		rhsEnd := findLetRHSBoundary(tokens, rhsStart, budget)
		if rhsEnd < rhsStart {
			analysis.scope, analysis.usageStart = scalarSubqueryBindings, usageStart
			return analysis
		}
		budget.reserveMetadata(1, len(name)+32)
		entryID := "let@" + strconv.Itoa(tokens[i+1].GetTokenIndex()) + ":" + name
		budget.reserveMetadata(1, 0)
		declarationIndex := len(analysis.declarations)
		analysis.declarations = append(analysis.declarations, nil)
		entry := parseBinding(tokens[rhsStart:rhsEnd], scalarSubqueryBindings, entryID, nil)
		entry.declarationToken = tokens[i+1].GetTokenIndex()
		entry.tabular = entry.tabular || (entry.function && viewDefinitions[entry.declarationToken])
		if entry.scalarFormalResult && entry.function {
			entry.tabular = false
		} else if astScalarFormal[tokens[i+1].GetTokenIndex()] && entry.function {
			entry.tabular = false
		}
		scalarSubqueryBindings = &scalarSubqueryScope{parent: scalarSubqueryBindings, name: name, binding: entry}
		analysis.declarations[declarationIndex] = scalarSubqueryBindings
		i = rhsEnd
		if i < len(tokens) && tokens[i].GetTokenType() == KQLLexerSEMICOLON {
			i++
			continue
		}
		usageStart = i
		break
	}
	analysis.scope, analysis.usageStart = scalarSubqueryBindings, usageStart
	return analysis
}
