package kql

import (
	"fmt"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// A binding context separates exact authored coordinates from result-local source
// mappings. The session owns immutable declarations and occurrence-owned graphs.
type kqlBindingContext struct {
	session      *kqlBindingSession
	env, locals  *scalarSubqueryScope
	path, parent string
	base         int
}
type invocationFormalOwner struct {
	declaration string
	ordinal     int
	invocation  string
}
type invocationActual struct {
	target ScopeReference
	fields []BindingColumn
	owner  invocationFormalOwner
}
type invocationOccurrence struct {
	path  string
	token int
}
type invocationEvaluation struct {
	target *ScopeReference
	id     string
}
type kqlBindingSession struct {
	resultParents       map[string]string
	declarationOrdinals map[string]int
	childRanges         map[string][]kqlByteSpan
	invocationPaths     map[string]string
	tokenPositions      map[int]int
	tokenByByte         map[int]int
	evaluations         map[string]invocationEvaluation
	handled             map[invocationOccurrence]bool
	invalidOwnership    bool
	predicateReferences map[invocationOccurrence]string
	predicateOwners     map[string]predicateBindingOwner
	pendingPredicate    invocationOccurrence
	analysis            *kqlDeclarationAnalysis
	authored            string
	runeBytes           []int
	budget              *parseBudget
	graph               *QueryBindingGraph
	envIDs              map[*scalarSubqueryScope]string
	formalOwners        map[*scalarSubqueryScope]invocationFormalOwner
	actuals             map[*scalarSubqueryScope]invocationActual
	declarations        map[string]int
	flows               map[string]*QueryDataflow
	bindingSources      map[*QueryDataflow]map[string]string
	active              map[string]bool
}

func newKQLBindingSession(query string, analysis *kqlDeclarationAnalysis, budget *parseBudget) *kqlBindingContext {
	runeBytes := analysis.runeBytes
	if runeBytes == nil {
		runeBytes = newKQLRuneByteIndex(query, budget)
	}
	s := &kqlBindingSession{analysis: analysis, authored: query, runeBytes: runeBytes, budget: budget, graph: &QueryBindingGraph{Complete: true}, envIDs: map[*scalarSubqueryScope]string{}, formalOwners: map[*scalarSubqueryScope]invocationFormalOwner{}, actuals: map[*scalarSubqueryScope]invocationActual{}, declarations: map[string]int{}, flows: map[string]*QueryDataflow{}, bindingSources: map[*QueryDataflow]map[string]string{}, active: map[string]bool{}, handled: map[invocationOccurrence]bool{}, evaluations: map[string]invocationEvaluation{}}
	budget.reserveWork(3)
	s.predicateOwners = make(map[string]predicateBindingOwner)
	budget.reserveWork(1)
	s.predicateReferences = make(map[invocationOccurrence]string)
	s.resultParents = make(map[string]string)
	s.declarationOrdinals = make(map[string]int)
	s.childRanges = make(map[string][]kqlByteSpan)
	s.invocationPaths = make(map[string]string)
	s.tokenPositions = make(map[int]int)
	s.tokenByByte = make(map[int]int)
	for i, token := range analysis.tokens {
		budget.step()
		budget.reserveWork(2)
		s.tokenPositions[token.GetTokenIndex()] = i
		if start := token.GetStart(); start >= 0 && start < len(s.runeBytes) {
			s.tokenByByte[s.runeBytes[start]] = token.GetTokenIndex()
		}
	}
	return &kqlBindingContext{session: s, env: analysis.scope, path: "/"}
}

func (s *kqlBindingSession) ensureGraph() {
	if len(s.graph.Environments) != 0 {
		return
	}
	analysis, budget := s.analysis, s.budget
	budget.reserveMetadataStrings(1, "e0")
	s.graph.Environments = []BindingEnvironment{{ID: "e0"}}
	topOrdinal := 0
	for _, scope := range analysis.declarations {
		budget.step()
		binding := scope.binding
		id := fmt.Sprintf("d%d", binding.declarationToken)
		if strings.HasPrefix(binding.id, "let@") {
			budget.reserveWork(1)
			s.declarationOrdinals[id] = topOrdinal
			topOrdinal++
		}
		budget.reserveWork(1)
		s.declarations[binding.id] = len(s.graph.Declarations)
		kind := "let"
		if binding.function {
			kind = "function"
		}
		rhs := s.span(binding.rhs)
		body := s.span(binding.body)
		if !binding.function {
			body = rhs
		}
		formals := s.formals(binding)
		for current := binding.localEnv; current != nil && current != binding.captureEnv; current = current.parent {
			budget.step()
			if !current.binding.formal {
				continue
			}
			for i, f := range formals {
				budget.step()
				if current.name == f.Name {
					budget.reserveWork(1)
					s.formalOwners[current] = invocationFormalOwner{declaration: id, ordinal: i}
					break
				}
			}
		}
		name := AuthoredSourceSpan{}
		if position, ok := s.tokenPositions[binding.declarationToken]; ok {
			name = s.span(analysis.tokens[position : position+1])
		}
		budget.reserveMetadataStrings(1, id, scope.name, kind, s.text(rhs))
		s.graph.Declarations = append(s.graph.Declarations, BindingDeclaration{ID: id, Name: scope.name, Kind: kind, Tabular: binding.tabular, NameSpan: name, ExpressionSpan: rhs, BodySpan: body, Expression: s.text(rhs), Formals: formals})
	}
	for _, scope := range analysis.declarations {
		budget.step()
		i := s.declarations[scope.binding.id]
		captured := scope.binding.env
		if scope.binding.captureEnv != nil {
			captured = scope.binding.captureEnv
		}
		s.graph.Declarations[i].EnvironmentID = s.environment(captured)
		// Static template scopes and runtime clones both have public lexical IDs.
		s.environment(scope.binding.localEnv)
	}
	s.graph.RootEnvironmentID = s.environment(analysis.scope)
}

func (s *kqlBindingSession) span(tokens []antlr.Token) AuthoredSourceSpan {
	if len(tokens) == 0 {
		return AuthoredSourceSpan{}
	}
	a, b := tokens[0].GetStart(), tokens[len(tokens)-1].GetStop()+1
	if a < 0 || b < a || b >= len(s.runeBytes) {
		return AuthoredSourceSpan{}
	}
	start, end := s.runeBytes[a], s.runeBytes[b]
	if len(tokens) == 1 && tokens[0].GetTokenType() == KQLLexerCLIENT_PARAMETER {
		start++
		end--
	}
	return AuthoredSourceSpan{StartByte: start, EndByte: end}
}
func (s *kqlBindingSession) text(span AuthoredSourceSpan) string {
	if span.StartByte < 0 || span.EndByte < span.StartByte || span.EndByte > len(s.authored) {
		return ""
	}
	return s.authored[span.StartByte:span.EndByte]
}
func (s *kqlBindingSession) formals(binding scalarSubqueryBinding) []BindingFormal {
	var result []BindingFormal
	for i, formal := range binding.formals {
		s.budget.step()
		parameter := formal.parameter
		f := BindingFormal{Name: formal.name, Ordinal: i, Kind: "scalar", Default: s.text(s.span(formal.defaultTokens))}
		if parameter == nil {
			continue
		}
		if schema := parameter.TabularParameterType(); schema != nil {
			f.Kind = "tabular"
			f.AnySchema = schema.STAR() != nil
			var names []string
			for _, node := range schema.GetChildren() {
				s.budget.step()
				if identifier, ok := node.(IIdentifierContext); ok {
					s.budget.reserveWork(1)
					names = append(names, tabularBindingName(identifier.GetText(), s.budget))
				}
				if terminal, ok := node.(antlr.TerminalNode); ok && terminal.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
					s.budget.reserveWork(1)
					names = append(names, tabularBindingName(terminal.GetText(), s.budget))
				}
			}
			types := schema.AllTypeSpecifier()
			for j, name := range names {
				s.budget.step()
				if j >= len(types) {
					break
				}
				column := BindingColumn{Name: name, Type: types[j].GetText()}
				s.budget.reserveMetadataStrings(1, column.Name, column.Type)
				f.Columns = append(f.Columns, column)
			}
		} else if parameter.TypeSpecifier() != nil {
			f.Type = parameter.TypeSpecifier().GetText()
		}
		s.budget.reserveMetadataStrings(1, f.Name, f.Kind, f.Type, f.Default)
		result = append(result, f)
	}
	return result
}

