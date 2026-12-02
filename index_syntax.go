package kql

import (
	"context"
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// Wildcard-name segments have different keyword rules from scalar names.
// This set is checked against the pinned Kusto reference for both sides of *.
func reservedWildcardSegment(name string) bool {
	switch name {
	case "and", "asc", "bagexpansion", "between", "contains_cs", "datascope", "datetime", "decimal", "decodeblocks", "desc", "double", "dynamic", "endswith", "endswith_cs", "false", "first", "has_all", "has_any", "has_cs", "hasprefix", "hasprefix_cs", "hassuffix", "hassuffix_cs", "int", "isfuzzy", "kind", "last", "long", "or", "others", "project", "real", "startswith", "startswith_cs", "string", "timespan", "true", "union", "with_itemindex", "with_match_id", "withsource":
		return true
	default:
		return false
	}
}

// A numeric or duration literal before a trailing * is an incomplete
// multiplication, not a wildcard name. Kusto's textual duration units are
// case-sensitive and do not accept exponent notation.
func numericOrDurationToken(text string) bool {
	if _, err := strconv.ParseFloat(text, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseInt(text, 0, 64); err == nil {
		return true
	}
	for _, unit := range []string{"milliseconds", "millisecond", "microseconds", "microsecond", "nanoseconds", "nanosecond", "minutes", "minute", "seconds", "second", "hours", "hour", "days", "day", "ticks", "tick", "min", "sec", "hr", "ms", "d", "h", "m", "s"} {
		if !strings.HasSuffix(text, unit) {
			continue
		}
		number := strings.TrimSuffix(text, unit)
		if number == "" {
			continue
		}
		digits := true
		for i := 0; i < len(number); i++ {
			if number[i] < '0' || number[i] > '9' {
				digits = false
				break
			}
		}
		if digits {
			return true
		}
	}
	return false
}

// wildcardIndex returns whether text is a contiguous wildcard expression and
// whether one of its identifier segments is reserved in this context.
func wildcardIndex(text string, budget *parseBudget) (bool, bool) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, "*") {
		return false, false
	}
	start := 0
	for i := 0; i <= len(text); i++ {
		budget.step()
		if i < len(text) && text[i] != '*' {
			if !isIdentChar(text[i]) {
				return false, false
			}
			continue
		}
		if i > start && reservedWildcardSegment(text[start:i]) {
			return true, true
		}
		if i < len(text) {
			start = i + 1
		}
	}
	// A bare numeric operand followed by * needs a right operand; names like
	// 1x* and suffix patterns such as *1 are still valid wildcard expressions.
	if text[len(text)-1] == '*' {
		first := strings.IndexByte(text, '*')
		if first > 0 && numericOrDurationToken(text[:first]) {
			return true, true
		}
	}
	return true, false
}

func indexBaseToken(token antlr.Token, closedConstructor bool) bool {
	if token == nil {
		return false
	}
	switch token.GetTokenType() {
	case KQLLexerDOT, KQLLexerQUOTED_IDENTIFIER, KQLLexerRBRACKET:
		return true
	case KQLLexerRPAREN:
		return !closedConstructor
	default:
		return isSimpleIdentifier(token.GetText())
	}
}

// A bracket token may hide syntax that later normalization replaces with an
// opaque marker. Only reject unambiguous malformed shapes here; nested calls,
// strings, and dynamic literals retain their own grammar and delimiters.
func malformedIndexToken(token, previous antlr.Token, closedConstructor bool, budget *parseBudget) (bool, bool) {
	if token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || !indexBaseToken(previous, closedConstructor) {
		return false, false
	}
	return malformedIndexText(token.GetText(), budget)
}

// A bracket can span several lexer tokens (for example across a newline or a
// nested accessor), so the same check also accepts its complete authored text.
func malformedIndexText(raw string, budget *parseBudget) (bool, bool) {
	if budget == nil {
		budget = &parseBudget{ctx: context.Background(), limits: defaultParseLimits()}
	}
	if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return false, false
	}
	var pairs map[int]int
	if strings.Contains(raw[1:len(raw)-1], "[") {
		pairs = indexBracketPairs(raw, budget)
	}
	return malformedIndexTextDepth(raw, 0, len(raw)-1, pairs, budget, 0)
}

