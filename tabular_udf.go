package kql

import (
	"sort"
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type tabularUDFBinding struct {
	tabular  bool
	bareCall bool
	rhs      []antlr.Token
}

type tabularUDFUsage struct {
	functions               map[string]bool
	symbols                 map[string]bool
	scalarFunctionDecls     map[int]scalarSubquerySelection
	scalarSubquery          bool
	scalarSubqueryAmbiguous bool
	namedArgumentAmbiguous  bool
	formalSources           []string
	formalPatterns          []string
}

func significantKQLTokens(tokens []antlr.Token, budget *parseBudget) []antlr.Token {
	budget.reserveWork(len(tokens))
	filtered := make([]antlr.Token, 0, len(tokens))
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel {
			filtered = append(filtered, token)
		}
	}
	return filtered
}

// usedTabularUDFs follows only bindings reachable from a tabular source in the
// selected query. Lexer tokens preserve quoted names and comments are already
// absent; parsed let contexts classify supported definitions when available.
func usedTabularUDFs(declarations, usages antlr.Tree, tokens []antlr.Token, budget *parseBudget) *tabularUDFUsage {
	query, _ := declarations.(*QueryContext)
	viewDefinitions := make(map[int]bool)
	var parameterScope *scalarSubqueryScope
	if query != nil {
		budget.reserveWork(len(query.AllStatement()))
		for _, statement := range query.AllStatement() {
			budget.step()
			if declaration := statement.DeclareStatement(); declaration != nil {
				for _, parameter := range declaration.AllQueryParameterDeclaration() {
					budget.step()
					if parameter == nil || parameter.QueryParameterName() == nil {
						continue
					}
					name := ""
					if parameter.QueryParameterName().Identifier() != nil {
						name = parameter.QueryParameterName().Identifier().GetText()
					} else if parameter.QueryParameterName().QUOTED_IDENTIFIER() != nil {
						name = parameter.QueryParameterName().QUOTED_IDENTIFIER().GetText()
					}
					if name != "" {
						name = tabularBindingName(name, budget)
						budget.reserveMetadata(1, len(name))
						parameterScope = &scalarSubqueryScope{parent: parameterScope, name: name, binding: scalarSubqueryBinding{formal: true}}
					}
				}
			}
			let := statement.LetStatement()
			if let == nil || let.ViewExpression() == nil {
				continue
			}
			var nameToken antlr.Token
			if let.Identifier() != nil {
				nameToken = let.Identifier().GetStart()
			} else if let.QUOTED_IDENTIFIER() != nil {
				nameToken = let.QUOTED_IDENTIFIER().GetSymbol()
			}
			if nameToken != nil {
				viewDefinitions[nameToken.GetTokenIndex()] = true
			}
		}
	}

	bindings := make(map[string]tabularUDFBinding)
	shapeScope := parameterScope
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
			break
		}
		name := tabularBindingName(tokens[i+1].GetText(), budget)
		budget.reserveMetadataStrings(1, name)
		rhsStart := i + 3
		rhsEnd := findLetRHSBoundary(tokens, rhsStart, budget)
		if rhsEnd < rhsStart {
			break
		}
		budget.reserveWork(rhsEnd - rhsStart)
		rhs := append([]antlr.Token(nil), tokens[rhsStart:rhsEnd]...)
		binding := tabularUDFBinding{rhs: rhs, bareCall: true}
		var shapeBinding scalarSubqueryBinding
		if open, close, bodyClose, candidate := tabularFunctionShape(rhs, budget); candidate {
			binding.tabular = functionBodyReturnsTabular(rhs, open, close, bodyClose, shapeScope, budget) || viewDefinitions[tokens[i+1].GetTokenIndex()]
			if open >= 0 && close >= open {
				binding.bareCall = parametersAllowBareCall(rhs[open+1:close], budget)
			}
			shapeBinding = scalarSubqueryBinding{rhs: rhs, env: shapeScope, function: true, tabular: binding.tabular, id: name}
		} else {
			shapeBinding = scalarSubqueryBinding{rhs: rhs, env: shapeScope, tabular: expressionIsTabular(rhs, shapeScope, nil, budget), id: name}
		}
		bindings[name] = binding // later let bindings shadow earlier ones
		budget.reserveMetadata(1, len(name))
		shapeScope = &scalarSubqueryScope{parent: shapeScope, name: name, binding: shapeBinding}
		i = rhsEnd
		if i < len(tokens) && tokens[i].GetTokenType() == KQLLexerSEMICOLON {
			i++ // the query expression starts after the last declaration
			continue
		}
		usageStart = i
		break
	}
	usage := &tabularUDFUsage{functions: make(map[string]bool), symbols: make(map[string]bool)}
	visiting := make(map[string]bool)
	var resolve func(string, bool)
	resolve = func(name string, bare bool) {
		budget.step()
		binding, found := bindings[name]
		if !found {
			return
		}
		if binding.tabular {
			if bare && !binding.bareCall {
				return
			}
			if !usage.functions[name] {
				budget.reserveMetadataStrings(1, name)
				budget.reserveWork(1)
			}
			usage.functions[name] = true
			if !usage.symbols[name] {
				budget.reserveWork(1)
			}
			usage.symbols[name] = true
			return
		}
		if visiting[name] {
			return
		}
		visiting[name] = true
		defer delete(visiting, name)
		for _, reference := range letRHSBindingReferences(binding.rhs, bindings, budget) {
			if !usage.symbols[name] {
				budget.reserveMetadataStrings(1, name)
				budget.reserveWork(1)
			}
			usage.symbols[name] = true
			resolve(reference.name, reference.bare)
		}
	}

	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		budget.step()
		if let, ok := node.(*LetStatementContext); ok && (isTabularUDFLet(let) || let.ViewExpression() != nil || let.FunctionBody() != nil) {
			return
		}
		var name string
		var bare bool
		switch ctx := node.(type) {
		case *TabularSourceContext:
			if ctx.TableName() != nil {
				name, bare = tableNameIdentifier(ctx.TableName(), budget)
			} else if ctx.FunctionCall() != nil && ctx.FunctionCall().Identifier() != nil {
				name = ctx.FunctionCall().Identifier().GetText()
			}
		case *UnionTableContext:
			if ctx.TableName() != nil {
				name, bare = tableNameIdentifier(ctx.TableName(), budget)
			}
		case *JoinOperatorContext:
			if ctx.TableName() != nil {
				name, bare = tableNameIdentifier(ctx.TableName(), budget)
			}
		case *LookupOperatorContext:
			if ctx.TableName() != nil {
				name, bare = tableNameIdentifier(ctx.TableName(), budget)
			}
		case *InvokeOperatorContext:
			if ctx.FunctionCall() != nil && ctx.FunctionCall().Identifier() != nil {
				name = ctx.FunctionCall().Identifier().GetText()
			}
		}
		if name != "" {
			resolve(name, bare)
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(usages)
	// Some Kusto constructs permit a tabular expression in expression syntax
	// that this parser currently recovers as scalar tokens (notably `in`). Keep
	// these source references visible so the unsupported semantics are explicit.
	for _, reference := range letRHSBindingReferences(tokens[usageStart:], bindings, budget) {
		resolve(reference.name, reference.bare)
	}
	if len(usage.functions) == 0 {
		usage.scalarSubquery, usage.scalarSubqueryAmbiguous, usage.scalarFunctionDecls, usage.formalSources, usage.formalPatterns, usage.namedArgumentAmbiguous = reachableScalarSubquery(query, usages, tokens, budget)
		if !usage.scalarSubquery && len(usage.formalSources) == 0 && len(usage.formalPatterns) == 0 && !usage.namedArgumentAmbiguous {
			return nil
		}
		return usage
	}
	usage.scalarSubquery, usage.scalarSubqueryAmbiguous, usage.scalarFunctionDecls, usage.formalSources, usage.formalPatterns, usage.namedArgumentAmbiguous = reachableScalarSubquery(query, usages, tokens, budget)
	return usage
}

