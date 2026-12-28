package kql

import (
	"context"
	"sort"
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

const (
	numericMicrosecondUnit  = "microsecond"
	numericMicrosecondsUnit = "microseconds"
)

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
	for _, unit := range []string{"milliseconds", "millisecond", numericMicrosecondsUnit, numericMicrosecondUnit, "nanoseconds", "nanosecond", "minutes", "minute", "seconds", "second", "hours", "hour", "days", "day", "ticks", "tick", "min", "sec", "hr", "ms", "d", "h", "m", "s"} {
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
	if token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || (!indexBaseToken(previous, closedConstructor) && !selectorBaseToken(previous, closedConstructor)) {
		return false, false
	}
	return malformedIndexTextWithStructure(token.GetText(), budget, selectorBaseToken(previous, closedConstructor))
}

// selectorBaseToken is deliberately narrower than indexBaseToken: a bracketed
// table name following a qualification dot and a standalone quoted column are
// identifiers, not postfix subscripts. Scalar expressions can end in these
// tokens before an authored subscript begins.
func selectorBaseToken(token antlr.Token, closedConstructor bool) bool {
	if token == nil || token.GetTokenType() == KQLLexerDOT {
		return false
	}
	switch token.GetTokenType() {
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER, KQLLexerCLIENT_PARAMETER,
		KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL, KQLLexerDATETIME_LITERAL,
		KQLLexerTIMESPAN_LITERAL, KQLLexerTIMESPAN_SHORT, KQLLexerDYNAMIC_LITERAL,
		KQLLexerGUID_LITERAL, KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING,
		KQLLexerMULTILINE_STRING, KQLLexerHEX_NUMBER, KQLLexerREAL_NUMBER,
		KQLLexerLONG_NUMBER, KQLLexerINT_NUMBER, KQLLexerDECIMAL_NUMBER,
		KQLLexerRPAREN, KQLLexerRBRACKET:
		if token.GetTokenType() == KQLLexerRPAREN && closedConstructor {
			return false
		}
		return true
	default:
		return false
	}
}

func malformedIndexTextWithStructure(raw string, budget *parseBudget, structural bool) (bool, bool) {
	if budget == nil {
		budget = &parseBudget{ctx: context.Background(), limits: defaultParseLimits()}
	}
	if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return false, false
	}
	if _, quotedIdentifier := decodedColumnName(raw, budget); quotedIdentifier {
		// Kusto permits adjacent string literals inside bracket quoting as one
		// decoded identifier (for example `obj['lo' 'cal']`).
		return false, false
	}
	pairs := indexBracketPairs(raw, budget)
	malformed, block := malformedIndexTextDepth(raw, 0, len(raw)-1, pairs, budget, 0)
	if malformed {
		return true, block
	}
	// The lexer may emit a prefix of a nested selector as a quoted identifier
	// (for example `[p[1]` before the outer `]` token). Keep that prefix opaque
	// until the preflight scanner has assembled the complete source span.
	if pairs[0] != len(raw)-1 {
		return false, block
	}
	if structural && !validSelectorExpression(raw[1:len(raw)-1], budget, 0) {
		return true, block
	}
	return false, block
}