func (s *kqlBindingSession) environment(scope *scalarSubqueryScope) string {
	s.budget.step()
	if scope == nil {
		return "e0"
	}
	if id, ok := s.envIDs[scope]; ok {
		return id
	}
	parent := s.environment(scope.parent)
	id := fmt.Sprintf("e%d", len(s.graph.Environments))
	s.budget.reserveWork(1)
	s.envIDs[scope] = id
	e := BindingEnvironment{ID: id, ParentID: parent, Name: scope.name}
	if i, ok := s.declarations[scope.binding.id]; ok {
		e.DeclarationID = s.graph.Declarations[i].ID
	}
	owner, ok := s.formalOwners[scope]
	if !ok && scope.origin != nil {
		owner, ok = s.formalOwners[scope.origin]
	}
	if ok {
		e.DeclarationID = owner.declaration
		e.InvocationID = owner.invocation
		ordinal := owner.ordinal
		s.budget.reserveMetadata(1, 0)
		e.FormalOrdinal = &ordinal
	}
	s.budget.reserveMetadataStrings(1, id, parent, e.Name, e.DeclarationID, e.InvocationID)
	s.graph.Environments = append(s.graph.Environments, e)
	return id
}
func (c *kqlBindingContext) environment() string {
	if len(c.session.graph.Environments) == 0 {
		return ""
	}
	if c.locals != nil {
		return c.session.environment(c.locals)
	}
	return c.session.environment(c.env)
}
func (c *kqlBindingContext) names() map[string]bool {
	names := map[string]bool{}
	for _, chain := range []*scalarSubqueryScope{c.env, c.locals} {
		for p := chain; p != nil; p = p.parent {
			c.session.budget.step()
			if !names[p.name] {
				c.session.budget.reserveWork(1)
				names[p.name] = true
			}
		}
	}
	return names
}

// capturedConstants selects only authored references visible in this body. The
// first lexical owner controls the result, including when it is ineligible.
func (c *kqlBindingContext) capturedConstants(query string, tokens []antlr.Token) map[string]letConstant {
	s, b := c.session, c.session.budget
	if c.base < 0 || c.base+len(query) > len(s.authored) || s.authored[c.base:c.base+len(query)] != query {
		return nil
	}
	seen := make(map[string]bool)
	var constants map[string]letConstant
	for _, token := range capturedConstantOperandTokens(tokens, b) {
		b.step()
		name := token.GetText()
		if seen[name] {
			continue
		}
		b.reserveWork(1)
		seen[name] = true
		binding, _, found := scalarSubqueryLookupScope(c.locals, name, b)
		if !found {
			binding, _, found = scalarSubqueryLookupScope(c.env, name, b)
		}
		if !found || binding.formal || binding.function || binding.tabular || binding.declarationIncomplete || len(binding.rhs) == 0 {
			continue
		}
		span := s.span(binding.rhs)
		if span.EndByte <= span.StartByte {
			continue
		}
		constant, ok := parseLetConstant(s.text(span), b)
		if !ok {
			continue
		}
		constant.captured = true
		if constants == nil {
			constants = make(map[string]letConstant)
		}
		b.reserveWork(1)
		constants[name] = constant
	}
	return constants
}