func functionBodyReturnsTabular(rhs []antlr.Token, open, close, bodyClose int, captured *scalarSubqueryScope, budget *parseBudget) bool {
	if open < 0 || close <= open || bodyClose <= close || bodyClose >= len(rhs) {
		return false
	}
	locals := captured
	parameterExpected, depth := true, 0
	for i := open + 1; i < close; i++ {
		budget.step()
		typeOf := rhs[i].GetTokenType()
		if typeOf == KQLLexerLPAREN || typeOf == KQLLexerLBRACKET || typeOf == KQLLexerLBRACE {
			depth++
		}
		if typeOf == KQLLexerRPAREN || typeOf == KQLLexerRBRACKET || typeOf == KQLLexerRBRACE {
			depth--
		}
		if depth == 0 && typeOf == KQLLexerCOMMA {
			parameterExpected = true
			continue
		}
		if !parameterExpected || depth != 0 || !isKQLNameToken(rhs[i]) {
			continue
		}
		name := tabularBindingName(rhs[i].GetText(), budget)
		tabularFormal := i+2 < close && rhs[i+1].GetTokenType() == KQLLexerCOLON && rhs[i+2].GetTokenType() == KQLLexerLPAREN
		budget.reserveMetadata(1, len(name))
		locals = &scalarSubqueryScope{parent: locals, name: name, binding: scalarSubqueryBinding{formal: true, tabular: tabularFormal}}
		parameterExpected = false
	}
	bodyStart, bodyEnd := close+2, bodyClose
	if bodyClose == close+1 && rhs[bodyClose].GetTokenType() == KQLLexerCLIENT_PARAMETER {
		bodyStart, bodyEnd = close+1, bodyClose+1
	}
	if bodyStart > bodyEnd || bodyEnd > len(rhs) {
		return false
	}
	body := rhs[bodyStart:bodyEnd]
	resultStart := 0
	for i := 0; i+2 < len(body) && body[i].GetTokenType() == KQLLexerLET && body[i+2].GetTokenType() == KQLLexerASSIGN; {
		budget.step()
		name := tabularBindingName(body[i+1].GetText(), budget)
		rhsStart := i + 3
		rhsEnd := findLetRHSBoundary(body, rhsStart, budget)
		if rhsEnd < rhsStart || rhsEnd > len(body) {
			return true
		}
		localRHS := body[rhsStart:rhsEnd]
		local := scalarSubqueryBinding{rhs: localRHS, env: captured, localEnv: locals}
		if localOpen, localClose, localBodyClose, function := tabularFunctionShape(localRHS, budget); function {
			local.function = true
			local.tabular = functionBodyReturnsTabular(localRHS, localOpen, localClose, localBodyClose, locals, budget)
		} else {
			local.tabular = expressionIsTabular(localRHS, captured, locals, budget)
		}
		budget.reserveMetadata(1, len(name))
		locals = &scalarSubqueryScope{parent: locals, name: name, binding: local}
		i = rhsEnd
		if i < len(body) && body[i].GetTokenType() == KQLLexerSEMICOLON {
			i++
			resultStart = i
			continue
		}
		break
	}
	return expressionIsTabular(body[resultStart:], captured, locals, budget)
}

// scalarSubquerySelection retains the binding classification made in its declaration scope.
// Source wrappers must not reinterpret a captured scalar name as a table.
type scalarSubquerySelection struct {
	tabularResult   bool
	boundBareResult bool
}

type scalarSubqueryBinding struct {
	boundBareResult    bool
	rhs                []antlr.Token
	env                *scalarSubqueryScope
	localEnv           *scalarSubqueryScope
	body               []antlr.Token
	function           bool
	tabular            bool
	scalarFormalResult bool
	formal             bool
	id                 string
	declarationToken   int
	formals            []scalarSubqueryFormal
	actual             []antlr.Token
	actualEnv          *scalarSubqueryScope
	actualLocals       *scalarSubqueryScope
	captureEnv         *scalarSubqueryScope
}

type scalarSubqueryFormal struct {
	name    string
	tabular bool
}

type scalarSubqueryScope struct {
	parent  *scalarSubqueryScope
	name    string
	binding scalarSubqueryBinding
	origin  *scalarSubqueryScope
}

func scalarBodyName(token antlr.Token, budget *parseBudget) string {
	text := token.GetText()
	if token.GetTokenType() == KQLLexerCLIENT_PARAMETER && len(text) >= 2 {
		text = text[1 : len(text)-1]
	}
	return tabularBindingName(text, budget)
}

func scalarSubqueryLookup(scope *scalarSubqueryScope, name string, budget *parseBudget) (scalarSubqueryBinding, bool) {
	binding, _, found := scalarSubqueryLookupScope(scope, name, budget)
	return binding, found
}

func scalarSubqueryLookupScope(scope *scalarSubqueryScope, name string, budget *parseBudget) (scalarSubqueryBinding, *scalarSubqueryScope, bool) {
	for current := scope; current != nil; current = current.parent {
		budget.step()
		if current.name == name {
			return current.binding, current, true
		}
	}
	return scalarSubqueryBinding{}, nil, false
}

func scalarCallArguments(expression []antlr.Token, nameIndex int, budget *parseBudget) ([][]antlr.Token, bool) {
	if nameIndex+1 >= len(expression) || expression[nameIndex+1].GetTokenType() != KQLLexerLPAREN {
		return nil, false
	}
	close := matchingParen(expression, nameIndex+1, budget)
	if close < 0 {
		return nil, false
	}
	var args [][]antlr.Token
	start, paren, bracket, brace := nameIndex+2, 0, 0, 0
	for i := nameIndex + 2; i < close; i++ {
		budget.step()
		switch expression[i].GetTokenType() {
		case KQLLexerLPAREN:
			paren++
		case KQLLexerRPAREN:
			paren--
		case KQLLexerLBRACKET:
			bracket++
		case KQLLexerRBRACKET:
			bracket--
		case KQLLexerLBRACE:
			brace++
		case KQLLexerRBRACE:
			brace--
		case KQLLexerCOMMA:
			if paren == 0 && bracket == 0 && brace == 0 {
				budget.reserveMetadata(1, 16)
				args = append(args, expression[start:i])
				start = i + 1
			}
		}
	}
	if start < close || len(args) > 0 {
		budget.reserveMetadata(1, 16)
		args = append(args, expression[start:close])
	}
	return args, true
}

// bindScalarActuals maps a call's positional and named arguments onto formal
// parameter order. A malformed, duplicate, or unknown named argument makes
// the whole mapping unusable: partially binding it can invent provenance.
func bindScalarActuals(formals []scalarSubqueryFormal, args [][]antlr.Token, budget *parseBudget) ([][]antlr.Token, bool) {
	budget.reserveMetadata(2*len(formals), 0)
	bound := make([][]antlr.Token, len(formals))
	assigned := make([]bool, len(formals))
	highestNamed := -1
	budget.reserveMetadata(1, 0)
	formalByName := make(map[string]int, len(formals))
	for i, formal := range formals {
		budget.reserveMetadata(1, len(formal.name)+16)
		formalByName[formal.name] = i
	}
	positional := 0
	for _, arg := range args {
		budget.step()
		if len(arg) == 0 {
			return nil, false
		}
		if len(arg) >= 2 && isKQLNameToken(arg[0]) && arg[1].GetTokenType() == KQLLexerASSIGN {
			name := tabularBindingName(arg[0].GetText(), budget)
			index, ok := formalByName[name]
			if !ok || assigned[index] || len(arg) == 2 {
				return nil, false
			}
			assigned[index], bound[index] = true, arg[2:]
			if index > highestNamed {
				highestNamed = index
			}
			continue
		}
		for positional < len(formals) && assigned[positional] {
			positional++
		}
		// A later named slot cannot be followed by positional actuals that
		// would fill an earlier hole (e.g. f(c=3, 1, 2)).
		if positional < highestNamed {
			return nil, false
		}
		if positional >= len(formals) {
			return nil, false
		}
		assigned[positional], bound[positional] = true, arg
		positional++
	}
	return bound, true
}