// Parse selector contents as the original scalar expression. The generated
// lexer normally takes bracket-quoted names as one QUOTED_IDENTIFIER token;
// within an already established index expression, nested postfix brackets
// must instead be checked recursively and projected to a harmless member
// token for the enclosing expression parse. Their exact source is always
// parsed first, so this projection cannot hide malformed nested contents.
func validSelectorExpression(text string, budget *parseBudget, depth int) bool {
	if budget == nil {
		budget = &parseBudget{ctx: context.Background(), limits: defaultParseLimits()}
	}
	if depth > budget.limits.maxNestingDepth {
		budget.reject("nesting depth")
	}
	trimmed := strings.TrimSpace(text)
	if depth > 0 && trimmed == "*" {
		// A wildcard may be a selector at the query's outer column level, but
		// it is not a scalar expression inside a nested postfix selector.
		return false
	}
	if depth > 0 && bareSelectorNumericName(trimmed) {
		return true
	}
	budget.reserveWork(len(text))
	input := &budgetCharStream{CharStream: antlr.NewInputStream(text), budget: budget}
	lexer := NewKQLLexer(input)
	lexer.RemoveErrorListeners()
	limited := &budgetLexer{Lexer: lexer, budget: budget, charge: true}
	stream := antlr.NewCommonTokenStream(limited, antlr.TokenDefaultChannel)
	stream.Fill()
	stream.Seek(0)
	budget.check()

	tokens := stream.GetAllTokens()
	if len(tokens) == 0 {
		return false
	}
	// The reference parser has two selector-only bare-name alternatives that
	// are not scalar expressions. Keep them narrow so punctuation cannot mask
	// malformed nested expressions.
	if len(tokens) >= 1 && tokens[0].GetTokenType() == KQLLexerERROR_CHAR && tokens[0].GetText() == "@" && (len(tokens) == 1 || tokens[1].GetTokenType() == antlr.TokenEOF) {
		return true
	}
	// Kusto's selector grammar accepts the bare keyword `not` as an index key,
	// although the general scalar-expression rule consumes it as a unary
	// operator. This is the selector-only alternative `expression | NOT`.
	if len(tokens) >= 1 && tokens[0].GetTokenType() == KQLLexerNOT && (len(tokens) == 1 || tokens[1].GetTokenType() == antlr.TokenEOF) {
		return true
	}
	// A quoted property after a dot is a path selector, not another postfix
	// subscript. Validate its complete quoted-name spelling with the shared
	// decoder, then project only that token to a harmless member. Keeping the
	// authored dot lets the expression parser reject a missing base or doubled
	// dot. Token positions preserve whitespace/comments without scanning them
	// again, and the original source remains untouched for extraction.
	// The trailing delimiter prevents an authored adjacent token from fusing
	// with either validation-only member replacement.
	const validationMember = "kql_index "
	var projected strings.Builder
	var offsets []int
	last, previous := 0, 0
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if previous == KQLLexerDOT && kind == KQLLexerQUOTED_IDENTIFIER {
			if _, ok := decodedColumnName(token.GetText(), budget); ok {
				if offsets == nil {
					budget.reserveWork(len(text))
					offsets = newKQLRuneByteIndex(text, budget)
				}
				start, end := offsets[token.GetStart()], offsets[token.GetStop()+1]
				projected.WriteString(text[last:start])
				budget.reserveWork(len(validationMember))
				projected.WriteString(validationMember)
				last = end
			}
		}
		previous = kind
	}
	if last > 0 {
		projected.WriteString(text[last:])
		text = projected.String()
	}
	// The generated lexer can emit an unfinished QUOTED_IDENTIFIER prefix for
	// nested selectors (for example `[p[1e]`). Use source bracket pairs to
	// identify postfix brackets without relying on that lossy token boundary.
	pairs := indexBracketPairs(text, budget)
	var edits []kqlSourceEdit
	for open, close := range pairs {
		budget.step()
		if close <= open || close >= len(text) || !selectorPostfixBracket(text, open, budget) {
			continue
		}
		edits = appendTemporary(edits, budget, kqlSourceEdit{Start: open, End: close + 1, Parts: []kqlSourcePart{{Text: "." + validationMember}}})
	}
	// Bracket pairs include contained selectors. Validate their original
	// contents recursively, then project only outermost disjoint spans here.
	// Sorting also makes reverse application independent of map enumeration.
	sort.Slice(edits, func(i, j int) bool { budget.step(); return edits[i].Start < edits[j].Start })
	selected := edits[:0]
	lastEnd := 0
	for _, edit := range edits {
		budget.step()
		if edit.Start < lastEnd {
			continue // its enclosing selector is validated by the recursion below
		}
		if !validSelectorExpression(text[edit.Start+1:edit.End-1], budget, depth+1) {
			return false
		}
		selected = append(selected, edit)
		lastEnd = edit.End
	}
	edits = selected
	for i := len(edits) - 1; i >= 0; i-- {
		edit := edits[i]
		budget.reserveWork(len(text) + 1 + len(validationMember))
		text = text[:edit.Start] + "." + validationMember + text[edit.End:]
	}

	listener := &errorListener{budget: budget}
	input = &budgetCharStream{CharStream: antlr.NewInputStream(text), budget: budget}
	lexer = NewKQLLexer(input)
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(listener)
	limited = &budgetLexer{Lexer: lexer, budget: budget, charge: true}
	stream = antlr.NewCommonTokenStream(limited, antlr.TokenDefaultChannel)
	stream.Fill()
	stream.Seek(0)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	parser.Expression()
	return len(listener.errors) == 0 && stream.LA(1) == antlr.TokenEOF
}

func selectorPostfixBracket(text string, open int, budget *parseBudget) bool {
	for at := open - 1; at >= 0; at-- {
		budget.step()
		if strings.ContainsRune(" \t\r\n\f", rune(text[at])) {
			continue
		}
		c := text[at]
		return isIdentChar(c) || strings.ContainsRune(")]'\"", rune(c))
	}
	return false
}

func bareSelectorNumericName(text string) bool {
	if len(text) < 2 || text[0] < '0' || text[0] > '9' {
		return false
	}
	hasLetter := false
	for i := 1; i < len(text); i++ {
		c := text[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' {
			hasLetter = true
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return hasLetter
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
		if next, found := skipSelectorLexicalRegion(text, at, len(text), budget); found {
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
		if next, found := skipSelectorLexicalRegion(raw, at, len(raw), budget); found {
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
		if next, found := skipSelectorLexicalRegion(text, at, len(text), budget); found {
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

// Backtick is not a Kusto string delimiter. The general source scanner treats
// it as quoted trivia for unrelated contexts; selector interiors must leave it
// visible so it cannot hide a malformed nested bracket from validation.
func skipSelectorLexicalRegion(text string, at, end int, budget *parseBudget) (int, bool) {
	if at >= 0 && at < end && text[at] == '`' {
		return at, false
	}
	return skipKQLLexicalRegion(text, at, end, budget)
}
