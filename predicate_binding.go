package kql

import "github.com/antlr4-go/antlr/v4"

type predicateBindingOwner struct {
	path, stage, input, kind string
	predicateSpan            AuthoredSourceSpan
	span                     AuthoredSourceSpan
}

type predicateBindingCandidate struct {
	predicate antlr.ParserRuleContext
	operand   IExpressionContext
	leaf      *ConditionExpression
}

func (b *kqlDataflowBuilder) attachPredicateBindingInputs() {
	c := b.extractor.bindingContext
	if c == nil {
		return
	}
	for _, candidate := range b.extractor.predicateCandidates {
		b.budget.step()
		b.attachPredicateBindingInput(candidate)
	}
}

// One resolver/evaluator owns both ordinary scalar and opaque search links.
func (b *kqlDataflowBuilder) attachPredicateBindingInput(candidate predicateBindingCandidate) {
	c := b.extractor.bindingContext
	if c == nil || candidate.leaf == nil {
		return
	}
	stage, input, kind := "", "", "scalar"
	var links *[]ScalarTabularInput
	var predicateSpan AuthoredSourceSpan
	if scalar := candidate.leaf.Scalar; scalar != nil {
		stage, input, links = scalar.StageID, scalar.InputScopeID, &scalar.TabularInputs
	} else if search := candidate.leaf.Search; search != nil {
		kind = "search"
		stage, input, links = search.StageID, search.InputScopeID, &search.TabularInputs
		original := c.tokens(candidate.predicate, b.owners)
		if len(original) == 0 {
			return
		}
		predicateSpan = c.session.span(original)
		if c.session.text(predicateSpan) != search.Text {
			sourceAbort("search predicate lacks authored span")
		}
	} else {
		return
	}
	if input == "" {
		return
	}
	tokens := significantKQLTokens(c.tokens(candidate.operand, b.owners), b.budget)
	for len(tokens) > 1 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingParen(tokens, 0, b.budget) == len(tokens)-1 {
		tokens = tokens[1 : len(tokens)-1]
	}
	if len(tokens) != 1 || !isKQLNameToken(tokens[0]) {
		return
	}
	name := scalarBodyName(tokens[0], b.budget)
	binding, _, found := scalarSubqueryLookupScope(c.locals, name, b.budget)
	if !found {
		binding, _, found = scalarSubqueryLookupScope(c.env, name, b.budget)
	}
	if found && !binding.tabular && kind == "search" {
		if _, literal := parseLetConstant(c.session.text(c.session.span(binding.rhs)), b.budget); literal {
			c.recordPredicateReference(tokens[0], "")
		}
	}
	if !found || !binding.tabular || binding.formal || binding.function {
		return
	}
	ref := b.lookupValue(input, name)
	resolution := ""
	switch ref.Kind {
	case "absent":
		resolution = "lexical"
	case "input":
		resolution = "schema_dependent"
	case "unknown":
		scopeID := input
		for scopeID != "" {
			var scope *FieldScope
			for i := range b.flow.Scopes {
				b.budget.step()
				if b.flow.Scopes[i].ID == scopeID {
					scope = &b.flow.Scopes[i]
					break
				}
			}
			if scope == nil {
				break
			}
			if scope.SchemaUnknown {
				resolution = "schema_dependent"
				break
			}
			if scope.Mode != "inherit" {
				break
			}
			scopeID = scope.ParentID
		}
		if resolution == "" {
			b.flow.Complete = false
			c.session.graph.Complete = false
			for i := range b.flow.Stages {
				if b.flow.Stages[i].ID == stage {
					b.diagnostic(&b.flow.Stages[i], "unresolved_predicate_binding", "predicate operand row scope is opaque")
					break
				}
			}
			return
		}
	case "binding":
		if kind == "search" {
			c.recordPredicateReference(tokens[0], "")
		}
		return
	default:
		return
	}
	previousPending := c.session.pendingPredicate
	c.session.pendingPredicate = invocationOccurrence{path: c.path, token: tokens[0].GetTokenIndex()}
	_, id, handled := c.evaluate(tokens, nil)
	c.session.pendingPredicate = previousPending
	if !handled || id == "" {
		return
	}
	owner := predicateBindingOwner{path: c.path, stage: stage, input: input, kind: kind, predicateSpan: predicateSpan, span: c.session.span(tokens)}
	if prior, exists := c.session.predicateOwners[id]; exists && prior != owner {
		sourceAbort("predicate invocation reused across owners")
	}
	var invocation *BindingInvocation
	for i := range c.session.graph.Invocations {
		b.budget.step()
		if c.session.graph.Invocations[i].ID == id {
			invocation = &c.session.graph.Invocations[i]
			break
		}
	}
	if invocation == nil || c.session.invocationPaths[id] != c.path || invocation.SourceSpan != c.session.span(tokens) {
		sourceAbort("predicate invocation source ownership mismatch")
	}
	b.budget.reserveMetadataStrings(0, resolution)
	invocation.PredicateResolution = resolution
	b.budget.reserveWork(1)
	c.session.predicateOwners[id] = owner
	b.budget.reserveOutput(1)
	b.budget.reserveMetadataStrings(0, id, resolution)
	link := ScalarTabularInput{InvocationID: id, Resolution: resolution}
	if resolution == "schema_dependent" {
		b.budget.reserveMetadata(1, 0)
		link.ColumnAlternative = &FieldBindingRef{ScopeID: input, Kind: "unknown"}
	}
	*links = append(*links, link)
	if kind == "search" {
		search := candidate.leaf.Search
		if search.SourceSpan == nil {
			b.budget.reserveMetadata(1, 0)
			span := predicateSpan
			search.SourceSpan = &span
			search.EnvironmentID = c.environment()
			b.budget.reserveMetadataStrings(0, search.EnvironmentID)
		}
		c.recordPredicateReference(tokens[0], id)
	}
}