func cloneScalarSubqueryPrefix(scope, stop, parent *scalarSubqueryScope, budget *parseBudget) *scalarSubqueryScope {
	if scope == nil || scope == stop {
		return parent
	}
	budget.reserveMetadata(1, len(scope.name))
	clone := &scalarSubqueryScope{name: scope.name, binding: scope.binding, origin: scope}
	clone.parent = cloneScalarSubqueryPrefix(scope.parent, stop, parent, budget)
	return clone
}

func capturedScalarSubqueryScope(scope, active *scalarSubqueryScope, budget *parseBudget) *scalarSubqueryScope {
	if scope == nil {
		return nil
	}
	for current := active; current != nil; current = current.parent {
		budget.step()
		if current == scope || current.origin == scope {
			return current
		}
	}
	return scope
}

func resolveScalarActual(actual []antlr.Token, env, locals *scalarSubqueryScope, budget *parseBudget) []antlr.Token {
	tokens, _, _ := resolveScalarActualScoped(actual, env, locals, budget)
	return tokens
}

func resolveScalarActualScoped(actual []antlr.Token, env, locals *scalarSubqueryScope, budget *parseBudget) ([]antlr.Token, *scalarSubqueryScope, *scalarSubqueryScope) {
	current := actual
	currentEnv, currentLocals := env, locals
	budget.reserveMetadata(1, 0)
	visited := make(map[*scalarSubqueryScope]bool)
	for {
		for len(current) >= 2 && current[0].GetTokenType() == KQLLexerLPAREN && matchingKQLToken(current, 0, budget) == len(current)-1 {
			current = current[1 : len(current)-1]
		}
		if len(current) != 1 || (!isKQLNameToken(current[0]) && current[0].GetTokenType() != KQLLexerCLIENT_PARAMETER) {
			return current, currentEnv, currentLocals
		}
		name := scalarBodyName(current[0], budget)
		binding, owner, found := scalarSubqueryLookupScope(currentLocals, name, budget)
		if !found {
			binding, owner, found = scalarSubqueryLookupScope(currentEnv, name, budget)
		}
		if !found {
			return current, currentEnv, currentLocals
		}
		if visited[owner] {
			return nil, nil, nil
		}
		budget.reserveMetadata(1, 0)
		visited[owner] = true
		if binding.formal {
			if len(binding.actual) == 0 {
				return current, currentEnv, currentLocals
			}
			// Actual tokens are authored in the invocation that supplied them.
			current = binding.actual
			currentEnv, currentLocals = binding.actualEnv, binding.actualLocals
			continue
		}
		if !binding.tabular || binding.function || len(binding.rhs) == 0 {
			return current, currentEnv, currentLocals
		}
		// A let alias keeps the lexical environment visible at its declaration.
		// Invocation clones carry the actuals for captured formals, so map the
		// captured prefix back to that live clone before resolving the RHS.
		current = binding.rhs
		currentEnv = binding.env
		currentLocals = capturedScalarSubqueryScope(binding.localEnv, currentLocals, budget)
	}
}

func scalarInvocationLocals(function scalarSubqueryBinding, bound [][]antlr.Token, valid bool, env, locals *scalarSubqueryScope, budget *parseBudget) *scalarSubqueryScope {
	parent := function.env
	if function.captureEnv != nil && locals != nil {
		parent = capturedScalarSubqueryScope(function.captureEnv, locals, budget)
	}
	invocation := cloneScalarSubqueryPrefix(function.localEnv, function.captureEnv, parent, budget)
	if !valid {
		return invocation
	}
	for index, formal := range function.formals {
		if index >= len(bound) || len(bound[index]) == 0 {
			continue
		}
		actual, actualEnv, actualLocals := resolveScalarActualScoped(bound[index], env, locals, budget)
		for scope := invocation; scope != nil; scope = scope.parent {
			budget.step()
			if scope.name == formal.name && scope.binding.formal {
				budget.reserveMetadata(len(actual), 16)
				scope.binding.actual = actual
				scope.binding.actualEnv, scope.binding.actualLocals = actualEnv, actualLocals
				break
			}
		}
	}
	return invocation
}