// capturedConstantOperandTokens is a cost filter only. The existing constant
// substitution preflight still proves scope and complete list safety.
func capturedConstantOperandTokens(tokens []antlr.Token, budget *parseBudget) []antlr.Token {
	var significant []antlr.Token
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			budget.reserveWork(1)
			significant = append(significant, token)
		}
	}
	type frame struct {
		open int
		list bool
	}
	var stack []frame
	var candidates []antlr.Token
	for i, token := range significant {
		budget.step()
		typ := token.GetTokenType()
		if typ == KQLLexerIDENTIFIER && i > 0 {
			previous := significant[i-1]
			comparison := letComparisonOperators[strings.ToLower(previous.GetText())] || previous.GetTokenType() == KQLLexerMATCHES_REGEX
			listItem := false
			if len(stack) > 0 && i+1 < len(significant) {
				f := stack[len(stack)-1]
				prevType, nextType := previous.GetTokenType(), significant[i+1].GetTokenType()
				listItem = f.list && (i-1 == f.open || prevType == KQLLexerCOMMA) && (nextType == KQLLexerCOMMA || nextType == KQLLexerRPAREN)
			}
			if comparison || listItem {
				budget.reserveWork(1)
				candidates = append(candidates, token)
			}
		}
		switch typ {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			list := typ == KQLLexerLPAREN && i > 0 && letListOperators[strings.ToLower(significant[i-1].GetText())]
			budget.reserveWork(1)
			stack = append(stack, frame{open: i, list: list})
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return candidates
}
func (c *kqlBindingContext) tokens(ctx antlr.ParserRuleContext, owners *kqlSourceOwners) []antlr.Token {
	span, ok := owners.contextSpan(ctx)
	if !ok {
		return nil
	}
	origin, ok := owners.authoredOrigin(span, c.session.budget)
	if !ok {
		return nil
	}
	lo, hi := origin.Start+c.base, origin.End+c.base
	var result []antlr.Token
	for _, token := range c.session.analysis.tokens {
		c.session.budget.step()
		a, b := token.GetStart(), token.GetStop()+1
		if token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		if a < 0 || b >= len(c.session.runeBytes) {
			continue
		}
		if c.session.runeBytes[a] >= lo && c.session.runeBytes[b] <= hi || token.GetTokenType() == KQLLexerCLIENT_PARAMETER && c.session.runeBytes[a]+1 == lo && c.session.runeBytes[b]-1 == hi {
			c.session.budget.reserveWork(1)
			result = append(result, token)
		}
	}
	// Source normalization may retain only the call name. Expand only this
	// original lexical occurrence, never a same-name declaration or sibling.
	if len(result) == 1 && isKQLNameToken(result[0]) {
		all := c.session.analysis.tokens
		c.session.budget.step()
		if i, ok := c.session.tokenPositions[result[0].GetTokenIndex()]; ok && i+1 < len(all) && all[i+1].GetTokenType() == KQLLexerLPAREN {
			if end := matchingParen(all, i+1, c.session.budget); end >= 0 {
				result = all[i : end+1]
			}
		}
	}
	return result
}
func (c *kqlBindingContext) evaluate(tokens []antlr.Token, implicit *ScopeReference) (*ScopeReference, string, bool) {
	s := c.session
	b := s.budget
	for len(tokens) > 1 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingParen(tokens, 0, b) == len(tokens)-1 {
		tokens = tokens[1 : len(tokens)-1]
	}
	if len(tokens) == 0 || !isKQLNameToken(tokens[0]) {
		return nil, "", false
	}
	name := scalarBodyName(tokens[0], b)
	binding, owner, found := scalarSubqueryLookupScope(c.locals, name, b)
	if !found {
		binding, owner, found = scalarSubqueryLookupScope(c.env, name, b)
	}
	if !found {
		// Self references are absent from declaration-time environments, but still
		// have a known active authored owner. Report recursion without a fake edge.
		for _, candidate := range s.analysis.declarations {
			b.step()
			if candidate.name == name && s.active[candidate.binding.id] {
				binding, owner, found = candidate.binding, candidate, true
				break
			}
		}
	}
	if !found {
		return nil, "", false
	}
	s.markHandled(c.path, tokens[0].GetTokenIndex())
	if binding.formal {
		actual, ok := s.actuals[owner]
		if !ok {
			return nil, "", false
		}
		target := actual.target
		// A formal read is built separately below, preserving its declared view.
		return &target, "", true
	}
	if !binding.tabular {
		return nil, "", false
	}
	key := fmt.Sprintf("%s@%d", c.path, tokens[0].GetTokenIndex())
	if prior, ok := s.evaluations[key]; ok {
		return cloneScopeReference(prior.target, b), prior.id, true
	}
	s.ensureGraph()
	index, exists := s.declarations[binding.id]
	if !exists {
		return nil, "", false
	}
	declaration := s.graph.Declarations[index]
	invocationID := fmt.Sprintf("i%d", len(s.graph.Invocations))
	invocationIndex := len(s.graph.Invocations)
	inv := BindingInvocation{ID: invocationID, ParentID: c.parent, DeclarationID: declaration.ID, Kind: declaration.Kind, SourceSpan: s.span(tokens), BodySpan: declaration.BodySpan, Complete: true, EnvironmentID: c.environment()}
	b.reserveMetadataStrings(1, invocationID, c.parent, declaration.ID)
	b.reserveWork(1)
	s.invocationPaths[invocationID] = c.path
	s.graph.Invocations = append(s.graph.Invocations, inv)
	fail := func(message string) {
		b.reserveMetadataStrings(1, "unsupported_binding_dataflow", message)
		d := DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: message}
		s.graph.Invocations[invocationIndex].Complete = false
		s.graph.Invocations[invocationIndex].Diagnostics = append(s.graph.Invocations[invocationIndex].Diagnostics, d)
		s.graph.Complete = false
		s.recordEvaluation(key, invocationEvaluation{id: invocationID})
	}
	if !binding.function {
		if _, opaque := indexedSource(s.text(s.span(binding.rhs)), b); opaque {
			fail("indexed declaration output is unrepresented")
			return nil, invocationID, true
		}
	}
	if binding.declarationIncomplete {
		fail("function declaration ownership is incomplete")
		return nil, invocationID, true
	}
	if binding.function && s.analysis.ambiguousDeclarations[binding.declarationToken] {
		s.invalidOwnership = true
		fail("ambiguous duplicate declaration ownership")
		return nil, invocationID, true
	}
	if s.active[binding.id] {
		fail("recursive binding evaluation is unresolved")
		return nil, invocationID, true
	}
	var bound [][]antlr.Token
	if binding.function {
		args, ok := scalarCallArguments(tokens, 0, b)
		if !ok && (len(tokens) != 1 || !binding.bareCall) {
			fail("function call arguments are unresolved")
			return nil, invocationID, true
		}
		if implicit != nil {
			if len(declaration.Formals) == 0 || declaration.Formals[0].Kind != "tabular" {
				fail("implicit invoke input requires a tabular first formal")
				return nil, invocationID, true
			}
			b.reserveWork(1 + len(args))
			args = append([][]antlr.Token{nil}, args...) // Binder needs a real token slot for the supplied rowset.
			args[0] = tokens[:1]
		}
		bound, ok = bindScalarActuals(binding.formals, args, b)
		if !ok {
			fail("malformed, duplicate, or unknown named arguments")
			return nil, invocationID, true
		}
		for i, f := range declaration.Formals {
			b.step()
			if len(bound[i]) == 0 {
				if f.Kind != "scalar" || f.Default == "" {
					fail("missing required function argument")
					return nil, invocationID, true
				} // Defaults retain original authored tokens.
				if _, literal := parseLetConstant(f.Default, b); !literal {
					fail("scalar default is not a literal")
					return nil, invocationID, true
				}
				bound[i] = binding.formals[i].defaultTokens
				if len(bound[i]) == 0 {
					fail("unresolved scalar default")
					return nil, invocationID, true
				}
			}
		}
	}
	var locals *scalarSubqueryScope
	env := binding.env
	if binding.function {
		locals = scalarInvocationLocals(binding, bound, true, c.env, c.locals, b)
	} else {
		locals = capturedScalarSubqueryScope(binding.localEnv, c.locals, b)
	}
	path := fmt.Sprintf("/binding_graph/invocations/%d", invocationIndex)
	b.reserveWork(len(declaration.Formals))
	arguments := make([]InvocationArgument, 0, len(declaration.Formals))
	for i, f := range declaration.Formals {
		b.step()
		arg := InvocationArgument{Ordinal: i, Name: f.Name, Kind: f.Kind, Origin: "explicit", EnvironmentID: c.environment()}
		var target *ScopeReference
		if implicit != nil && i == 0 {
			if f.Kind != "tabular" {
				fail("invoke input does not match a tabular first formal")
				return nil, invocationID, true
			}
			arg.Origin = "implicit"
			arg.Input = cloneScopeReference(implicit, b)
			target = arg.Input
		} else {
			span := s.span(bound[i])
			b.reserveMetadata(1, 0)
			arg.SourceSpan = &span
			arg.Expression = s.text(span)
			if f.Default != "" && span.StartByte >= declaration.ExpressionSpan.StartByte && span.EndByte <= declaration.ExpressionSpan.EndByte {
				arg.Origin = "default"
				arg.EnvironmentID = declaration.EnvironmentID
			}
			if f.Kind == "tabular" {
				if !isTabularToScalarArgument(bound[i], c.env, c.locals, b) {
					fail("tabular actual kind is unresolved")
					return nil, invocationID, true
				}
				child := *c
				child.path = fmt.Sprintf("%s/arguments/%d/query", path, i)
				child.base = span.StartByte
				s.registerChildResult(c.path, child.path, child.base, len(arg.Expression))
				arg.Query = extractConditionsSource(kqlExtractionSource{Authored: arg.Expression, Binding: &child, LexicalLets: child.names(), OmitLetDeclarations: true}, b)
				if arg.Query.Dataflow != nil && arg.Query.Dataflow.OutputScopeID != "" {
					target = &ScopeReference{QueryPath: child.path, ScopeID: arg.Query.Dataflow.OutputScopeID}
					arg.Input = cloneScopeReference(target, b)
				} else {
					inv.Complete = false
				}
			} else {
				if value, ok := parseLetConstant(arg.Expression, b); ok {
					b.reserveWork(len(arg.Expression))
					arg.Value = literalKQLOperand(bound[i][0].GetTokenType(), value.source)
					if arg.Value == nil && (bound[i][0].GetTokenType() == KQLLexerMINUS || bound[i][0].GetTokenType() == KQLLexerPLUS) {
						arg.Value = &Operand{Kind: OperandNumber, Source: arg.Expression, Value: arg.Expression}
					}
				}
			}
		}
		if arg.Value != nil {
			b.reserveOutput(operandOutputCost(arg.Value, b))
		}
		b.reserveMetadataStrings(1, arg.Name, arg.Kind, arg.Origin, arg.Expression, arg.EnvironmentID)
		arguments = append(arguments, arg)
		for current := locals; current != nil && current != binding.captureEnv; current = current.parent {
			b.step()
			if current.binding.formal && current.name == f.Name {
				owner := invocationFormalOwner{declaration: declaration.ID, ordinal: i, invocation: invocationID}
				b.reserveWork(1)
				s.formalOwners[current] = owner
				if target != nil {
					b.reserveWork(1)
					s.actuals[current] = invocationActual{target: *target, fields: f.Columns, owner: owner}
				}
				break
			}
		}
	}
	inv.Arguments = arguments
	body := binding.body
	if !binding.function {
		body = binding.rhs
	}
	span := s.span(body)
	child := &kqlBindingContext{session: s, env: env, locals: locals, path: path + "/body", parent: invocationID, base: span.StartByte}
	b.reserveWork(1)
	s.resultParents[child.path] = c.path
	inv.EnvironmentID = child.environment()
	s.graph.Invocations[invocationIndex] = inv
	b.reserveWork(1)
	s.active[binding.id] = true
	defer delete(s.active, binding.id)
	inv.Body = extractConditionsSource(kqlExtractionSource{Authored: s.text(span), Binding: child, LexicalLets: child.names(), OmitLetDeclarations: true}, b)
	if inv.Body != nil {
		for _, message := range inv.Body.Errors {
			b.step()
			b.reserveMetadataStrings(1, "unsupported_binding_dataflow", message)
			inv.Diagnostics = append(inv.Diagnostics, DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: message})
		}
	}
	if s.pendingPredicate.path == c.path && s.pendingPredicate.token == tokens[0].GetTokenIndex() && inv.Body != nil && inv.Body.Dataflow != nil {
		proxy := &kqlDataflowBuilder{flow: inv.Body.Dataflow, extractor: &conditionExtractor{bindingContext: child}, budget: b}
		unresolved := map[string]bool{}
		var checkOperand func(*Operand, string)
		checkOperand = func(value *Operand, scope string) {
			if value == nil {
				return
			}
			b.step()
			if value.Binding != "" && proxy.lookupValue(scope, value.Binding).Kind != "absent" {
				if !unresolved[value.Binding] {
					b.reserveWork(len(value.Binding) + 1)
				}
				unresolved[value.Binding] = true
			}
			for i := range value.Items {
				checkOperand(&value.Items[i], scope)
			}
		}
		for _, condition := range inv.Body.Conditions {
			checkOperand(condition.RHS, condition.InputScopeID)
		}
		for _, condition := range inv.Body.Conditions {
			var emit func(*Operand)
			emit = func(value *Operand) {
				if value == nil {
					return
				}
				b.step()
				if unresolved[value.Binding] {
					name := value.Binding
					delete(unresolved, name)
					inv.Complete = false
					b.reserveMetadata(1, len("unresolved_captured_binding")+len("captured scalar binding ")+len(name)+len(" depends on unknown row schema"))
					message := "captured scalar binding " + name + " depends on unknown row schema"
					inv.Diagnostics = append(inv.Diagnostics, DataflowDiagnostic{Code: "unresolved_captured_binding", Message: message})
				}
				for i := range value.Items {
					emit(&value.Items[i])
				}
			}
			emit(condition.RHS)
		}
	}
	inv.Complete = inv.Complete && inv.Body != nil && inv.Body.Dataflow != nil && inv.Body.Dataflow.Complete && len(inv.Body.Errors) == 0
	s.graph.Invocations[invocationIndex] = inv
	if !inv.Complete {
		s.graph.Complete = false
	}
	if inv.Body == nil || inv.Body.Dataflow == nil || inv.Body.Dataflow.OutputScopeID == "" {
		s.recordEvaluation(key, invocationEvaluation{id: invocationID})
		return nil, invocationID, true
	}
	target := &ScopeReference{QueryPath: child.path, ScopeID: inv.Body.Dataflow.OutputScopeID}
	s.recordEvaluation(key, invocationEvaluation{target: target, id: invocationID})
	return cloneScopeReference(target, b), invocationID, true
}

