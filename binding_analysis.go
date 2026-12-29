package kql

import (
	"sort"
	"strconv"

	"github.com/antlr4-go/antlr/v4"
)

// kqlDeclarationAnalysis is built once per extraction from authored tokens and
// declaration contexts. Consumers treat its bindings and lexical scopes as
// immutable; invocation actuals belong only to cloned scopes.
// Declaration token indexes identify bindings independently of shadowed names.
type kqlDeclarationAnalysis struct {
	tokens     []antlr.Token
	runeBytes  []int
	usageStart int
	scope      *scalarSubqueryScope
	// Declarations appear in authored token order, including nested local lets.
	declarations          []*scalarSubqueryScope
	contexts              map[int]antlr.Tree
	ambiguousDeclarations map[int]bool
}

// analyzeKQLAuthoredDeclarations avoids adaptive prediction over a declaration
// whose indexed output is already unsupported. All retained contexts are parsed
// directly from exact original statement ranges; no replacement tokens or source
// are introduced. The same canonical analyzer still records every declaration.
func analyzeKQLAuthoredDeclarations(query string, stream *antlr.CommonTokenStream, tokens []antlr.Token, budget *parseBudget) *kqlDeclarationAnalysis {
	type statementRange struct {
		start, end, next int
		opaque           bool
	}
	var ranges []statementRange
	var offsets []int
	hasOpaque := false
	for at := 0; at < len(tokens); {
		budget.step()
		kind := tokens[at].GetTokenType()
		rhs := at + 1
		if kind == KQLLexerLET {
			if at+3 >= len(tokens) || tokens[at+2].GetTokenType() != KQLLexerASSIGN {
				break
			}
			rhs = at + 3
		} else if kind != KQLLexerDECLARE && kind != KQLLexerSET {
			break
		}
		end := findLetRHSBoundary(tokens, rhs, budget)
		if end <= rhs {
			break
		}
		next := end
		if next < len(tokens) && tokens[next].GetTokenType() == KQLLexerSEMICOLON {
			next++
		}
		span := statementRange{start: at, end: end, next: next}
		if kind == KQLLexerLET {
			if offsets == nil {
				offsets = newKQLRuneByteIndex(query, budget)
			}
			lo, hi := tokens[rhs].GetStart(), tokens[end-1].GetStop()+1
			if lo >= 0 && hi >= lo && hi < len(offsets) {
				_, span.opaque = indexedSource(query[offsets[lo]:offsets[hi]], budget)
				hasOpaque = hasOpaque || span.opaque
			}
		}
		budget.reserveWork(1)
		ranges = append(ranges, span)
		at = next
	}
	saved := stream.Index()
	defer stream.Seek(saved)
	bounded := &budgetTokenStream{CommonTokenStream: stream, budget: budget}
	parser := newKQLAuthoredDeclarationParser(bounded)
	parser.RemoveErrorListeners()
	if !hasOpaque {
		analysis := analyzeKQLDeclarations(parser.Query(), tokens, budget)
		analysis.runeBytes = offsets
		return analysis
	}
	var statements []IStatementContext
	for _, span := range ranges {
		budget.step()
		if span.opaque {
			continue
		}
		stream.Seek(tokens[span.start].GetTokenIndex())
		statementParser := newKQLAuthoredDeclarationParser(bounded)
		statementParser.RemoveErrorListeners()
		errors := &errorListener{budget: budget}
		statementParser.AddErrorListener(errors)
		statement := statementParser.Statement()
		if len(errors.errors) != 0 || statement.GetStart() == nil || statement.GetStop() == nil || statement.GetStart().GetTokenIndex() != tokens[span.start].GetTokenIndex() || statement.GetStop().GetTokenIndex() != tokens[span.next-1].GetTokenIndex() {
			continue
		}
		if let := statement.LetStatement(); let != nil && (let.GetStop() == nil || let.GetStop().GetTokenIndex() != tokens[span.end-1].GetTokenIndex()) {
			continue
		}
		budget.reserveWork(1)
		statements = append(statements, statement)
	}
	analysis := analyzeKQLDeclarationInventory(nil, statements, parser, tokens, budget)
	analysis.runeBytes = offsets
	return analysis
}

func analyzeKQLDeclarations(tree antlr.Tree, tokens []antlr.Token, budget *parseBudget) *kqlDeclarationAnalysis {
	var statements []IStatementContext
	var parser antlr.Parser
	if query, ok := tree.(*QueryContext); ok {
		statements, parser = query.AllStatement(), query.GetParser()
	}
	return analyzeKQLDeclarationInventory(tree, statements, parser, tokens, budget)
}

