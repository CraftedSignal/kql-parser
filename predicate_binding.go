package kql

type predicateBindingOwner struct {
	path, stage string
	span        AuthoredSourceSpan
}

type predicateBindingCandidate struct {
	operand IExpressionContext
	leaf    *ConditionExpression
}

func (b *kqlDataflowBuilder) attachPredicateBindingInputs() {
	c := b.extractor.bindingContext
	if c == nil {
		return
	}
	for _, candidate := range b.extractor.predicateCandidates {
		b.budget.step()
		if candidate.leaf == nil || candidate.leaf.Scalar == nil || candidate.leaf.Scalar.InputScopeID == "" {
			continue
		}
		tokens := significantKQLTokens(c.tokens(candidate.operand, b.owners), b.budget)
		for len(tokens) > 1 && tokens[0].GetTokenType() == KQLLexerLPAREN && matchingParen(tokens, 0, b.budget) == len(tokens)-1 {
			tokens = tokens[1 : len(tokens)-1]
		}
		if len(tokens) != 1 || !isKQLNameToken(tokens[0]) {
			continue
		}
		name := scalarBodyName(tokens[0], b.budget)
		binding, _, found := scalarSubqueryLookupScope(c.locals, name, b.budget)
		if !found {
			binding, _, found = scalarSubqueryLookupScope(c.env, name, b.budget)
		}
		if !found || !binding.tabular || binding.formal || binding.function {
			continue
		}
		ref := b.lookupValue(candidate.leaf.Scalar.InputScopeID, name)
		resolution := ""
		switch ref.Kind {
		case "absent":
			resolution = "lexical"
		case "input":
			resolution = "schema_dependent"
		case "unknown":
			scopeID := candidate.leaf.Scalar.InputScopeID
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
					if b.flow.Stages[i].ID == candidate.leaf.Scalar.StageID {
						b.diagnostic(&b.flow.Stages[i], "unresolved_predicate_binding", "predicate operand row scope is opaque")
						break
					}
				}
				continue
			}
		default:
			continue
		}
		previousPending := c.session.pendingPredicate
		c.session.pendingPredicate = invocationOccurrence{path: c.path, token: tokens[0].GetTokenIndex()}
		_, id, handled := c.evaluate(tokens, nil)
		c.session.pendingPredicate = previousPending
		if !handled || id == "" {
			continue
		}
		owner := predicateBindingOwner{path: c.path, stage: candidate.leaf.Scalar.StageID, span: c.session.span(tokens)}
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
			link.ColumnAlternative = &FieldBindingRef{ScopeID: candidate.leaf.Scalar.InputScopeID, Kind: "unknown"}
			b.budget.reserveMetadata(1, 0)
		}
		candidate.leaf.Scalar.TabularInputs = append(candidate.leaf.Scalar.TabularInputs, link)
	}
}
func (c *kqlBindingContext) isCompletePredicateInvocation(inv BindingInvocation) bool {
	owner, exists := c.session.predicateOwners[inv.ID]
	if !exists || owner.path != c.session.invocationPaths[inv.ID] || owner.path == "" || owner.span != inv.SourceSpan || owner.stage == "" {
		return false
	}
	return inv.Complete && inv.Body != nil && len(inv.Body.Errors) == 0 && !inv.Body.ExpressionIncomplete && inv.Body.Dataflow != nil && inv.Body.Dataflow.Complete && inv.Body.Dataflow.OutputScopeID != ""
}