func (e *conditionExtractor) bindingEnvironment() string {
	if e.bindingContext == nil {
		return ""
	}
	return e.bindingContext.environment()
}
func (c *kqlBindingContext) finishResult(result *ParseResult) {
	s := c.session
	if len(s.graph.Invocations) > 0 {
		var annotate func(*ConditionExpression)
		annotate = func(expression *ConditionExpression) {
			s.budget.step()
			if expression == nil {
				return
			}
			if expression.Scalar != nil && expression.Scalar.EnvironmentID == "" {
				id := c.environment()
				s.budget.reserveMetadataStrings(0, id)
				expression.Scalar.EnvironmentID = id
			}
			for _, child := range expression.Children {
				annotate(child)
			}
		}
		annotate(result.Expression)
		for _, fragment := range result.ExpressionFragments {
			annotate(fragment)
		}
	}
	if c.path == "/" && s.invalidOwnership {
		result.Dataflow = nil
		result.Errors = append(result.Errors, "ambiguous duplicate declaration ownership: a reachable tabular binding has a same-block duplicate")
	}
	importChild := func(child *ParseResult, invocationOwned bool) {
		s.budget.step()
		if child == nil {
			return
		}
		for _, name := range child.DataSources {
			s.budget.step()
			result.DataSources = appendInvocationString(result.DataSources, name, s.budget)
		}
		for _, name := range child.DataSourcePatterns {
			s.budget.step()
			result.DataSourcePatterns = appendInvocationString(result.DataSourcePatterns, name, s.budget)
		}
		if invocationOwned && len(child.Errors) == 0 && hasOwnedFilters(child) {
			result.ExpressionIncomplete = true
			result.Warnings = appendInvocationString(result.Warnings, "scoped binding predicates are owned by invocation body or argument results", s.budget)
		}
		if child.Dataflow != nil && !child.Dataflow.Complete {
			s.graph.Complete = false
			if result.Dataflow != nil {
				result.Dataflow.Complete = false
			}
		}
	}
	for _, join := range result.Joins {
		s.budget.step()
		importChild(join.Subsearch, false)
	}
	for _, inv := range s.graph.Invocations {
		s.budget.step()
		if s.invocationPaths[inv.ID] != c.path {
			continue
		}
		importChild(inv.Body, !c.isCompletePredicateInvocation(inv))
		for _, arg := range inv.Arguments {
			s.budget.step()
			importChild(arg.Query, true)
		}
		if !inv.Complete && result.Dataflow != nil {
			result.Dataflow.Complete = false
		}
	}

}
func appendInvocationString(values []string, value string, budget *parseBudget) []string {
	for _, present := range values {
		budget.step()
		if present == value {
			return values
		}
	}
	budget.reserveMetadataStrings(1, value)
	budget.reserveOutput(1)
	return append(values, value)
}