// reachableScalarSubquery follows local scalar bindings and function calls from
// the selected query. A reachable tabular toscalar dependency is not represented
// by the public rowset dataflow model.
func reachableScalarSubquery(tree antlr.Tree, usages antlr.Tree, tokens []antlr.Token, budget *parseBudget) (bool, bool, map[int]scalarSubquerySelection, []string, []string, bool) {
	astTabular := make(map[int]bool)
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
			var name string
			var nameToken antlr.Token
			if let.Identifier() != nil {
				name = let.Identifier().GetText()
				nameToken = let.Identifier().GetStart()
			} else if let.QUOTED_IDENTIFIER() != nil {
				name = let.QUOTED_IDENTIFIER().GetText()
				nameToken = let.QUOTED_IDENTIFIER().GetSymbol()
			}
			if name != "" && nameToken != nil {
				name = tabularBindingName(name, budget)
				budget.reserveMetadataStrings(1, name)
				index := nameToken.GetTokenIndex()
				scalarFormal := returnsScalarFormal(let)
				astTabular[index] = (isTabularUDFLet(let) && !scalarFormal) || let.ViewExpression() != nil
				astScalarFormal[index] = scalarFormal
			}
		}
	}
	var parseBinding func([]antlr.Token, *scalarSubqueryScope, string, *scalarSubqueryScope) scalarSubqueryBinding
	parseBinding = func(rhs []antlr.Token, env *scalarSubqueryScope, id string, captured *scalarSubqueryScope) scalarSubqueryBinding {
		budget.reserveMetadata(3, 0)
		entry := scalarSubqueryBinding{rhs: rhs, env: env, localEnv: captured, captureEnv: captured, id: id}
		if open, close, bodyClose, candidate := tabularFunctionShape(rhs, budget); candidate {
			entry.function = true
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
					local := parseBinding(body[localStart:localEnd], env, localID, entry.localEnv)
					local.declarationToken = body[i+1].GetTokenIndex()
					entry.localEnv = &scalarSubqueryScope{parent: entry.localEnv, name: localName, binding: local}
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
			return false, false, nil, nil, nil, false
		}
		budget.reserveMetadata(1, len(name)+32)
		entryID := "let@" + strconv.Itoa(tokens[i+1].GetTokenIndex()) + ":" + name
		entry := parseBinding(tokens[rhsStart:rhsEnd], scalarSubqueryBindings, entryID, nil)
		entry.declarationToken = tokens[i+1].GetTokenIndex()
		if entry.scalarFormalResult && entry.function {
			entry.tabular = false
		} else if astScalarFormal[tokens[i+1].GetTokenIndex()] && entry.function {
			entry.tabular = false
		}
		scalarSubqueryBindings = &scalarSubqueryScope{parent: scalarSubqueryBindings, name: name, binding: entry}
		i = rhsEnd
		if i < len(tokens) && tokens[i].GetTokenType() == KQLLexerSEMICOLON {
			i++
			continue
		}
		usageStart = i
		break
	}
	if usageStart >= len(tokens) {
		return false, false, nil, nil, nil, false
	}
	rootReferences := scalarExpressionReferenceTokens(usages, budget)

	budget.reserveMetadata(1, 0)
	budget.reserveMetadata(2, 0)
	active := make(map[string]bool)
	selectedFunctions := make(map[int]scalarSubquerySelection)
	ambiguousEncountered := false
	namedArgumentAmbiguous := false

	var formalSources, formalPatterns []string
	formalSourceSet, formalPatternSet := make(map[string]bool), make(map[string]bool)
	collectActualSources := func(actual []antlr.Token, actualEnv, actualLocals *scalarSubqueryScope) {
		if len(actual) == 0 || actual[0].GetInputStream() == nil {
			return
		}
		start := actual[0].GetStart()
		stop := actual[len(actual)-1].GetStop()
		if start < 0 || stop < start {
			return
		}
		budget.reserveWork(stop - start + 1)
		text := actual[0].GetInputStream().GetText(start, stop)
		// Only declarations visible where the resolved tokens were authored may
		// hide a physical source. Unrelated or later local lets cannot do so.
		budget.reserveMetadata(1, 0)
		letNames := make(map[string]bool)
		for _, scope := range []*scalarSubqueryScope{actualLocals, actualEnv} {
			for current := scope; current != nil; current = current.parent {
				budget.step()
				if !letNames[current.name] {
					budget.reserveMetadataStrings(1, current.name)
					letNames[current.name] = true
				}
			}
		}
		actualSources, actualPatterns, _ := extractPortableSourceInventory(text, text, letNames, budget)
		for _, source := range actualSources {
			if !formalSourceSet[source] {
				budget.reserveMetadataStrings(1, source)
				budget.reserveOutput(1)
				formalSourceSet[source] = true
				formalSources = append(formalSources, source)
			}
		}
		for _, pattern := range actualPatterns {
			if !formalPatternSet[pattern] {
				budget.reserveMetadataStrings(1, pattern)
				budget.reserveOutput(1)
				formalPatternSet[pattern] = true
				formalPatterns = append(formalPatterns, pattern)
			}
		}
	}
	collectFormalActuals := func(function scalarSubqueryBinding, bound [][]antlr.Token, valid bool, env, locals *scalarSubqueryScope) {
		if !valid {
			return
		}
		for index, formal := range function.formals {
			budget.step()
			if !formal.tabular || index >= len(bound) || len(bound[index]) == 0 {
				continue
			}
			actual, actualEnv, actualLocals := resolveScalarActualScoped(bound[index], env, locals, budget)
			collectActualSources(actual, actualEnv, actualLocals)
		}
	}
	// Record call-site bindings independently of discovery order. A later sibling
	// can reveal a scalar subquery after an earlier call has already been visited.
	type scalarActualCall struct {
		function    scalarSubqueryBinding
		bound       [][]antlr.Token
		valid       bool
		env, locals *scalarSubqueryScope
	}
	var calls []scalarActualCall
	recordCall := func(function scalarSubqueryBinding, bound [][]antlr.Token, valid bool, env, locals *scalarSubqueryScope) {
		budget.reserveMetadata(1, 0)
		calls = append(calls, scalarActualCall{function, bound, valid, env, locals})
	}
	var inspect func([]antlr.Token, *scalarSubqueryScope, *scalarSubqueryScope, string, bool) bool
	inspect = func(expression []antlr.Token, env, locals *scalarSubqueryScope, scope string, checkScalar bool) bool {
		subqueryFound := false
		if checkScalar {
			tabular, ambiguous := classifyReachableToScalar(expression, env, locals, true, budget)
			subqueryFound = tabular || ambiguous
			ambiguousEncountered = ambiguousEncountered || ambiguous
		}
		ignored := make(map[int]bool)
		if !checkScalar {
			markTabularToScalarArguments(expression, env, locals, ignored, budget)
		}
		for i, token := range expression {
			budget.step()
			if ignored[i] || (!isKQLNameToken(token) && token.GetTokenType() != KQLLexerCLIENT_PARAMETER) {
				continue
			}
			// Named-argument labels belong to the call syntax. They are never
			// lexical reads, even when a label shadows a visible function/table.
			if i+1 < len(expression) && expression[i+1].GetTokenType() == KQLLexerASSIGN {
				continue
			}
			name := scalarBodyName(token, budget)
			// At the selected query level, follow only function calls. Bare scalar
			// names are handled separately as possible let-vs-column ambiguity.
			if scope == "root" && rootReferences[name]&1 == 0 {
				continue
			}
			if i > 0 && (expression[i-1].GetTokenType() == KQLLexerDOT || expression[i-1].GetTokenType() == KQLLexerQUESTIONDOT || expression[i-1].GetTokenType() == KQLLexerPIPE) {
				continue
			}
			local, ok := scalarSubqueryLookup(locals, name, budget)
			if ok {
				if local.formal {
					continue
				}
				key := local.id
				if active[key] {
					ambiguousEncountered = true
					subqueryFound = true
					continue
				}
				active[key] = true
				if local.function {
					args, isCall := scalarCallArguments(expression, i, budget)
					if !isCall {
						delete(active, key)
						continue
					}
					bound, valid := bindScalarActuals(local.formals, args, budget)
					if !valid && hasTabularScalarFormal(local.formals) {
						namedArgumentAmbiguous = true
					}
					recordCall(local, bound, valid, env, locals)
					invocationLocals := scalarInvocationLocals(local, bound, valid, env, locals, budget)
					if inspect(local.body, local.env, invocationLocals, key, true) {
						if local.declarationToken >= 0 {
							budget.reserveMetadata(1, 0)
							selectedFunctions[local.declarationToken] = scalarSubquerySelection{tabularResult: local.tabular, boundBareResult: local.boundBareResult}
						}
						subqueryFound = true
					}
				} else if inspect(local.rhs, local.env, local.localEnv, key, true) {
					if local.declarationToken >= 0 {
						budget.reserveMetadata(1, 0)
						selectedFunctions[local.declarationToken] = scalarSubquerySelection{tabularResult: local.tabular, boundBareResult: local.boundBareResult}
					}
					subqueryFound = true
				}
				delete(active, key)
				continue
			}
			entry, ok := scalarSubqueryLookup(env, name, budget)
			if !ok {
				continue
			}
			if entry.function && (i+1 >= len(expression) || expression[i+1].GetTokenType() != KQLLexerLPAREN) && (scope == "root" || len(expression) != 1) {
				continue
			}
			if active[entry.id] {
				ambiguousEncountered = true
				subqueryFound = true
				continue
			}
			budget.reserveMetadata(1, len(entry.id))
			active[entry.id] = true
			if entry.function {
				args, isCall := scalarCallArguments(expression, i, budget)
				if !isCall {
					delete(active, entry.id)
					continue
				}
				bound, valid := bindScalarActuals(entry.formals, args, budget)
				if !valid && hasTabularScalarFormal(entry.formals) {
					namedArgumentAmbiguous = true
				}
				recordCall(entry, bound, valid, env, locals)
				invocationLocals := scalarInvocationLocals(entry, bound, valid, env, locals, budget)
				if inspect(entry.body, entry.env, invocationLocals, entry.id, true) {
					if entry.declarationToken >= 0 {
						budget.reserveMetadata(1, 0)
						selectedFunctions[entry.declarationToken] = scalarSubquerySelection{tabularResult: entry.tabular, boundBareResult: entry.boundBareResult}
					}
					subqueryFound = true
				}
			} else if inspect(entry.rhs, entry.env, entry.localEnv, entry.id, true) {
				if entry.declarationToken >= 0 {
					selectedFunctions[entry.declarationToken] = scalarSubquerySelection{tabularResult: entry.tabular, boundBareResult: entry.boundBareResult}
				}
				subqueryFound = true
			}
			delete(active, entry.id)
		}
		return subqueryFound
	}
	possible := false
	root := tokens[usageStart:]
	for i, token := range root {
		budget.step()
		if !isKQLNameToken(token) {
			continue
		}
		name := tabularBindingName(token.GetText(), budget)
		if rootReferences[name]&2 == 0 {
			continue
		}
		if entry, ok := scalarSubqueryLookup(scalarSubqueryBindings, name, budget); ok && !entry.function {
			if inspect(root[i:i+1], scalarSubqueryBindings, nil, "binding-probe", true) {
				possible = true
			}
		}
	}
	// The selected query can contain a pipe-free toscalar argument directly;
	// unlike a nested pipeline, that tabular dependency has no rowset node in
	// the public graph. Unknown bare names are deliberately ambiguous here:
	// without catalog state they may be either a scalar binding or a table.
	rootTabular, rootAmbiguous := classifyReachableToScalar(root, scalarSubqueryBindings, nil, false, budget)
	found := inspect(root, scalarSubqueryBindings, nil, "root", false) || possible || rootTabular || rootAmbiguous
	for _, call := range calls {
		budget.step()
		if found && call.function.declarationToken >= 0 {
			budget.reserveMetadata(1, 0)
			selectedFunctions[call.function.declarationToken] = scalarSubquerySelection{tabularResult: call.function.tabular, boundBareResult: call.function.boundBareResult}
		}
		collectFormalActuals(call.function, call.bound, call.valid, call.env, call.locals)
		if found && call.function.tabular && call.function.boundBareResult {
			// Resolve the simple return in the actual invocation's captured scope.
			// Its declaration identity must never become a physical source name.
			invocation := scalarInvocationLocals(call.function, call.bound, call.valid, call.env, call.locals, budget)
			actual, actualEnv, actualLocals := resolveScalarActualScoped(call.function.body, call.function.env, invocation, budget)
			collectActualSources(actual, actualEnv, actualLocals)
		}
	}
	return found, possible || rootAmbiguous || ambiguousEncountered, selectedFunctions, formalSources, formalPatterns, namedArgumentAmbiguous
}