func analyzeKQLDeclarationInventory(tree antlr.Tree, statements []IStatementContext, parser antlr.Parser, tokens []antlr.Token, budget *parseBudget) *kqlDeclarationAnalysis {
	analysis := &kqlDeclarationAnalysis{tokens: tokens, contexts: make(map[int]antlr.Tree), ambiguousDeclarations: make(map[int]bool)}
	viewDefinitions := make(map[int]bool)
	astScalarFormal := make(map[int]bool)
	var parameterScope *scalarSubqueryScope
	if len(statements) > 0 {
		budget.reserveWork(len(statements))
		for _, statement := range statements {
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
	} else {
		for _, statement := range statements {
			collectLocalContexts(statement)
		}
	}
	var parseBinding func([]antlr.Token, *scalarSubqueryScope, string, *scalarSubqueryScope, int) scalarSubqueryBinding
	parseBinding = func(rhs []antlr.Token, env *scalarSubqueryScope, id string, captured *scalarSubqueryScope, declarationToken int) scalarSubqueryBinding {
		budget.reserveMetadata(3, 0)
		entry := scalarSubqueryBinding{rhs: rhs, env: env, localEnv: captured, captureEnv: captured, id: id}
		if open, close, bodyClose, candidate := tabularFunctionShape(rhs, budget); candidate {
			// Earlier unsupported statement syntax may recover past a later authored
			// declaration. Recover that exact declaration's AST role from the original
			// stream, rather than inventing formals from token spelling.
			declaration, hasContext := analysis.contexts[declarationToken].(interface {
				FunctionParameters() IFunctionParametersContext
			})
			if !hasContext || close > open+1 && declaration.FunctionParameters() == nil {
				if parser != nil {
					original := parser.GetTokenStream()
					saved := original.Index()
					for i, token := range tokens {
						if token.GetTokenIndex() != declarationToken || i == 0 || tokens[i-1].GetTokenType() != KQLLexerLET {
							continue
						}
						original.Seek(tokens[i-1].GetTokenIndex())
						parser := newKQLAuthoredDeclarationParser(original)
						parser.RemoveErrorListeners()
						errors := &errorListener{budget: budget}
						parser.AddErrorListener(errors)
						recovered := parser.LetStatement()
						var nameToken antlr.Token
						if recovered.Identifier() != nil {
							nameToken = recovered.Identifier().GetStart()
						} else if recovered.QUOTED_IDENTIFIER() != nil {
							nameToken = recovered.QUOTED_IDENTIFIER().GetSymbol()
						}
						if len(errors.errors) == 0 && nameToken != nil && nameToken.GetTokenIndex() == declarationToken && recovered.GetStop() != nil && recovered.GetStop().GetTokenIndex() == rhs[len(rhs)-1].GetTokenIndex() {
							analysis.contexts[declarationToken] = recovered
							viewDefinitions[declarationToken] = recovered.ViewExpression() != nil
							astScalarFormal[declarationToken] = returnsScalarFormal(recovered)
							collectLocalContexts(recovered)
						}
						break
					}
					original.Seek(saved)
				}
			}
			declaration, hasContext = analysis.contexts[declarationToken].(interface {
				FunctionParameters() IFunctionParametersContext
			})
			var parameters IFunctionParametersContext
			if hasContext {
				parameters = declaration.FunctionParameters()
			}
			headerComplete := hasContext
			if close == open+1 {
				if parameters != nil {
					headerComplete = false
				}
			} else if parameters == nil {
				headerComplete = false
			} else {
				start, stop := parameters.GetStart(), parameters.GetStop()
				if start == nil || stop == nil || start.GetTokenIndex() != rhs[open+1].GetTokenIndex() || stop.GetTokenIndex() != rhs[close-1].GetTokenIndex() || !constructorSyntaxComplete(parameters, budget) {
					headerComplete = false
				}
			}
			if parameters != nil {
				for _, parameter := range parameters.AllFunctionParameter() {
					budget.step()
					if parameter.ASSIGN() != nil && (parameter.Expression() == nil || parameter.Expression().GetStart() == nil || parameter.Expression().GetStop() == nil || parameter.Expression().GetStart().GetTokenIndex() > parameter.Expression().GetStop().GetTokenIndex()) {
						headerComplete = false
					}
				}
			}
			entry.declarationIncomplete = !headerComplete || bodyClose != len(rhs)-1
			entry.function = true
			entry.bareCall = parametersAllowBareCall(rhs[open+1:close], budget)
			entry.tabular = provenTabularFunctionBody(rhs, close, bodyClose, budget)
			if headerComplete && parameters != nil {
				for _, parameter := range parameters.AllFunctionParameter() {
					budget.step()
					name := functionParameterBindingName(parameter, budget)
					if name == "" {
						continue
					}
					tabularFormal := parameter.TabularParameterType() != nil
					budget.reserveMetadataStrings(2, name)
					entry.formals = append(entry.formals, scalarSubqueryFormal{name: name, tabular: tabularFormal, parameter: parameter, defaultTokens: analysis.contextTokens(parameter.Expression(), budget)})
					entry.localEnv = &scalarSubqueryScope{parent: entry.localEnv, name: name, binding: scalarSubqueryBinding{formal: true, tabular: tabularFormal}}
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
				constructorBody := containsKQLTokenType(body, KQLLexerDATATABLE, budget)
				localNames := make(map[string]int)
				for i := 0; i < len(body); {
					budget.step()
					if body[i].GetTokenType() != KQLLexerLET || i+2 >= len(body) || body[i+2].GetTokenType() != KQLLexerASSIGN {
						break
					}
					localName := tabularBindingName(body[i+1].GetText(), budget)
					if prior, ok := localNames[localName]; ok {
						analysis.ambiguousDeclarations[prior] = true
						analysis.ambiguousDeclarations[body[i+1].GetTokenIndex()] = true
					}
					localNames[localName] = body[i+1].GetTokenIndex()
					localStart := i + 3
					localEnd := findLetRHSBoundary(body, localStart, budget)
					if localEnd < localStart {
						break
					}
					// A local let owns its actual terminator. Check before
					// recursion/body truncation, independently of row values.
					if constructorBody && (localEnd >= len(body) || body[localEnd].GetTokenType() != KQLLexerSEMICOLON) {
						sourceAbort("incomplete authored datatable local declaration terminator")
					}
					// Token indexes are unique in the original query, so keep binding
					// identities flat instead of retaining every ancestor function ID.
					budget.reserveMetadata(1, len(localName)+26)
					localID := "local@" + strconv.Itoa(body[localStart].GetTokenIndex()) + ":" + localName
					budget.reserveMetadata(1, 0)
					declarationIndex := len(analysis.declarations)
					analysis.declarations = append(analysis.declarations, nil)
					local := parseBinding(body[localStart:localEnd], env, localID, entry.localEnv, body[i+1].GetTokenIndex())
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
				if n := len(entry.body); n > 0 && entry.body[n-1].GetTokenType() == KQLLexerSEMICOLON {
					entry.body = entry.body[:n-1]
				}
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
	topNames := make(map[string]int)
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
		if prior, ok := topNames[name]; ok {
			analysis.ambiguousDeclarations[prior] = true
			analysis.ambiguousDeclarations[tokens[i+1].GetTokenIndex()] = true
		}
		topNames[name] = tokens[i+1].GetTokenIndex()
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
		entry := parseBinding(tokens[rhsStart:rhsEnd], scalarSubqueryBindings, entryID, nil, tokens[i+1].GetTokenIndex())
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

func (a *kqlDeclarationAnalysis) contextTokens(ctx antlr.ParserRuleContext, budget *parseBudget) []antlr.Token {
	if ctx == nil || ctx.GetStart() == nil || ctx.GetStop() == nil {
		return nil
	}
	lo, hi := ctx.GetStart().GetTokenIndex(), ctx.GetStop().GetTokenIndex()
	start := sort.Search(len(a.tokens), func(i int) bool { budget.step(); return a.tokens[i].GetTokenIndex() >= lo })
	end := sort.Search(len(a.tokens), func(i int) bool { budget.step(); return a.tokens[i].GetTokenIndex() > hi })
	return a.tokens[start:end]
}

func functionParameterBindingName(parameter IFunctionParameterContext, budget *parseBudget) string {
	if parameter.Identifier() != nil {
		return tabularBindingName(parameter.Identifier().GetText(), budget)
	}
	if parameter.QUOTED_IDENTIFIER() != nil {
		return tabularBindingName(parameter.QUOTED_IDENTIFIER().GetText(), budget)
	}
	return ""
}