func hasOwnedFilters(r *ParseResult) bool {
	return len(r.Conditions) > 0 || r.Expression != nil || len(r.ExpressionFragments) > 0 || r.ExpressionIncomplete
}
func (c *kqlBindingContext) activeInvocation(id string) bool {
	for current := c.parent; current != ""; {
		c.session.budget.step()
		if current == id {
			return true
		}
		next := ""
		for _, inv := range c.session.graph.Invocations {
			c.session.budget.step()
			if inv.ID == current {
				next = inv.ParentID
				break
			}
		}
		current = next
	}
	return false
}
func (b *kqlDataflowBuilder) resolveBindingInput(ctx antlr.ParserRuleContext, pipeline int) (string, bool) {
	c := b.extractor.bindingContext
	if c == nil {
		return "", false
	}
	if source, ok := ctx.(ITabularSourceContext); ok && (len(source.AllPostfixOperator()) > 0 || source.TabularExpression() != nil || source.MaterializeExpression() != nil) {
		return "", false
	}
	tokens := c.tokens(ctx, b.owners)
	if len(tokens) == 0 {
		return "", false
	}
	for parent := ctx.GetParent(); parent != nil; parent = parent.GetParent() {
		b.budget.step()
		if _, ok := parent.(*ToScalarExpressionContext); ok {
			if classifyToScalarArgument(tokens, c.env, c.locals, b.budget) == 0 {
				return "", false
			}
			break
		}
	}
	name := scalarBodyName(tokens[0], b.budget)
	binding, owner, found := scalarSubqueryLookupScope(c.locals, name, b.budget)
	if !found {
		binding, owner, found = scalarSubqueryLookupScope(c.env, name, b.budget)
	}
	if found && binding.formal && binding.tabular {
		c.session.markHandled(c.path, tokens[0].GetTokenIndex())
		actual, ok := c.session.actuals[owner]
		if !ok {
			id := b.scope(pipeline, "opaque", "", name, nil, nil)
			b.flow.Complete = false
			b.budget.reserveMetadataStrings(1, "unsupported_binding_dataflow", "formal actual ownership is unresolved")
			b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: "formal actual ownership is unresolved"})
			return id, true
		}
		id := b.scope(pipeline, "parameter", "", name, nil, nil)
		scope := &b.flow.Scopes[len(b.flow.Scopes)-1]
		scope.Target = cloneScopeReference(&actual.target, b.budget)
		b.budget.reserveMetadataStrings(0, actual.owner.invocation)
		scope.InvocationID = actual.owner.invocation
		ordinal := actual.owner.ordinal
		b.budget.reserveMetadata(1, 0)
		scope.FormalOrdinal = &ordinal
		scope.ParameterFields = cloneBindingColumns(actual.fields, b.budget)
		return id, true
	}
	if found && !binding.tabular && !binding.function {
		id := b.scope(pipeline, "opaque", "", name, nil, nil)
		b.flow.Complete = false
		b.budget.reserveMetadataStrings(1, "unsupported_binding_dataflow", "source binding has no proven tabular view")
		b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: "source binding has no proven tabular view"})
		return id, true
	}
	target, invocation, handled := c.evaluate(tokens, nil)
	if !handled && !found && isKQLNameToken(tokens[0]) && len(tokens) > 1 && tokens[1].GetTokenType() == KQLLexerLPAREN {
		// Catalog functions have no authored declaration owner in this request.
		if tokens[0].GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
			switch strings.ToLower(name) {
			case "table", "database", "cluster", "workspace", "app", "materialize":
				return "", false
			}
		}
		id := b.scope(pipeline, "opaque", "", name, nil, nil)
		b.flow.Complete = false
		b.budget.reserveMetadataStrings(1, "unsupported_binding_dataflow", "source call declaration ownership is unresolved")
		b.flow.Diagnostics = append(b.flow.Diagnostics, DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: "source call declaration ownership is unresolved"})
		return id, true
	}
	if !handled {
		return "", false
	}
	mode := "reference"
	if target == nil {
		mode = "opaque"
		b.flow.Complete = false
	}
	id := b.scope(pipeline, mode, "", name, nil, nil)
	scope := &b.flow.Scopes[len(b.flow.Scopes)-1]
	scope.Target = target
	if target != nil {
		b.budget.reserveMetadataStrings(0, invocation)
		scope.InvocationID = invocation
	}
	if invocation != "" {
		for _, inv := range c.session.graph.Invocations {
			c.session.budget.step()
			if inv.ID == invocation && !inv.Complete {
				b.flow.Complete = false
				for _, d := range inv.Diagnostics {
					b.budget.step()
					b.budget.reserveMetadataStrings(1, d.Code, d.StageID, d.Message)
					b.flow.Diagnostics = append(b.flow.Diagnostics, d)
				}
			}
		}
	}
	return id, true
}
func (b *kqlDataflowBuilder) bindingInput(ctx antlr.ParserRuleContext, pipeline int) bool {
	id, ok := b.resolveBindingInput(ctx, pipeline)
	if ok {
		b.current[pipeline] = id
	}
	return ok
}

