package kql

import "github.com/antlr4-go/antlr/v4"

// explicitOutput is a planned stage-owned declaration. Nothing is published
// until every sibling has been classified.
type explicitOutput struct {
	field, kind, expression string
	declaredType            string
	expr                    IExpressionContext
	scalar                  bool
}

func (b *kqlDataflowBuilder) lexicalScalar(name string) (scalar, uncertain bool) {
	e := b.extractor
	if c := e.bindingContext; c != nil {
		binding, _, found := scalarSubqueryLookupScope(c.locals, name, b.budget)
		if !found {
			binding, _, found = scalarSubqueryLookupScope(c.env, name, b.budget)
		}
		if !found {
			return false, e.letNames[name]
		}
		if binding.declarationIncomplete {
			return false, true
		}
		if binding.formal && !binding.tabular {
			return true, false
		}
		return b.provenScalarBinding(binding, 0)
	}
	if !e.letNames[name] {
		return false, false
	}
	if !e.roleScopeBuilt {
		e.roleScopeBuilt = true
		tokens := significantKQLTokens(e.roleTokens, b.budget)
		e.roleAnalysis = analyzeKQLDeclarationInventory(nil, nil, nil, tokens, b.budget)
	}
	binding, _, found := scalarSubqueryLookupScope(e.roleAnalysis.scope, name, b.budget)
	if !found || e.roleAnalysis.ambiguousDeclarations[binding.declarationToken] {
		return false, true
	}
	return b.provenScalarBinding(binding, 0)
}

// Only syntactically proven scalar declarations are used as positive role
// evidence. Unknown calls, names and incomplete declarations stay uncertain.
func (b *kqlDataflowBuilder) provenScalarBinding(binding scalarSubqueryBinding, depth int) (bool, bool) {
	b.budget.step()
	if depth > 64 || binding.declarationIncomplete {
		return false, true
	}
	if binding.function || binding.tabular {
		return false, true
	}
	if binding.formal {
		return true, false
	}
	rhs := binding.rhs
	if len(rhs) == 1 {
		switch rhs[0].GetTokenType() {
		case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING, KQLLexerDYNAMIC_LITERAL, KQLLexerDATETIME_LITERAL, KQLLexerTIMESPAN_LITERAL, KQLLexerGUID_LITERAL, KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerHEX_NUMBER, KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL:
			return true, false
		}
		if isKQLNameToken(rhs[0]) {
			name := scalarBodyName(rhs[0], b.budget)
			parent, _, found := scalarSubqueryLookupScope(binding.localEnv, name, b.budget)
			if !found {
				parent, _, found = scalarSubqueryLookupScope(binding.env, name, b.budget)
			}
			if found {
				return b.provenScalarBinding(parent, depth+1)
			}
		}
	}
	if len(rhs) >= 3 && rhs[1].GetTokenType() == KQLLexerLPAREN && matchingParen(rhs, 1, b.budget) == len(rhs)-1 {
		switch rhs[0].GetText() {
		case "int", "long", "real", "double", "decimal", "bool", "boolean", "string", "datetime", "date", "timespan", "time", "guid", "dynamic":
			return true, false
		}
	}
	return false, true
}

func (b *kqlDataflowBuilder) explicitReference(name, input string) (string, bool, bool) {
	ref := b.lookupValue(input, name)
	if ref.Kind == "binding" {
		return "passthrough", false, true
	}
	scalar, uncertain := b.lexicalScalar(name)
	if uncertain {
		return "", false, false
	}
	switch ref.Kind {
	case "input":
		if scalar {
			return "", false, false
		}
		return "passthrough", false, true
	case "absent":
		if scalar {
			return "assignment", true, true
		}
		return "", false, false
	default:
		return "", false, false
	}
}

func (b *kqlDataflowBuilder) planExplicitOutput(name, expression, input string, expr IExpressionContext, alias bool) (explicitOutput, bool) {
	out := explicitOutput{field: name, kind: "assignment", expression: expression, expr: expr}
	if expr != nil {
		if unrepresentedTupleFunctionOutput(expr, b.budget) || !alias && b.extractor.typed != nil && b.extractor.typed.hasOpaqueReference(expr) {
			return out, false
		}
		operand := recognizeKQLOperand(expr, b.budget)
		if operand.reference && operand.rhs != nil && operand.rhs.Kind == OperandField {
			source := operand.text
			if !alias {
				if leaf := b.explicitReferenceLeaf(expr); leaf != "" {
					source = leaf
				}
			}
			kind, scalar, ok := b.explicitReference(source, input)
			if alias && !ok && b.lookupValue(input, source).Kind == "unknown" {
				scalar, uncertain := b.lexicalScalar(source)
				if !scalar && !uncertain {
					ok = true
				}
			}
			if !ok {
				return out, false
			}
			if !alias {
				out.field = source
				out.kind = kind
			} else {
				out.kind = "assignment"
			}
			out.scalar = scalar
			return out, out.field != ""
		}
		if !alias {
			return out, false
		}
	}
	if !alias {
		kind, scalar, ok := b.explicitReference(name, input)
		out.kind, out.scalar = kind, scalar
		return out, ok
	}
	return out, out.field != ""
}

func (b *kqlDataflowBuilder) publishExplicitOutputs(stage *DataflowStage, input string, outputs []explicitOutput) {
	for _, out := range outputs {
		id := ""
		if out.kind == "assignment" && out.expr != nil {
			b.addExpressionBinding(stage, out.field, out.expression, input, out.expr)
			id = stage.BindingIDs[len(stage.BindingIDs)-1]
		} else {
			id = b.addBinding(stage, out.field, out.kind, out.expression, input)
		}
		if out.declaredType != "" {
			b.budget.reserveMetadataStrings(0, out.declaredType)
			b.flow.Bindings[len(b.flow.Bindings)-1].DeclaredType = out.declaredType
		}
		noRowSource := out.scalar || stage.Command == makeSeriesCommand
		if out.kind == "passthrough" {
			ref := b.lookupValue(input, out.field)
			if ref.Kind == "binding" {
				_, upstream, sources := b.bindingOwnerAndSources(ref)
				hint, present := sources[upstream.ID]
				noRowSource = noRowSource || present && hint == ""
			}
		}
		if noRowSource {
			b.budget.reserveMetadataStrings(1, id)
			b.bindingSources[id] = ""
		}
	}
}

// Retain the authored identity at the leaf, not its transparent wrappers.
func (b *kqlDataflowBuilder) explicitReferenceLeaf(expr IExpressionContext) string {
	var node antlr.Tree = expr
	for node != nil {
		b.budget.step()
		switch leaf := node.(type) {
		case IIdentifierContext:
			return b.authoredIdentifier(leaf)
		case IPrimaryExpressionContext:
			if leaf.QUOTED_IDENTIFIER() != nil {
				return b.authoredIdentifier(leaf)
			}
		}
		node = kqlTransparentScalarChild(node, b.budget)
	}
	return ""
}