func hasTabularScalarFormal(formals []scalarSubqueryFormal) bool {
	for _, formal := range formals {
		if formal.tabular {
			return true
		}
	}
	return false
}

func classifyReachableToScalar(tokens []antlr.Token, env, locals *scalarSubqueryScope, includePipes bool, budget *parseBudget) (bool, bool) {
	tabular, ambiguous := false, false
	for i := 0; i < len(tokens); i++ {
		budget.step()
		_, argument, ok := scalarToScalarArgument(tokens, i, budget)
		if !ok {
			continue
		}
		// Existing pipeline extraction represents piped toscalar inputs as a
		// nested query. Do not duplicate that edge with an unsupported marker.
		if containsRootKQLTokenType(argument, KQLLexerPIPE, budget) {
			if includePipes {
				tabular = true
			}
			continue
		}
		state := classifyToScalarArgument(argument, env, locals, budget)
		switch state {
		case 1:
			tabular = true
		case 2:
			ambiguous = true
		}
	}
	return tabular, ambiguous
}

func containsRootKQLTokenType(tokens []antlr.Token, tokenType int, budget *parseBudget) bool {
	for len(tokens) >= 2 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingKQLToken(tokens, 0, budget) == len(tokens)-1 {
		tokens = tokens[1 : len(tokens)-1]
	}
	return containsTopLevelKQLTokenType(tokens, tokenType, budget)
}

// classifyToScalarArgument returns 0 for scalar, 1 for known tabular, and 2
// when binding/return shape cannot be established from the query itself.
func classifyToScalarArgument(argument []antlr.Token, env, locals *scalarSubqueryScope, budget *parseBudget) uint8 {
	for len(argument) >= 2 && argument[0].GetTokenType() == KQLLexerLPAREN && matchingKQLToken(argument, 0, budget) == len(argument)-1 {
		argument = argument[1 : len(argument)-1]
	}
	if len(argument) == 0 {
		return 2
	}
	if containsTopLevelKQLTokenType(argument, KQLLexerPIPE, budget) {
		return 1
	}
	if argument[0].GetTokenType() == KQLLexerDATATABLE || argument[0].GetTokenType() == KQLLexerEXTERNALDATA || argument[0].GetTokenType() == KQLLexerUNION || argument[0].GetTokenType() == KQLLexerRANGE || argument[0].GetTokenType() == KQLLexerPRINT || argument[0].GetTokenType() == KQLLexerSEARCH || argument[0].GetTokenType() == KQLLexerFIND {
		return 1
	}
	if isKQLNameToken(argument[0]) {
		name := scalarBodyName(argument[0], budget)
		if len(argument) == 1 {
			if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
				if binding.tabular {
					return 1
				}
				return 0
			}
			if binding, ok := scalarSubqueryLookup(env, name, budget); ok {
				if binding.tabular {
					return 1
				}
				return 0
			}
			return 2
		}
		if argument[1].GetTokenType() == KQLLexerLPAREN {
			if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
				if binding.function {
					if binding.tabular {
						return 1
					}
					return 0
				}
				return 2
			}
			if binding, ok := scalarSubqueryLookup(env, name, budget); ok {
				if binding.function {
					if binding.tabular {
						return 1
					}
					return 0
				}
				return 2
			}
			switch name {
			case "materialize", "table", "database", "cluster", "workspace", "app", "externaldata", "datatable":
				return 1
			default:
				if referenceScalarBuiltin(name) {
					return 0
				}
				return 2
			}
		}
	}
	if provenTabularTokenExpression(argument, budget) {
		return 1
	}
	if expressionIsTabular(argument, env, locals, budget) {
		return 1
	}
	return 0
}