func (b *kqlDataflowBuilder) invokeStage(ctx *TabularOperatorContext, stage DataflowStage, info dataflowOperatorInfo, owner int) bool {
	if ctx.InvokeOperator() == nil || b.extractor.bindingContext == nil {
		return false
	}
	call := ctx.InvokeOperator().FunctionCall()
	if call == nil {
		return false
	}
	c := b.extractor.bindingContext
	input := ScopeReference{QueryPath: c.path, ScopeID: stage.Inputs[0].ScopeID}
	target, id, handled := c.evaluate(c.tokens(call, b.owners), &input)
	if !handled {
		return false
	}
	stage.InvocationID = id
	stage.Effect = "invoke"
	mode := "reference"
	if target == nil {
		mode = "opaque"
		b.flow.Complete = false
	}
	output := b.scope(info.Pipeline, mode, "", "", nil, nil)
	scope := &b.flow.Scopes[len(b.flow.Scopes)-1]
	scope.Target = target
	if target != nil {
		b.budget.reserveMetadataStrings(0, id)
		scope.InvocationID = id
	}
	stage.OutputScopeID = output
	b.budget.reserveMetadataStrings(1, stage.ID, stage.Command, stage.Source, stage.Effect, stage.InvocationID, output)
	index := len(b.flow.Stages)
	b.flow.Stages = append(b.flow.Stages, stage)
	b.stageByPosition[info] = index
	b.stageByOwner[owner] = index
	b.lastPipeStage[info.Pipeline] = info.PipeStage
	b.current[info.Pipeline] = output
	for _, inv := range c.session.graph.Invocations {
		c.session.budget.step()
		if inv.ID == id && !inv.Complete {
			b.flow.Complete = false
			for _, d := range inv.Diagnostics {
				b.budget.step()
				b.budget.reserveMetadataStrings(1, d.Code, stage.ID, d.Message)
				d.StageID = stage.ID
				b.flow.Diagnostics = append(b.flow.Diagnostics, d)
			}
		}
	}
	return true
}

