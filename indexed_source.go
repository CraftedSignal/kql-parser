package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// indexedSource recognizes source-position subscripts, member calls, and member
// access after a parenthesized base. None proves the resulting table identity.
func indexedSource(text string, budget *parseBudget) (int, bool) {
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok || at >= len(text) {
		return 0, false
	}
	scopeFunction := func(name string) bool {
		switch name {
		case "database", "cluster", "workspace", "app":
			return true
		default:
			return false
		}
	}
	parenthesized := text[at] == '('
	baseName := ""
	switch text[at] {
	case '(':
		close := findKQLMatchingParen(text, at, budget)
		if close < 0 {
			return 0, false
		}
		at = close + 1
	case '[':
		var valid bool
		at, _, valid = columnNameSpan(text, at, budget)
		if !valid {
			return 0, false
		}
	default:
		if !isIdentStart(text[at]) {
			return 0, false
		}
		start := at
		for at < len(text) && isIdentChar(text[at]) {
			budget.step()
			at++
		}
		baseName = text[start:at]
	}
	scope := false
	next, valid := letHeaderTrivia(text, at, budget)
	if valid && next < len(text) && text[next] == '(' {
		// Their following brackets are constructor data, not subscripts.
		if baseName == "datatable" || baseName == "externaldata" {
			return 0, false
		}
		// Unscoped calls need a following bracket to be indexed. Scope calls
		// may instead lead to member calls. Avoid rescanning other large literals.
		firstClose := strings.IndexByte(text[next:], ')')
		if firstClose < 0 || strings.LastIndexByte(text, '[') < next+firstClose && !scopeFunction(baseName) {
			return 0, false
		}
		close := findKQLMatchingParen(text, next, budget)
		if close < 0 {
			return 0, false
		}
		at = close + 1
		scope = scopeFunction(baseName)
	}
	scopedBase := scope
	end, indexed := at, false
	for {
		at, ok = letHeaderTrivia(text, at, budget)
		if !ok || at >= len(text) {
			break
		}
		if text[at] == '.' {
			if parenthesized || scopedBase && !scope {
				indexed = true
			}
			at, ok = letHeaderTrivia(text, at+1, budget)
			if !ok || at >= len(text) {
				return 0, false
			}
			if scope && text[at] == '[' {
				if next, _, valid := columnNameSpan(text, at, budget); valid {
					at, end, scope = next, next, false
					continue
				}
			}
			if text[at] != '[' {
				if !isIdentStart(text[at]) {
					return 0, false
				}
				start := at
				for at < len(text) && isIdentChar(text[at]) {
					budget.step()
					at++
				}
				name := text[start:at]
				next, valid := letHeaderTrivia(text, at, budget)
				if valid && next < len(text) && text[next] == '(' {
					if !scope || !scopeFunction(name) {
						indexed = true
					}
					close := findKQLMatchingParen(text, next, budget)
					if close < 0 {
						return 0, false
					}
					at = close + 1
					scope = scope && scopeFunction(name)
				} else {
					scope = false
				}
				end = at
				continue
			}
		}
		if text[at] != '[' {
			break
		}
		depth := 0
		for at < len(text) {
			budget.step()
			if next, found := skipKQLLexicalRegion(text, at, len(text), budget); found {
				at = next
				continue
			}
			switch text[at] {
			case '[':
				depth++
			case ']':
				depth--
			}
			at++
			if depth == 0 {
				break
			}
		}
		if depth != 0 {
			return 0, false
		}
		indexed, end, scope = true, at, false
	}
	if !indexed {
		return 0, false
	}
	if at < len(text) && !strings.ContainsRune("|,;)", rune(text[at])) && !hasKeywordPrefix(strings.ToLower(text[at:]), "on") {
		return 0, false
	}
	return end, true
}

// Empty source/field subscripts are not Kusto syntax. Empty datatable rows
// follow a closing parenthesis and remain valid, so do not treat them as an
// accessor without stronger evidence.
func emptyIndexToken(token, previous, before antlr.Token, closedConstructor bool, budget *parseBudget) bool {
	switch token.GetTokenType() {
	case KQLLexerQUOTED_IDENTIFIER:
		if !indexBaseToken(previous, closedConstructor) {
			return false
		}
		text := token.GetText()
		if len(text) < 2 {
			return false
		}
		inner := text[1 : len(text)-1]
		end, ok := letHeaderTrivia(inner, 0, budget)
		return ok && end == len(inner)
	case KQLLexerRBRACKET:
		return previous != nil && previous.GetTokenType() == KQLLexerLBRACKET && indexBaseToken(before, closedConstructor)
	}
	return false
}

