package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type tabularUDFBinding struct {
	tabular  bool
	bareCall bool
}

// usedTabularUDFs finds query-defined tabular functions referenced in a
// tabular source position. Function bodies are skipped: definitions do not
// execute merely because they appear in a let statement.
func usedTabularUDFs(declarations, usages antlr.Tree, budget *parseBudget) map[string]bool {
	query, ok := declarations.(*QueryContext)
	if !ok {
		return nil
	}
	budget.reserveWork(1)
	bindings := make(map[string]tabularUDFBinding)
	for _, statement := range query.AllStatement() {
		budget.step()
		let := statement.LetStatement()
		if let == nil || let.Identifier() == nil {
			continue
		}
		name := decodeKQLIdentifier(let.Identifier().GetText(), budget)
		binding := tabularUDFBinding{}
		if isTabularUDFLet(let) {
			binding.tabular = true
			binding.bareCall = true
			if let.FunctionParameters() != nil {
				for _, parameter := range let.FunctionParameters().AllFunctionParameter() {
					budget.step()
					if parameter.ASSIGN() == nil {
						binding.bareCall = false
						break
					}
				}
			}
		}
		budget.reserveMetadataStrings(1, name)
		budget.reserveWork(1)
		bindings[name] = binding
	}
	if len(bindings) == 0 {
		return nil
	}
	budget.reserveWork(1)
	used := make(map[string]bool)
	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		budget.step()
		if let, ok := node.(*LetStatementContext); ok && isTabularUDFLet(let) {
			return
		}
		var name string
		var bare bool
		switch ctx := node.(type) {
		case *TabularSourceContext:
			if ctx.TableName() != nil {
				name, bare = tableNameIdentifier(ctx.TableName(), budget)
			} else if ctx.FunctionCall() != nil && ctx.FunctionCall().Identifier() != nil {
				name = decodeKQLIdentifier(ctx.FunctionCall().Identifier().GetText(), budget)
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
				name = decodeKQLIdentifier(ctx.FunctionCall().Identifier().GetText(), budget)
			}
		}
		if name != "" {
			budget.step()
			if binding, found := bindings[name]; found && binding.tabular && (!bare || binding.bareCall) {
				if !used[name] {
					budget.reserveMetadataStrings(1, name)
					budget.reserveWork(1)
				}
				used[name] = true
			}
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(usages)
	return used
}

func tableNameIdentifier(ctx ITableNameContext, budget *parseBudget) (string, bool) {
	if ctx == nil || ctx.QualifiedTableName() != nil || ctx.DatabaseTableName() != nil {
		return "", false
	}
	if ctx.Identifier() != nil {
		return decodeKQLIdentifier(ctx.Identifier().GetText(), budget), true
	}
	if ctx.QUOTED_IDENTIFIER() != nil {
		return decodeKQLIdentifier(ctx.QUOTED_IDENTIFIER().GetText(), budget), true
	}
	return "", false
}

func isTabularUDFDefinition(statement IStatementContext) bool {
	if statement == nil || statement.LetStatement() == nil {
		return false
	}
	return isTabularUDFLet(statement.LetStatement())
}

func isTabularUDFLet(let ILetStatementContext) bool {
	return let != nil && let.TabularExpression() != nil && let.LPAREN() != nil
}

func hasKQLFunctionDefinitionCandidate(statements []LetStatement, budget *parseBudget) bool {
	for _, statement := range statements {
		budget.step()
		expression := strings.TrimSpace(statement.Expression)
		if expression == "" || expression[0] != '(' {
			continue
		}
		depth := 0
		close := -1
		for at := 0; at < len(expression); at++ {
			budget.step()
			if next, skipped := skipKQLLexicalRegion(expression, at, len(expression), budget); skipped {
				at = next - 1
				continue
			}
			switch expression[at] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					close = at
					at = len(expression)
				}
			}
		}
		if close < 0 {
			continue
		}
		after := skipKQLSourceTrivia(expression, close+1, len(expression), budget)
		if after < len(expression) && expression[after] == '{' {
			return true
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

func removeUsedUDFSourceNames(sources []string, used map[string]bool, budget *parseBudget) []string {
	if len(used) == 0 {
		return sources
	}
	budget.reserveWork(len(sources))
	budget.reserveOutput(len(sources))
	out := make([]string, 0, len(sources))
	for _, source := range sources {
		budget.step()
		if used[source] {
			continue
		}
		out = append(out, source)
	}
	return out
}

func tabularUDFDiagnostic(errors []string, used map[string]bool, budget *parseBudget) []string {
	if len(used) == 0 {
		return errors
	}
	for _, message := range errors {
		if strings.Contains(message, "tabular user-defined function dataflow") {
			return errors
		}
	}
	names := make([]string, 0, len(used))
	budget.reserveWork(len(used))
	for name := range used {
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