func scalarExpressionReferenceTokens(tree antlr.Tree, budget *parseBudget) map[string]uint8 {
	budget.reserveMetadata(1, 0)
	references := make(map[string]uint8)
	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		if node == nil {
			return
		}
		budget.step()
		if _, ok := node.(*LetStatementContext); ok {
			return
		}
		if call, ok := node.(*FunctionCallContext); ok && call.Identifier() != nil && call.Identifier().GetStart() != nil {
			name := tabularBindingName(call.Identifier().GetText(), budget)
			if _, ok := references[name]; !ok {
				budget.reserveMetadataStrings(1, name)
			}
			references[name] |= 1
		}
		if primary, ok := node.(*PrimaryExpressionContext); ok {
			if call := primary.FunctionCall(); call != nil && call.Identifier() != nil && call.Identifier().GetStart() != nil {
				name := tabularBindingName(call.Identifier().GetText(), budget)
				if _, ok := references[name]; !ok {
					budget.reserveMetadataStrings(1, name)
				}
				references[name] |= 1
			} else if identifier := primary.Identifier(); identifier != nil && identifier.GetStart() != nil {
				name := tabularBindingName(identifier.GetText(), budget)
				if _, ok := references[name]; !ok {
					budget.reserveMetadataStrings(1, name)
				}
				references[name] |= 2
			}
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(tree)
	return references
}

func expressionIsTabular(tokens []antlr.Token, env, locals *scalarSubqueryScope, budget *parseBudget) bool {
	for len(tokens) >= 2 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingKQLToken(tokens, 0, budget) == len(tokens)-1 {
		tokens = tokens[1 : len(tokens)-1]
	}
	if len(tokens) == 0 {
		return false
	}
	// toscalar always produces a scalar value, even when its argument contains
	// a tabular pipeline. Classify the wrapper before scanning for pipes so a
	// scalar let such as `Q = toscalar(U | count)` cannot become tabular.
	if len(tokens) > 1 && tokens[0].GetTokenType() == KQLLexerTOSCALAR && tokens[1].GetTokenType() == KQLLexerLPAREN {
		return false
	}
	if containsKQLTokenType(tokens, KQLLexerPIPE, budget) {
		return true
	}
	switch tokens[0].GetTokenType() {
	case KQLLexerDATATABLE, KQLLexerEXTERNALDATA, KQLLexerUNION, KQLLexerRANGE, KQLLexerPRINT, KQLLexerSEARCH, KQLLexerFIND:
		return true
	}
	if !isKQLNameToken(tokens[0]) && tokens[0].GetTokenType() != KQLLexerCLIENT_PARAMETER {
		return false
	}
	name := scalarBodyName(tokens[0], budget)
	if len(tokens) == 1 {
		if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
			return binding.tabular
		}
		if binding, ok := scalarSubqueryLookup(env, name, budget); ok {
			return binding.tabular
		}
		return true
	}
	if len(tokens) > 1 && tokens[1].GetTokenType() == KQLLexerLPAREN {
		if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
			return binding.function && binding.tabular
		}
		if binding, ok := scalarSubqueryLookup(env, name, budget); ok {
			return binding.function && binding.tabular
		}
		if referenceScalarBuiltin(name) {
			return false
		}
		switch strings.ToLower(name) {
		case "materialize", "table", "database", "cluster", "workspace", "app", "externaldata", "datatable":
			return true
		}
		// An unresolved callable may be a tabular user function. Do not silently
		// classify its result as scalar without binding or catalog evidence.
		return true
	}
	return provenTabularTokenExpression(tokens, budget)
}

func provenTabularTokenExpression(tokens []antlr.Token, budget *parseBudget) bool {
	if len(tokens) == 0 || tokens[0].GetInputStream() == nil {
		return false
	}
	span := tokens[len(tokens)-1].GetStop() - tokens[0].GetStart() + 1
	if span <= 0 {
		return false
	}
	budget.reserveWork(span)
	text := tokens[0].GetInputStream().GetText(tokens[0].GetStart(), tokens[len(tokens)-1].GetStop())
	return provenTabularSource(text, budget)
}

func provenTabularFunctionBody(rhs []antlr.Token, close, bodyClose int, budget *parseBudget) bool {
	if close < 0 || bodyClose <= close+1 || bodyClose >= len(rhs) || rhs[close+1].GetTokenType() != KQLLexerLBRACE {
		return false
	}
	return expressionIsTabular(rhs[close+2:bodyClose], nil, nil, budget)
}

func matchingKQLToken(tokens []antlr.Token, open int, budget *parseBudget) int {
	if open < 0 || open >= len(tokens) || tokens[open].GetTokenType() != KQLLexerLPAREN {
		return -1
	}
	depth := 0
	for i := open; i < len(tokens); i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func scalarToScalarArgument(tokens []antlr.Token, start int, budget *parseBudget) (int, []antlr.Token, bool) {
	if start+1 >= len(tokens) || tokens[start].GetTokenType() != KQLLexerTOSCALAR || tokens[start+1].GetTokenType() != KQLLexerLPAREN {
		return start, nil, false
	}
	end := matchingKQLToken(tokens, start+1, budget)
	if end < 0 {
		return start, nil, false
	}
	return end, tokens[start+2 : end], true
}

func isTabularToScalarArgument(argument []antlr.Token, env, locals *scalarSubqueryScope, budget *parseBudget) bool {
	for len(argument) >= 2 && argument[0].GetTokenType() == KQLLexerLPAREN && matchingKQLToken(argument, 0, budget) == len(argument)-1 {
		argument = argument[1 : len(argument)-1]
	}
	if containsKQLTokenType(argument, KQLLexerPIPE, budget) {
		return true
	}
	if len(argument) == 1 && isKQLNameToken(argument[0]) {
		name := tabularBindingName(argument[0].GetText(), budget)
		if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
			return binding.tabular
		}
		return expressionIsTabular(argument, env, locals, budget)
	}
	if len(argument) > 0 && isKQLNameToken(argument[0]) {
		name := tabularBindingName(argument[0].GetText(), budget)
		if len(argument) > 1 && argument[1].GetTokenType() == KQLLexerLPAREN {
			if binding, ok := scalarSubqueryLookup(locals, name, budget); ok {
				return !binding.formal && binding.function && binding.tabular
			}
			if binding, ok := scalarSubqueryLookup(env, name, budget); ok {
				return binding.function && binding.tabular
			}
			switch strings.ToLower(name) {
			case "materialize", "table", "database", "cluster", "workspace", "app", "externaldata", "datatable":
				return true
			}
		}
	}
	return expressionIsTabular(argument, env, locals, budget)
}

func markTabularToScalarArguments(tokens []antlr.Token, env, locals *scalarSubqueryScope, ignored map[int]bool, budget *parseBudget) {
	for i := 0; i < len(tokens); i++ {
		budget.step()
		end, argument, ok := scalarToScalarArgument(tokens, i, budget)
		if !ok {
			continue
		}
		if isTabularToScalarArgument(argument, env, locals, budget) {
			for j := i; j <= end; j++ {
				budget.step()
				ignored[j] = true
			}
		}
		i = end
	}
}

func isKQLNameToken(token antlr.Token) bool {
	if token == nil {
		return false
	}
	switch token.GetTokenType() {
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER, KQLLexerCLIENT_PARAMETER:
		return true
	default:
		return false
	}
}

type tabularUDFReference struct {
	name string
	bare bool
}

func letRHSBindingReferences(tokens []antlr.Token, bindings map[string]tabularUDFBinding, budget *parseBudget) []tabularUDFReference {
	var references []tabularUDFReference
	seen := make(map[tabularUDFReference]bool)
	for i, token := range tokens {
		budget.step()
		name := tabularBindingName(token.GetText(), budget)
		_, found := bindings[name]
		if !found {
			continue
		}
		call := i+1 < len(tokens) && tokens[i+1].GetTokenType() == KQLLexerLPAREN
		if !isTabularSourceReference(tokens, i, budget) {
			continue
		}
		key := tabularUDFReference{name: name, bare: !call}
		if !seen[key] {
			budget.reserveMetadataStrings(1, name)
			budget.reserveWork(1)
			references = append(references, key)
			seen[key] = true
		}
	}
	return references
}

func isTabularSourceReference(tokens []antlr.Token, at int, budget *parseBudget) bool {
	end := at
	if at+1 < len(tokens) && tokens[at+1].GetTokenType() == KQLLexerLPAREN {
		end = matchingParen(tokens, at+1, budget)
		if end < 0 {
			return false
		}
	}
	if isRootTabularSourceReference(tokens, at, end, budget) {
		return true
	}
	start := at
	for start > 0 && end+1 < len(tokens) && tokens[start-1].GetTokenType() == KQLLexerLPAREN {
		budget.step()
		if matchingParen(tokens, start-1, budget) != end+1 {
			break
		}
		start--
		end++
	}
	if start == 0 {
		return false
	}
	previous := tokens[start-1].GetTokenType()
	switch previous {
	case KQLLexerUNION, KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerMATERIALIZE, KQLLexerIN, KQLLexerIN_CS, KQLLexerNOT_IN, KQLLexerNOT_IN_CS:
		return true
	}
	if previous == KQLLexerKIND || previous == KQLLexerASSIGN || isJoinFlavor(previous) {
		for i := start - 1; i >= 0; i-- {
			budget.step()
			switch tokens[i].GetTokenType() {
			case KQLLexerJOIN, KQLLexerLOOKUP:
				return true
			case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerON, KQLLexerCOMMA:
				return false
			}
		}
	}
	if previous != KQLLexerCOMMA {
		return false
	}
	depth := 0
	for i := 0; i < start-1; i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
		case KQLLexerUNION:
			if depth == 0 {
				return true
			}
		case KQLLexerPIPE, KQLLexerSEMICOLON:
			if depth == 0 {
				return false
			}
		}
	}
	return false
}