func (c *kqlBindingContext) isCompletePredicateInvocation(inv BindingInvocation) bool {
	owner, exists := c.session.predicateOwners[inv.ID]
	if !exists || owner.path != c.session.invocationPaths[inv.ID] || owner.path == "" || owner.span != inv.SourceSpan || owner.stage == "" || owner.input == "" || owner.kind != "scalar" && owner.kind != "search" {
		return false
	}
	return inv.Complete && inv.Body != nil && len(inv.Body.Errors) == 0 && !inv.Body.ExpressionIncomplete && inv.Body.Dataflow != nil && inv.Body.Dataflow.Complete && inv.Body.Dataflow.OutputScopeID != ""
}

func (e *conditionExtractor) recordSearchBindingCandidate(ctx *ComparisonExpressionContext) {
	if e.bindingContext == nil || !e.ownsDataflow(ctx) || ctx.HAS_ANY() == nil || ctx.ExpressionList() == nil {
		return
	}
	if _, direct := ctx.GetParent().(*SearchAtomContext); !direct {
		return
	}
	operands := ctx.ExpressionList().AllExpression()
	if len(operands) != 1 {
		return
	}
	for parent := ctx.GetParent(); parent != nil; parent = parent.GetParent() {
		e.budget.step()
		if search, ok := parent.(*SearchOperatorContext); ok {
			leaf := e.searchLeaves[search]
			if leaf != nil {
				e.budget.reserveWork(1)
				e.predicateCandidates = append(e.predicateCandidates, predicateBindingCandidate{operand: operands[0], leaf: leaf, predicate: search.SearchPredicate()})
			}
			return
		}
	}
}
func (c *kqlBindingContext) recordPredicateReference(token antlr.Token, id string) {
	key := invocationOccurrence{path: c.path, token: token.GetTokenIndex()}
	if _, exists := c.session.predicateReferences[key]; !exists {
		c.session.budget.reserveWork(1)
	}
	c.session.predicateReferences[key] = id
}

// Only exact represented occurrences are masked. Other uses of the same name
// still participate in conservative hidden-dependency detection.
func (c *kqlBindingContext) predicateTextWithoutOwnedReferences(ctx antlr.ParserRuleContext, owners *kqlSourceOwners) string {
	if c == nil {
		return ctx.GetText()
	}
	s := c.session
	tokens := c.tokens(ctx, owners)
	if len(tokens) == 0 {
		return ctx.GetText()
	}
	span := s.span(tokens)
	text := s.text(span)
	s.budget.reserveMetadata(1, len(text))
	masked := []byte(text)
	for _, token := range tokens {
		s.budget.step()
		id, handled := s.predicateReferences[invocationOccurrence{path: c.path, token: token.GetTokenIndex()}]
		if !handled {
			continue
		}
		owned := id == ""
		if !owned {
			for _, inv := range s.graph.Invocations {
				s.budget.step()
				if inv.ID == id {
					owned = c.invocationBodyOwned(inv)
					break
				}
			}
		}
		if !owned {
			continue
		}
		part := s.span([]antlr.Token{token})
		for i := part.StartByte - span.StartByte; i < part.EndByte-span.StartByte; i++ {
			s.budget.step()
			masked[i] = ' '
		}
	}
	return string(masked)
}
