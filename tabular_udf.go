package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type tabularUDFBinding struct {
	tabular  bool
	bareCall bool
	rhs      []antlr.Token
}

type tabularUDFUsage struct {
	functions map[string]bool
	symbols   map[string]bool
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
	astTabular := make(map[string]bool)
	astKnown := make(map[string]bool)
	if query != nil {
		budget.reserveWork(len(query.AllStatement()))
		for _, statement := range query.AllStatement() {
			budget.step()
			let := statement.LetStatement()
			if let == nil {
				continue
			}
			var name string
			if let.Identifier() != nil {
				name = let.Identifier().GetText()
			} else if let.QUOTED_IDENTIFIER() != nil {
				name = let.QUOTED_IDENTIFIER().GetText()
			} else {
				continue
			}
			name = tabularBindingName(name, budget)
			budget.reserveMetadataStrings(1, name)
			astKnown[name] = true
			astTabular[name] = isTabularUDFLet(let) || let.ViewExpression() != nil
		}
	}

	bindings := make(map[string]tabularUDFBinding)
	usageStart := 0
	for i := 0; i < len(tokens); {
		budget.step()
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
		if tabularFunction, open, close, bodyClose, candidate := tabularFunctionShape(rhs, budget); candidate {
			if known, ok := astKnown[name]; ok {
				binding.tabular = known && astTabular[name]
			} else if tabularFunction {
				binding.tabular = tabularBodyIsExpression(rhs, open, close, bodyClose, budget)
			}
			if open >= 0 && close >= open {
				binding.bareCall = parametersAllowBareCall(rhs[open+1:close], budget)
			}
		}
		bindings[name] = binding // later let bindings shadow earlier ones
		i = rhsEnd
		if i < len(tokens) && tokens[i].GetTokenType() == KQLLexerSEMICOLON {
			i++ // the query expression starts after the last declaration
			continue
		}
		usageStart = i
		break
	}
	if usageStart == 0 {
		usageStart = len(tokens)
	}
	if len(bindings) == 0 {
		return nil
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
		return nil
	}
	return usage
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

func tabularFunctionShape(rhs []antlr.Token, budget *parseBudget) (bool, int, int, int, bool) {
	if len(rhs) == 0 {
		return false, -1, -1, -1, false
	}
	open := 0
	view := rhs[0].GetTokenType() == KQLLexerVIEW
	if view {
		open = 1
	}
	if open >= len(rhs) || rhs[open].GetTokenType() != KQLLexerLPAREN {
		return false, -1, -1, -1, false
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
		return true, open, close, close + 1, true
	}
	if close < 0 || close+1 >= len(rhs) || rhs[close+1].GetTokenType() != KQLLexerLBRACE {
		return false, -1, -1, -1, false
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
	return true, open, close, bodyClose, bodyClose >= 0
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

func tabularBodyIsExpression(rhs []antlr.Token, open, close, bodyClose int, budget *parseBudget) bool {
	if open >= 0 && close+1 < len(rhs) && rhs[close+1].GetTokenType() == KQLLexerCLIENT_PARAMETER {
		return true // A compact single-name body is ambiguous; retain tabular ownership.
	}
	if bodyClose <= close+1 || open < 0 {
		return false
	}
	body := rhs[close+1].GetInputStream().GetText(rhs[close+1].GetStart(), rhs[bodyClose].GetStop())
	// This expression-shape probe runs after the authored selector inventory
	// has validated raw selector contents. Adapt only a private copy so the
	// parser can classify a valid tabular body even when it contains postfix
	// selectors; the main batch declaration parser applies the same adapter.
	wrapped := "() " + body
	stream := preflight(wrapped, budget, false, nil)
	tokens := stream.GetAllTokens()
	wrapped = normalizeBatchFunctionBodySelectors(wrapped, tokens, budget)
	bodyStart, bodyEnd := strings.IndexByte(wrapped, '{'), strings.LastIndexByte(wrapped, '}')
	if bodyStart < 0 || bodyEnd < bodyStart {
		return false
	}
	body = wrapped[bodyStart : bodyEnd+1]
	stream = preflight(body, budget, false, nil)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	errors := &errorListener{budget: budget}
	parser.AddErrorListener(errors)
	parsed := parser.FunctionBody()
	return isTabularFunctionBody(parsed) && stream.LA(1) == antlr.TokenEOF && len(errors.errors) == 0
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
	if first < 0 || tokens[first].GetTokenType() != KQLLexerLET {
		return nil, false
	}
	tokens = significantKQLTokens(tokens, budget)
	for i := 0; i < len(tokens); {
		budget.step()
		if tokens[i].GetTokenType() != KQLLexerLET || i+2 >= len(tokens) || tokens[i+2].GetTokenType() != KQLLexerASSIGN {
			return nil, false
		}
		end := findLetRHSBoundary(tokens, i+3, budget)
		rhs := tokens[i+3 : end]
		if _, _, _, _, candidate := tabularFunctionShape(rhs, budget); candidate {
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

func tabularUDFDiagnostic(errors []string, usage *tabularUDFUsage, budget *parseBudget) []string {
	if usage == nil || len(usage.functions) == 0 {
		return errors
	}
	for _, message := range errors {
		if strings.Contains(message, "tabular user-defined function dataflow") {
			return errors
		}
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
		if _, _, _, _, candidate := tabularFunctionShape(tokens[i+3:end], budget); !candidate {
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