func isRootTabularSourceReference(tokens []antlr.Token, at, end int, budget *parseBudget) bool {
	first := 0
	for first < len(tokens) && tokens[first].GetTokenType() == KQLLexerLPAREN {
		budget.step()
		first++
	}
	if at != first {
		return false
	}
	after := end + 1
	for after < len(tokens) && tokens[after].GetTokenType() == KQLLexerRPAREN {
		budget.step()
		after++
	}
	return after == len(tokens) || tokens[after].GetTokenType() == KQLLexerPIPE
}

func matchingParen(tokens []antlr.Token, open int, budget *parseBudget) int {
	if open < 0 || open >= len(tokens) || tokens[open].GetTokenType() != KQLLexerLPAREN {
		return -1
	}
	depth := 0
	for i := open; i < len(tokens); i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isJoinFlavor(tokenType int) bool {
	switch tokenType {
	case KQLLexerINNER, KQLLexerOUTER, KQLLexerLEFT, KQLLexerRIGHT, KQLLexerFULL, KQLLexerLEFTSEMI, KQLLexerRIGHTSEMI, KQLLexerLEFTANTI, KQLLexerRIGHTANTI, KQLLexerLEFTOUTER, KQLLexerRIGHTOUTER, KQLLexerFULLOUTER, KQLLexerINNERUNIQUE, KQLLexerANTI, KQLLexerSEMI:
		return true
	default:
		return false
	}
}

func findLetRHSBoundary(tokens []antlr.Token, start int, budget *parseBudget) int {
	paren, brace, bracket := 0, 0, 0
	for i := start; i < len(tokens); i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			paren++
		case KQLLexerRPAREN:
			paren--
		case KQLLexerLBRACE:
			brace++
		case KQLLexerRBRACE:
			brace--
		case KQLLexerLBRACKET, KQLLexerENTITY_GROUP_OPEN:
			bracket++
		case KQLLexerRBRACKET:
			bracket--
		case KQLLexerSEMICOLON:
			if paren == 0 && brace == 0 && bracket == 0 {
				return i
			}
		}
	}
	return len(tokens)
}

func tabularFunctionShape(rhs []antlr.Token, budget *parseBudget) (int, int, int, bool) {
	if len(rhs) == 0 {
		return -1, -1, -1, false
	}
	open := 0
	view := rhs[0].GetTokenType() == KQLLexerVIEW
	if view {
		open = 1
	}
	if open >= len(rhs) || rhs[open].GetTokenType() != KQLLexerLPAREN {
		return -1, -1, -1, false
	}
	depth := 0
	close := -1
	for i := open; i < len(rhs); i++ {
		budget.step()
		switch rhs[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				close = i
			}
		}
		if close >= 0 {
			break
		}
	}
	if close >= 0 && close+1 < len(rhs) && rhs[close+1].GetTokenType() == KQLLexerCLIENT_PARAMETER {
		return open, close, close + 1, true
	}
	if close < 0 || close+1 >= len(rhs) || rhs[close+1].GetTokenType() != KQLLexerLBRACE {
		return -1, -1, -1, false
	}
	braceDepth := 0
	bodyClose := -1
	for i := close + 1; i < len(rhs); i++ {
		budget.step()
		switch rhs[i].GetTokenType() {
		case KQLLexerLBRACE:
			braceDepth++
		case KQLLexerRBRACE:
			braceDepth--
			if braceDepth == 0 {
				bodyClose = i
			}
		}
		if bodyClose >= 0 {
			break
		}
	}
	return open, close, bodyClose, bodyClose >= 0
}

func parametersAllowBareCall(tokens []antlr.Token, budget *parseBudget) bool {
	if len(tokens) == 0 {
		return true
	}
	depth := 0
	required := false
	parameterStart := 0
	for i := 0; i <= len(tokens); i++ {
		budget.step()
		atEnd := i == len(tokens)
		if !atEnd {
			switch tokens[i].GetTokenType() {
			case KQLLexerLPAREN:
				depth++
			case KQLLexerRPAREN:
				depth--
			case KQLLexerCOMMA:
				if depth == 0 {
					required = required || !parameterHasDefault(tokens[parameterStart:i], budget)
					parameterStart = i + 1
				}
			}
		}
		if atEnd {
			required = required || !parameterHasDefault(tokens[parameterStart:i], budget)
		}
	}
	return !required
}

func parameterHasDefault(tokens []antlr.Token, budget *parseBudget) bool {
	for _, token := range tokens {
		budget.step()
		if token.GetTokenType() == KQLLexerASSIGN {
			return true
		}
	}
	return false
}

// Equivalent bracket quoting denotes the same case-sensitive binding identity.
func tabularBindingName(name string, budget *parseBudget) string {
	if strings.HasPrefix(name, "[") {
		if decoded, valid := decodedColumnName(name, budget); valid {
			return decoded
		}
	}
	return name
}

func tableNameIdentifier(ctx ITableNameContext, budget *parseBudget) (string, bool) {
	if ctx == nil || ctx.QualifiedTableName() != nil || ctx.DatabaseTableName() != nil {
		return "", false
	}
	if ctx.Identifier() != nil {
		budget.step()
		return ctx.Identifier().GetText(), true
	}
	if ctx.QUOTED_IDENTIFIER() != nil {
		budget.step()
		return tabularBindingName(ctx.QUOTED_IDENTIFIER().GetText(), budget), true
	}
	return "", false
}

func isTabularUDFDefinition(statement IStatementContext) bool {
	if statement == nil || statement.LetStatement() == nil {
		return false
	}
	let := statement.LetStatement()
	return isTabularUDFLet(let) || let.ViewExpression() != nil || let.FunctionBody() != nil
}

func isTabularUDFLet(let ILetStatementContext) bool {
	if let == nil || let.LPAREN() == nil {
		return false
	}
	if let.TabularExpression() != nil || let.UnionOperator() != nil {
		return true
	}
	return isTabularFunctionBody(let.FunctionBody())
}

// A compact function body such as {q} is lexed as a client parameter;
// spaced { q } can be parsed as a table reference. In either form an exact
// reference to a scalar formal returns a scalar, not a tabular result.
func returnsScalarFormal(let ILetStatementContext) bool {
	parameters := let.FunctionParameters()
	if parameters == nil {
		return false
	}
	var name string
	if body := let.FunctionBody(); body != nil {
		if len(body.AllFunctionBodyLet()) != 0 {
			return false
		}
		if body.CLIENT_PARAMETER() != nil {
			name = strings.TrimSuffix(strings.TrimPrefix(body.CLIENT_PARAMETER().GetText(), "{"), "}")
		} else if body.TabularExpression() != nil && body.UnionOperator() == nil && len(body.AllPIPE()) == 0 {
			name = body.TabularExpression().GetText()
		}
	} else if let.TabularExpression() != nil && let.UnionOperator() == nil && len(let.AllPIPE()) == 0 {
		name = let.TabularExpression().GetText()
	}
	if name == "" {
		return false
	}
	for _, parameter := range parameters.AllFunctionParameter() {
		if parameter.Identifier() != nil && parameter.Identifier().GetText() == name {
			return parameter.TypeSpecifier() != nil && parameter.TabularParameterType() == nil
		}
	}
	return false
}

