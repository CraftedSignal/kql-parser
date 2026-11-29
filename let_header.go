package kql

import "strings"

// letKeywordEnd recognizes a lexical keyword, never a prefix such as letValue.
func letKeywordEnd(text string, at int) int {
	if at < 0 || at+3 > len(text) || !strings.EqualFold(text[at:at+3], "let") {
		return at
	}
	end := at + 3
	if end == len(text) || strings.ContainsRune(" \t\r\n\f[", rune(text[end])) || strings.HasPrefix(text[end:], "//") || strings.HasPrefix(text[end:], "/*") {
		return end
	}
	return at
}

func letHeaderTrivia(text string, at int, budget *parseBudget) (int, bool) {
	for at < len(text) {
		budget.step()
		switch {
		case strings.ContainsRune(" \t\r\n\f", rune(text[at])):
			at++
		case strings.HasPrefix(text[at:], "//"):
			for at < len(text) && text[at] != '\r' && text[at] != '\n' {
				budget.step()
				at++
			}
		case strings.HasPrefix(text[at:], "/*"):
			at += 2
			for at+1 < len(text) && text[at:at+2] != "*/" {
				budget.step()
				at++
			}
			if at+1 >= len(text) {
				return at, false
			}
			at += 2
		default:
			return at, true
		}
	}
	return at, true
}

// Read one declaration name and assignment without scanning or evaluating its
// RHS. Identity uses the same exact-case decoder as column references. The RHS
// keeps authored text; unsupported binding uses remain complete scalar leaves.
func lexicalLetAssignment(text string, budget *parseBudget) (string, string, bool) {
	start, ok := letHeaderTrivia(text, 0, budget)
	if !ok {
		return "", "", false
	}
	at := letKeywordEnd(text, start)
	if at == start {
		return "", "", false
	}
	at, ok = letHeaderTrivia(text, at, budget)
	if !ok || at >= len(text) {
		return "", "", false
	}
	nameStart := at
	name := ""
	if text[at] == '[' {
		end, _, valid := columnNameSpan(text, at, budget)
		if !valid {
			return "", "", false
		}
		name, valid = decodedColumnName(text[at:end], budget)
		if !valid {
			return "", "", false
		}
		at = end
	} else {
		if !isIdentStart(text[at]) {
			return "", "", false
		}
		for at < len(text) && isIdentChar(text[at]) {
			budget.step()
			at++
		}
		name = text[nameStart:at]
		if !isSimpleIdentifier(name) {
			return "", "", false
		}
	}
	at, ok = letHeaderTrivia(text, at, budget)
	if !ok || at >= len(text) || text[at] != '=' || at+1 < len(text) && (text[at+1] == '=' || text[at+1] == '~') {
		return "", "", false
	}
	return name, strings.TrimSpace(trimLetExpressionLineComments(text[at+1:], budget)), true
}

// Preserve line comments that are part of a multiline expression, such as a
// datatable row comment, while keeping the historical treatment of a trailing
// one-line comment after a let assignment. Strings are skipped lexically so
// comment markers inside authored string tokens remain part of the value.
func trimLetExpressionLineComments(text string, budget *parseBudget) string {
	// The common path has no comment delimiter and needs no lexical work. This
	// keeps large authored value lists within the same budget as before this
	// preservation scan was introduced.
	if !strings.Contains(text, "//") {
		return text
	}
	for i := 0; i < len(text); {
		if token, ok := compoundStringAt(text, i, budget); ok {
			i = token.end
			continue
		}
		if strings.HasPrefix(text[i:], "//") {
			end := i + 2
			for end < len(text) && text[end] != '\r' && text[end] != '\n' {
				budget.step()
				end++
			}
			if end == len(text) {
				return text[:i]
			}
			i = end
			continue
		}
		budget.step()
		i++
	}
	return text
}

func quotedLetDeclaration(text string, budget *parseBudget) bool {
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok {
		return false
	}
	end := letKeywordEnd(text, at)
	if end == at {
		return false
	}
	end, ok = letHeaderTrivia(text, end, budget)
	return ok && end < len(text) && text[end] == '['
}
