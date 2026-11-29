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
	budget.check()
	// The common path has no comment delimiter and needs no lexical work. This
	// keeps large authored value lists within the same budget as before this
	// preservation scan was introduced.
	if !strings.Contains(text, "//") {
		return text
	}
	depth := 0
	terminated := false
	for i := 0; i < len(text); {
		if token, ok := compoundStringAt(text, i, budget); ok {
			i = token.end
			continue
		}
		if strings.HasPrefix(text[i:], "/*") {
			end := skipBlockComment(text, i, budget)
			i = end
			continue
		}
		if strings.HasPrefix(text[i:], "//") {
			budget.check()
			if depth == 0 && terminated {
				return text[:i]
			}
			relativeEnd := strings.IndexAny(text[i:], "\r\n")
			if relativeEnd < 0 {
				if depth == 0 {
					return text[:i]
				}
				chargeCommentTrivia(budget, len(text)-i)
				return text
			}
			end := i + relativeEnd
			chargeCommentTrivia(budget, end-i)
			i = end
			continue
		}
		budget.step()
		switch text[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				terminated = true
			}
		}
		i++
	}
	return text
}

// Block and line comments can be long trivia. Charge them in bounded chunks
// rather than once per byte: source parsers already scan these bytes, and a
// second per-byte charge made ordinary 40 KB comments exhaust the shared work
// budget. Chunk accounting still scales with comment length and checks context.
func chargeCommentTrivia(budget *parseBudget, bytes int) {
	const chunkSize = 4096
	for bytes > 0 {
		budget.step()
		if bytes <= chunkSize {
			return
		}
		bytes -= chunkSize
	}
}

func skipBlockComment(text string, start int, budget *parseBudget) int {
	depth := 1
	i := start + 2
	scanned := 0
	for i < len(text) {
		if scanned%4096 == 0 {
			budget.step()
		}
		switch {
		case strings.HasPrefix(text[i:], "/*"):
			depth++
			i += 2
			scanned += 2
		case strings.HasPrefix(text[i:], "*/"):
			depth--
			i += 2
			scanned += 2
			if depth == 0 {
				return i
			}
		default:
			i++
			scanned++
		}
	}
	return len(text)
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