// Lower only proven lexical rowset calls for the scalar-oriented grammar. The
// original argument tokens remain the sole input to invocation binding.
func (c *kqlBindingContext) normalizeCalls(mapped *kqlMappedSource, tokens []antlr.Token) *kqlMappedSource {
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	budget := c.session.budget
	if mapped.Text != mapped.Original {
		return mapped
	}
	var edits []kqlSourceEdit
	positions := c.session.runeBytes
	if c.base != 0 || mapped.Text != c.session.authored {
		positions = newKQLRuneByteIndex(mapped.Text, budget)
	}
	selectedStart := mapped.Occurrences[mapped.SelectedOwnerID].Span.Start
	for len(tokens) > 0 && tokens[0].GetStart() >= 0 && positions[tokens[0].GetStart()] < selectedStart {
		budget.step()
		tokens = tokens[1:]
	}
	for i := 0; i+1 < len(tokens); i++ {
		budget.step()
		if !isKQLNameToken(tokens[i]) || tokens[i+1].GetTokenType() != KQLLexerLPAREN {
			continue
		}
		invoke := i > 0 && tokens[i-1].GetTokenType() == KQLLexerINVOKE
		if !invoke && !isTabularSourceReference(tokens, i, budget) {
			continue
		}
		name := tabularBindingName(tokens[i].GetText(), budget)
		binding, ok := scalarSubqueryLookup(c.locals, name, budget)
		if !ok {
			binding, ok = scalarSubqueryLookup(c.env, name, budget)
		}
		if !ok || !binding.function || !binding.tabular {
			continue
		}
		end := matchingParen(tokens, i+1, budget)
		if end < 0 {
			continue
		}
		startByte, endByte := positions[tokens[i+1].GetStart()], positions[tokens[end].GetStop()+1]
		if invoke {
			startByte = positions[tokens[i+1].GetStop()+1]
			endByte = positions[tokens[end].GetStart()]
		}
		budget.reserveMetadata(1, 0)
		edits = append(edits, kqlSourceEdit{Start: startByte, End: endByte})
		i = end
	}
	if len(edits) == 0 {
		return mapped
	}
	return applyKQLSourceEdits(mapped, edits, budget)
}

func bindingOwnsSource(flow *QueryDataflow, budget *parseBudget) bool {
	if flow == nil {
		return false
	}
	for _, scope := range flow.Scopes {
		budget.step()
		if scope.Mode == "reference" || scope.Mode == "parameter" {
			return true
		}
	}
	return false
}

func (c *kqlBindingContext) unhandledTabular(tokens []antlr.Token, query string) (function, ordinary bool) {
	start := skipLetStatements(query)
	positions := c.session.runeBytes
	if c.base != 0 || query != c.session.authored {
		positions = newKQLRuneByteIndex(query, c.session.budget)
	}
	for len(tokens) > 0 && tokens[0].GetStart() >= 0 && positions[tokens[0].GetStart()] < start {
		c.session.budget.step()
		tokens = tokens[1:]
	}
	for i, token := range tokens {
		c.session.budget.step()
		if !isKQLNameToken(token) || !isTabularSourceReference(tokens, i, c.session.budget) {
			continue
		}
		absolute := positions[token.GetStart()] + c.base
		childOwned := false
		for _, span := range c.session.childRanges[c.path] {
			c.session.budget.step()
			if absolute >= span.Start && absolute < span.End {
				childOwned = true
				break
			}
		}
		if childOwned {
			continue
		}
		name := scalarBodyName(token, c.session.budget)
		binding, ok := scalarSubqueryLookup(c.locals, name, c.session.budget)
		if !ok {
			binding, ok = scalarSubqueryLookup(c.env, name, c.session.budget)
		}
		if !ok || !binding.tabular {
			continue
		}
		originalIndex, exists := c.session.tokenByByte[absolute]
		if !exists {
			continue
		}
		if originalIndex >= 0 && !c.session.handled[invocationOccurrence{path: c.path, token: originalIndex}] {
			if binding.function {
				function = true
			} else {
				ordinary = true
			}
		}
	}
	return function, ordinary
}

func (c *kqlBindingContext) scopedFilters() bool {
	for _, inv := range c.session.graph.Invocations {
		c.session.budget.step()
		if !c.ownsResultPath(c.session.invocationPaths[inv.ID]) {
			continue
		}
		if c.isCompletePredicateInvocation(inv) {
			continue
		}
		if !inv.Complete && inv.Body == nil && inv.Kind == "function" {
			return true
		}
		if inv.Body != nil && len(inv.Body.Errors) == 0 && hasOwnedFilters(inv.Body) {
			return true
		}
		for _, arg := range inv.Arguments {
			c.session.budget.step()
			if arg.Query != nil && hasOwnedFilters(arg.Query) {
				return true
			}
		}
	}
	return false
}

