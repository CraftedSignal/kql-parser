package kql

import (
	"context"
	"regexp"
	"strings"
)

// Validate checks the supported syntax of a single query. Unlike
// ExtractConditions, which reads what it can from messy text, it rejects a
// write-up around the query, a second query after the first, an operator-first
// query, or another language. A query must include a tabular expression.
// Statement delimiter checks apply at the top level. Leading let declarations
// are removed before parsing the main query; their expression bodies, including
// nested function-body statement syntax and semantics, are not validated.
// A successful result therefore does not certify all Kusto syntax or semantics.
func Validate(query string) []string {
	return ValidateContext(context.Background(), query)
}

// ValidateContext validates within the same cooperative limits as extraction.
func ValidateContext(ctx context.Context, query string) []string {
	return validateContext(ctx, query, defaultParseLimits())
}

func validateContext(ctx context.Context, query string, limits parseLimits) (errs []string) {
	defer func() {
		if value := recover(); value != nil {
			errs = []string{parseFailure(value).Error()}
		}
	}()
	budget, cancel := newParseBudget(ctx, limits)
	defer cancel()
	return validateWithBudget(query, budget)
}

func validateWithBudget(query string, budget *parseBudget) []string {
	rejectInvalidUTF8(query, budget)
	selectorInventory := &kqlSelectorPreflight{}
	rawStream := preflight(query, budget, false, nil, selectorInventory)
	if !validEntityGroupDeclarations(rawStream.GetAllTokens(), budget) {
		budget.reserveOutput(1)
		return []string{"invalid entity_group declaration"}
	}
	if strings.TrimSpace(query) == "" {
		return []string{"query is empty"}
	}
	// The extraction lexer tolerates block comments, but Kusto syntax only
	// recognizes line comments. Inspect the authored tokens so markers inside
	// strings, quoted identifiers, and line comments are not mistaken for them.
	for _, token := range rawStream.GetAllTokens() {
		budget.step()
		if token.GetTokenType() == KQLLexerBLOCK_COMMENT {
			budget.reserveOutput(1)
			return []string{"block comments are not valid Kusto syntax; use // comments"}
		}
	}
	if selectorInventory.indexBlockComment {
		budget.reserveOutput(1)
		return []string{"block comments are not valid Kusto syntax; use // comments"}
	}
	if selectorInventory.emptyIndex {
		budget.reserveOutput(1)
		return []string{"empty index expression"}
	}
	if selectorInventory.malformedIndex {
		budget.reserveOutput(1)
		return []string{"invalid index expression"}
	}
	if adjacentStatementDeclarations(rawStream.GetAllTokens(), budget) {
		budget.reserveOutput(1)
		return []string{"query statements must be separated by a semicolon"}
	}
	if reservedLetDeclaration(rawStream.GetAllTokens(), budget) {
		budget.reserveOutput(1)
		return []string{"reserved keyword let declaration requires quoting"}
	}
	normalization := &kqlNormalizationMetadata{mapped: newKQLMappedSource(query, budget), selectorPreflight: selectorInventory}
	normalized := normalizeBudgetedMetadata(query, true, budget, normalization)
	listener := &errorListener{budget: budget}
	stream := preflight(normalized, budget, true, listener)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	tree := parser.Query()
	if tree != nil && tree.TabularExpression() == nil && len(listener.errors) == 0 {
		budget.check()
		budget.reserveOutput(1)
		return []string{"query must contain at least one tabular expression statement"}
	}
	// The extraction grammar makes statement delimiters optional for recovery.
	// Strict validation must enforce Kusto's delimiter requirement between
	// statements. Leading lets have already been removed by normalization.
	if len(listener.errors) == 0 && tree != nil {
		for _, statement := range tree.AllStatement() {
			budget.step()
			if statement.SEMICOLON() == nil {
				budget.reserveOutput(1)
				return []string{"query statements must be separated by a semicolon"}
			}
			// Preserve generated EQ() and tolerant extraction recovery, while
			// enforcing Kusto's assignment spelling in strict validation.
			if set := statement.SetStatement(); set != nil && set.EQ() != nil {
				budget.reserveOutput(1)
				return []string{"set statement assignments require =, not =="}
			}
		}
	}

	if len(listener.errors) == 0 {
		if diagnostic := reservedIdentifierDiagnostic(tree, normalization.mapped, budget); diagnostic != "" {
			budget.reserveOutput(1)
			return []string{diagnostic}
		}
	}
	if normalization.membership != nil {
		normalization.membership.bind(tree, normalized, budget)
	}
	if unprotectedMembershipFilter(tree, normalization.subqueryOffsets, budget) {
		return []string{"unsupported scalar predicate: unresolved IN subquery"}
	}
	if count, diagnostic := validateKQLSearches(tree, budget); normalization.searchCount > 0 || count > 0 {
		if diagnostic != "" {
			return []string{diagnostic}
		}
		if count != normalization.searchCount {
			return []string{"malformed or unsupported search syntax"}
		}
	}
	if diagnostic := validateKQLProjectReorders(tree, normalization.mapped, nil, stream.GetAllTokens(), len(listener.errors) > 0, budget); diagnostic != "" {
		budget.reserveOutput(1)
		return appendTemporary(listener.errors, budget, diagnostic)
	}
	if diagnostic := validateAggregateTuples(tree, normalization.mapped, nil, len(listener.errors) > 0, budget); diagnostic != "" {
		budget.reserveOutput(1)
		return appendTemporary(listener.errors, budget, diagnostic)
	}
	if !columnNamesAbsent(rawStream, stream, query, normalized, budget) {
		if _, diagnostic := validateKQLColumnNames(tree, normalization.mapped, nil, budget); diagnostic != "" {
			budget.reserveOutput(1)
			return appendTemporary(listener.errors, budget, diagnostic)
		}
	}

	budget.check()
	for i, msg := range listener.errors {
		budget.step()
		listener.errors[i] = shortenSyntaxError(msg)
	}
	return listener.errors
}

var expectedTokensRe = regexp.MustCompile(` expecting \{[^}]*\}$`)

// shortenSyntaxError drops a long list of expected tokens: where any operator
// or expression may follow, the parser names every token that can start one.
func shortenSyntaxError(msg string) string {
	if loc := expectedTokensRe.FindStringIndex(msg); loc != nil && strings.Count(msg[loc[0]:], ",") > 5 {
		return msg[:loc[0]]
	}
	return msg
}