func isTabularFunctionBody(body IFunctionBodyContext) bool {
	return body != nil && (body.TabularExpression() != nil || body.UnionOperator() != nil || body.CLIENT_PARAMETER() != nil)
}

func tabularUDFDefinitionTokens(tokens []antlr.Token, budget *parseBudget) ([]antlr.Token, bool) {
	first := -1
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel {
			first = i
			break
		}
	}
	if first < 0 {
		return nil, false
	}
	tokens = significantKQLTokens(tokens, budget)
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
		if tokens[i].GetTokenType() != KQLLexerLET || i+2 >= len(tokens) || tokens[i+2].GetTokenType() != KQLLexerASSIGN {
			return nil, false
		}
		end := findLetRHSBoundary(tokens, i+3, budget)
		rhs := tokens[i+3 : end]
		if _, _, _, candidate := tabularFunctionShape(rhs, budget); candidate || containsKQLTokenType(rhs, KQLLexerTOSCALAR, budget) {
			return tokens, true
		}
		i = end
		if i >= len(tokens) || tokens[i].GetTokenType() != KQLLexerSEMICOLON {
			return nil, false
		}
		i++
	}
	return nil, false
}

func containsKQLTokenType(tokens []antlr.Token, tokenType int, budget *parseBudget) bool {
	for _, token := range tokens {
		budget.step()
		if token.GetTokenType() == tokenType {
			return true
		}
	}
	return false
}

// containsTopLevelKQLTokenType ignores tokens inside nested expressions. A
// pipe in a nested toscalar or membership subquery does not represent a pipe
// belonging to the enclosing toscalar argument.
func containsTopLevelKQLTokenType(tokens []antlr.Token, tokenType int, budget *parseBudget) bool {
	paren, bracket, brace := 0, 0, 0
	for _, token := range tokens {
		budget.step()
		kind := token.GetTokenType()
		if kind == tokenType && paren == 0 && bracket == 0 && brace == 0 {
			return true
		}
		switch kind {
		case KQLLexerLPAREN:
			paren++
		case KQLLexerRPAREN:
			if paren > 0 {
				paren--
			}
		case KQLLexerLBRACKET:
			bracket++
		case KQLLexerRBRACKET:
			if bracket > 0 {
				bracket--
			}
		case KQLLexerLBRACE:
			brace++
		case KQLLexerRBRACE:
			if brace > 0 {
				brace--
			}
		}
	}
	return false
}

// walkKQLQuery skips function bodies while retaining the existing walk for
// ordinary let values and the selected query expression.
func walkKQLQuery(extractor *conditionExtractor, tree IQueryContext) {
	if tree == nil {
		return
	}
	for _, statement := range tree.AllStatement() {
		if isTabularUDFDefinition(statement) {
			continue
		}
		antlr.ParseTreeWalkerDefault.Walk(extractor, statement)
	}
	if tree.TabularExpression() != nil {
		antlr.ParseTreeWalkerDefault.Walk(extractor, tree.TabularExpression())
	}
}

func removeUsedUDFSourceNames(sources []string, usage *tabularUDFUsage, budget *parseBudget) []string {
	if usage == nil || len(usage.symbols) == 0 {
		return sources
	}
	budget.reserveWork(len(sources))
	budget.reserveOutput(len(sources))
	out := make([]string, 0, len(sources))
	for _, source := range sources {
		budget.step()
		if usage.symbols[source] {
			continue
		}
		out = append(out, source)
	}
	return out
}

func scalarFunctionDecls(usage *tabularUDFUsage) map[int]scalarSubquerySelection {
	if usage == nil || !usage.scalarSubquery {
		return nil
	}
	return usage.scalarFunctionDecls
}

func tabularUDFDiagnostic(errors []string, usage *tabularUDFUsage, budget *parseBudget) []string {
	if usage == nil || len(usage.functions) == 0 && !usage.scalarSubquery && !usage.namedArgumentAmbiguous {
		return errors
	}
	for _, message := range errors {
		if strings.Contains(message, "tabular user-defined function dataflow") {
			return errors
		}
	}
	if usage.scalarSubquery {
		message := "unsupported scalar subquery dataflow: reachable toscalar expressions over tabular results are not represented"
		if usage.scalarSubqueryAmbiguous {
			message = "incomplete scalar subquery dataflow: a scalar let reference may resolve to a toscalar tabular subquery or a row column; the binding is unresolved without schema"
		}
		budget.reserveMetadataStrings(1, message)
		budget.reserveOutput(1)
		errors = append(errors, message)
	}
	if usage.namedArgumentAmbiguous {
		message := "incomplete named-argument dataflow: a function call with tabular formals has malformed, duplicate, or unknown named arguments"
		budget.reserveMetadataStrings(1, message)
		budget.reserveOutput(1)
		errors = append(errors, message)
	}
	if len(usage.functions) == 0 {
		return errors
	}
	names := make([]string, 0, len(usage.functions))
	budget.reserveWork(len(usage.functions))
	for name := range usage.functions {
		budget.step()
		budget.reserveMetadataStrings(1, name)
		names = append(names, name)
	}
	sort.Strings(names)
	budget.reserveWork(len(names))
	for range names {
		budget.step()
	}
	message := "unsupported tabular user-defined function dataflow for " + strings.Join(names, ", ") + ": source and predicate ownership inside query-defined tabular functions is not represented"
	budget.reserveMetadataStrings(1, message)
	budget.reserveOutput(1)
	return append(errors, message)
}

// Source inventory must not interpret function-local statements as query inputs.
// Preserve offsets and line breaks for the selector and source mapping helpers.
func maskFunctionDeclarations(query string, budget *parseBudget) string {
	return maskFunctionDeclarationsExcept(query, budget, nil)
}

// maskFunctionDeclarationsExcept keeps only function declarations whose name
// token is selected by the reachable scalar-source analysis. Unselected
// functions remain hidden from the authored source inventory.
func maskFunctionDeclarationsExcept(query string, budget *parseBudget, selected map[int]bool) string {
	if !strings.Contains(query, "{") {
		return query
	}
	tokens := searchTokens(query, budget)
	var masked []byte
	var runeBytes []int
	for i := 0; i+3 < len(tokens); i++ {
		budget.step()
		if tokens[i].GetTokenType() != KQLLexerLET || tokens[i+2].GetTokenType() != KQLLexerASSIGN {
			continue
		}
		end := findLetRHSBoundary(tokens, i+3, budget)
		if _, _, _, candidate := tabularFunctionShape(tokens[i+3:end], budget); !candidate {
			continue
		}
		if selected != nil && selected[tokens[i+1].GetTokenIndex()] {
			// Continue through the retained function body so local function
			// declarations can still be masked independently when unreachable.
			continue
		}
		if masked == nil {
			budget.reserveWork(len(query))
			masked = []byte(query)
			runeBytes = newKQLRuneByteIndex(query, budget)
		}
		stop := len(query)
		if end < len(tokens) {
			stop = runeBytes[tokens[end].GetStart()]
		}
		for at := runeBytes[tokens[i].GetStart()]; at < stop; at++ {
			budget.step()
			if masked[at] != '\n' && masked[at] != '\r' {
				masked[at] = ' '
			}
		}
		i = end
	}
	if masked == nil {
		return query
	}
	return string(masked)
}