func (s *kqlBindingSession) markHandled(path string, token int) {
	key := invocationOccurrence{path: path, token: token}
	if !s.handled[key] {
		s.budget.reserveWork(1)
		s.handled[key] = true
	}
}
func (s *kqlBindingSession) recordEvaluation(key string, value invocationEvaluation) {
	if _, exists := s.evaluations[key]; !exists {
		s.budget.reserveWork(1 + len(key))
	}
	s.evaluations[key] = value
}

func (s *kqlBindingSession) registerChildResult(parent, child string, base, length int) {
	s.budget.reserveWork(2)
	s.resultParents[child] = parent
	s.childRanges[parent] = append(s.childRanges[parent], kqlByteSpan{Start: base, End: base + length})
}
func bindingEnvironmentPublished(result *ParseResult, budget *parseBudget) bool {
	if result == nil {
		return false
	}
	var expression func(*ConditionExpression) bool
	expression = func(value *ConditionExpression) bool {
		budget.step()
		if value == nil {
			return false
		}
		if value.Scalar != nil && value.Scalar.EnvironmentID != "" {
			return true
		}
		for _, child := range value.Children {
			if expression(child) {
				return true
			}
		}
		return false
	}
	if expression(result.Expression) {
		return true
	}
	for _, fragment := range result.ExpressionFragments {
		if expression(fragment) {
			return true
		}
	}
	for _, join := range result.Joins {
		budget.step()
		if bindingEnvironmentPublished(join.Subsearch, budget) {
			return true
		}
	}
	return false
}

func (c *kqlBindingContext) ownsResultPath(path string) bool {
	for current := path; current != ""; current = c.session.resultParents[current] {
		c.session.budget.step()
		if current == c.path {
			return true
		}
	}
	return false
}
func (c *kqlBindingContext) omitOwnedLetCandidates(referenced map[int]bool) {
	for _, inv := range c.session.graph.Invocations {
		c.session.budget.step()
		if !c.invocationBodyOwned(inv) || !c.ownsResultPath(c.session.invocationPaths[inv.ID]) {
			continue
		}
		if ordinal, exists := c.session.declarationOrdinals[inv.DeclarationID]; exists {
			delete(referenced, ordinal)
		}
	}
}

func (c *kqlBindingContext) representedLetDeclarations() map[int]bool {
	represented := make(map[int]bool)
	for _, inv := range c.session.graph.Invocations {
		c.session.budget.step()
		if !c.invocationBodyOwned(inv) || !c.ownsResultPath(c.session.invocationPaths[inv.ID]) {
			continue
		}
		if ordinal, exists := c.session.declarationOrdinals[inv.DeclarationID]; exists && !represented[ordinal] {
			c.session.budget.reserveWork(1)
			represented[ordinal] = true
		}
	}
	return represented
}

// This prefilter selects work only; canonical declaration analysis still owns
// every lexical binding and invocation decision.
func bindingSessionSourceCandidate(tokens []antlr.Token, budget *parseBudget) bool {
	if len(tokens) > 0 && tokens[len(tokens)-1].GetTokenType() == antlr.TokenEOF {
		tokens = tokens[:len(tokens)-1]
	}
	names := make(map[string]bool)
	at := 0
	for at < len(tokens) {
		budget.step()
		if tokens[at].GetTokenType() == KQLLexerDECLARE || tokens[at].GetTokenType() == KQLLexerSET {
			for at < len(tokens) && tokens[at].GetTokenType() != KQLLexerSEMICOLON {
				budget.step()
				at++
			}
			at++
			continue
		}
		if tokens[at].GetTokenType() != KQLLexerLET || at+3 >= len(tokens) {
			break
		}
		end := findLetRHSBoundary(tokens, at+3, budget)
		if end <= at+3 {
			return false
		}
		kind := tokens[at+3].GetTokenType()
		switch kind {
		case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING, KQLLexerDYNAMIC_LITERAL, KQLLexerDATETIME_LITERAL, KQLLexerTIMESPAN_LITERAL, KQLLexerGUID_LITERAL, KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerHEX_NUMBER, KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL:
		default:
			name := scalarBodyName(tokens[at+1], budget)
			budget.reserveWork(1)
			names[name] = true
		}
		at = end
		if at < len(tokens) && tokens[at].GetTokenType() == KQLLexerSEMICOLON {
			at++
		}
	}
	for i := at; i < len(tokens); i++ {
		budget.step()
		if isKQLNameToken(tokens[i]) && (names[scalarBodyName(tokens[i], budget)] || i+1 < len(tokens) && tokens[i+1].GetTokenType() == KQLLexerLPAREN && isTabularSourceReference(tokens[at:], i-at, budget)) {
			return true
		}
	}
	return false
}

func (c *kqlBindingContext) invocationBodyOwned(inv BindingInvocation) bool {
	if inv.Kind == "function" {
		return true
	}
	if inv.Body == nil || len(inv.Body.Errors) != 0 || inv.Body.Dataflow == nil {
		return false
	}
	var owned func(*ParseResult) bool
	owned = func(result *ParseResult) bool {
		if result == nil || result.Dataflow == nil || len(result.Errors) > 0 {
			return false
		}
		for _, scope := range result.Dataflow.Scopes {
			c.session.budget.step()
			if scope.Mode == "opaque" && scope.SourceKind == "" && scope.Source != "" {
				return false
			}
			if scope.Mode == "reference" && scope.InvocationID != "" {
				for _, dependency := range c.session.graph.Invocations {
					c.session.budget.step()
					if dependency.ID == scope.InvocationID && !c.invocationBodyOwned(dependency) {
						return false
					}
				}
			}
		}
		for _, join := range result.Joins {
			c.session.budget.step()
			if !owned(join.Subsearch) {
				return false
			}
		}
		return true
	}
	return owned(inv.Body)
}