// sourceLetAlias recognizes an unqualified let name at the start of a source
// expression. A pipeline suffix preserves the source's uncertainty.
func sourceLetAlias(text string, budget *parseBudget) string {
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok || at >= len(text) {
		return ""
	}
	start := at
	var name string
	if text[at] == '[' {
		var valid bool
		at, _, valid = columnNameSpan(text, at, budget)
		if !valid {
			return ""
		}
		name, valid = decodedColumnName(text[start:at], budget)
		if !valid {
			return ""
		}
	} else {
		if !isIdentStart(text[at]) {
			return ""
		}
		for at < len(text) && isIdentChar(text[at]) {
			budget.step()
			at++
		}
		name = text[start:at]
	}
	at, ok = letHeaderTrivia(text, at, budget)
	if !ok || (at < len(text) && text[at] != '|' && text[at] != '.') {
		return ""
	}
	return name
}

// A materialized subquery preserves the identity uncertainty of its input.
func ambiguousLetExpression(text string, prior map[string]bool, budget *parseBudget, depth int) bool {
	if depth > 64 {
		budget.reject("source inventory nesting")
	}
	text = stripOuterParens(strings.TrimSpace(text))
	if strings.ContainsAny(text, "[.") {
		if _, ok := indexedSource(text, budget); ok {
			return true
		}
		if strings.Contains(text, ".") {
			if _, ok := dottedQuotedSource(text, budget); ok {
				return true
			}
		}
	}
	if len(prior) > 0 && prior[sourceLetAlias(text, budget)] {
		return true
	}
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok || !strings.HasPrefix(text[at:], "materialize") {
		return false
	}
	at += len("materialize")
	at, ok = letHeaderTrivia(text, at, budget)
	if !ok || at >= len(text) || text[at] != '(' {
		return false
	}
	end := findKQLMatchingParen(text, at, budget)
	if end < 0 {
		return false
	}
	tail, ok := letHeaderTrivia(text, end+1, budget)
	if !ok || (tail < len(text) && text[tail] != '|') {
		return false
	}
	return ambiguousLetExpression(text[at+1:end], prior, budget, depth+1)
}

// Bindings are processed in declaration order, so a later declaration can
// shadow an ambiguous source. Preserve that state in nested query contexts.
func ambiguousLetBindings(bindings []LetStatement, inherited map[string]bool, budget *parseBudget) map[string]bool {
	var ambiguous map[string]bool
	if len(inherited) > 0 {
		budget.reserveWork(len(inherited))
		ambiguous = make(map[string]bool, len(inherited))
		for name, value := range inherited {
			budget.step()
			if value {
				ambiguous[name] = true
			}
		}
	}
	for _, binding := range bindings {
		budget.step()
		uncertain := ambiguousLetExpression(binding.Expression, ambiguous, budget, 0)
		if uncertain {
			if ambiguous == nil {
				ambiguous = make(map[string]bool)
			}
			budget.reserveMetadataStrings(1, binding.Name)
			ambiguous[binding.Name] = true
		} else {
			delete(ambiguous, binding.Name)
		}
	}
	return ambiguous
}

// Only a table() selector or an actual inner pipeline proves a physical
// dependency inside a grouped accessor. A lone grouped name may be scalar.
func indexedSourceDependencies(text string, letNames map[string]bool, budget *parseBudget) []string {
	text = stripOuterParens(strings.TrimSpace(text))
	if _, ok := indexedSource(text, budget); !ok {
		return nil
	}
	for depth := 0; depth < 64; depth++ {
		at, ok := letHeaderTrivia(text, 0, budget)
		if !ok || at >= len(text) {
			return nil
		}
		if text[at] != '(' {
			if name := qualifiedDataSource(text[at:], letNames, budget); name != "" {
				return []string{name}
			}
			return nil
		}
		end := findKQLMatchingParen(text, at, budget)
		if end < 0 {
			return nil
		}
		text = stripOuterParens(strings.TrimSpace(text[at+1 : end]))
		if len(splitTopLevelPipeSegments(text)) > 1 {
			return extractDataSourcesFromQuery(text, letNames, budget)
		}
	}
	budget.reject("source inventory nesting")
	return nil
}