func malformedIndexTextDepth(raw string, start, end int, pairs map[int]int, budget *parseBudget, depth int) (bool, bool) {
	if budget != nil && depth > budget.limits.maxNestingDepth {
		budget.reject("nesting depth")
	}
	if start < 0 || end >= len(raw) || start >= end {
		return false, false
	}
	text := raw[start+1 : end]
	if end, ok := letHeaderTrivia(text, 0, budget); ok && end == len(text) {
		return true, false
	}
	if !strings.Contains(text, "[") {
		if wildcard, reserved := wildcardIndex(text, budget); wildcard {
			return reserved, false
		}
	}
	parens, brackets, braces, count := 0, 0, 0, 0
	lastOperator, block := false, false
	previousWord, lastWord := false, ""
	for at := 0; at < len(text); {
		budget.step()
		if strings.HasPrefix(text[at:], "/*") {
			block = true
		}
		if next, found := skipKQLLexicalRegion(text, at, len(text), budget); found {
			if !strings.HasPrefix(text[at:], "//") && !strings.HasPrefix(text[at:], "/*") && parens == 0 && brackets == 0 && braces == 0 {
				count++
				lastOperator = false
				previousWord = false
			}
			at = next
			continue
		}
		c := text[at]
		if strings.ContainsRune(" \t\r\n\f", rune(c)) {
			at++
			continue
		}
		switch c {
		case '(':
			parens++
		case ')':
			if parens == 0 {
				return false, block
			}
			parens--
			if parens == 0 && brackets == 0 && braces == 0 {
				count++
				lastOperator = false
				previousWord = false
			}
		case '[':
			if parens == 0 && brackets == 0 && braces == 0 {
				absolute := start + 1 + at
				closeAt, found := pairs[absolute]
				if !found || closeAt >= end {
					return false, block
				}
				malformed, nestedBlock := malformedIndexTextDepth(raw, absolute, closeAt, pairs, budget, depth+1)
				block = block || nestedBlock
				if malformed {
					return true, block
				}
				at = closeAt - start
				count++
				lastOperator, previousWord = false, false
				continue
			}
			brackets++
		case ']':
			if brackets == 0 {
				return false, block
			}
			brackets--
			if parens == 0 && brackets == 0 && braces == 0 {
				count++
				lastOperator = false
				previousWord = false
			}
		case '{':
			braces++
		case '}':
			if braces == 0 {
				return false, block
			}
			braces--
			if parens == 0 && brackets == 0 && braces == 0 {
				count++
				lastOperator = false
				previousWord = false
			}
		default:
			if parens == 0 && brackets == 0 && braces == 0 {
				if c == ',' || c == ';' || c == '|' || c == '.' && at+1 < len(text) && text[at+1] == '.' {
					return true, block
				}
				count++
				if isIdentStart(c) {
					start := at
					for at < len(text) && isIdentChar(text[at]) {
						budget.step()
						at++
					}
					word := text[start:at]
					operator := false
					switch word {
					case "and", "or", "in", "between", "has", "has_cs", "has_any", "has_all", "contains", "contains_cs", "hasprefix", "hasprefix_cs", "hassuffix", "hassuffix_cs", "startswith", "startswith_cs", "endswith", "endswith_cs", "notcontains", "notcontainscs", "containscs", "like", "notlike", "likecs", "notlikecs":
						operator = true
					case "matches":
						operator = count > 1
					case "regex":
						operator = previousWord && lastWord == "matches" && lastOperator
					}
					if previousWord && !lastOperator && !operator {
						return true, block
					}
					lastOperator, previousWord, lastWord = operator, true, word
					continue
				}
				lastOperator = strings.ContainsRune("+-*/%=<>!~?", rune(c))
				previousWord = false
			}
		}
		at++
	}
	// An incomplete token can be the prefix of a nested bracket expression.
	if parens != 0 || brackets != 0 || braces != 0 {
		return false, block
	}
	if count == 1 && previousWord && isKustoNonIdentifierPathKeyword(lastWord) {
		return true, block
	}
	if lastOperator {
		// Kusto also admits contiguous wildcard names such as `a*` and `**`.
		wildcard := strings.TrimSpace(text)
		hasStar, simple := false, true
		for i := 0; i < len(wildcard); i++ {
			budget.step()
			if wildcard[i] == '*' {
				hasStar = true
				continue
			}
			if !isIdentChar(wildcard[i]) {
				simple = false
				break
			}
		}
		if !hasStar || !simple {
			return true, block
		}
	}
	return false, block
}

// Build matching bracket positions once, so nested index checks remain linear
// even when every level encloses a long literal.
func indexBracketPairs(raw string, budget *parseBudget) map[int]int {
	var stack []int
	pairs := make(map[int]int)
	for at := 0; at < len(raw); {
		budget.step()
		if next, found := skipKQLLexicalRegion(raw, at, len(raw), budget); found {
			at = next
			continue
		}
		switch raw[at] {
		case '[':
			stack = appendTemporary(stack, budget, at)
		case ']':
			if len(stack) > 0 {
				open := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				budget.reserveWork(1)
				pairs[open] = at
			}
		}
		at++
	}
	return pairs
}

// Some permissive bracket tokens stop at the first nested closing bracket.
// Track the remaining balance without treating strings or comments as syntax.
func indexBracketBalance(text string, budget *parseBudget) int {
	depth := 0
	for at := 0; at < len(text); {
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
	}
	return depth
}
