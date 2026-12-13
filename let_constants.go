package kql

import (
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// letConstant is the literal a let statement binds, as written in the query:
// a scalar, or the elements of a dynamic([...]) array.
type letConstant struct {
	items  []string
	list   bool
	source string
	// normalized is the parser spelling of an authored compound string.
	normalized string
	captured   bool
}

// inlineLetConstants replaces references to lets that bind a constant with
// the literal they bind, so a condition reads a let's value as it reads an
// inline literal: "x == name" becomes "x == <literal>", and "x in (name)" or
// "x has_all (name)" lists the array's elements. Only operands of comparison
// and list operators are replaced; lets that bind anything else, such as a
// tabular expression, stay names.
func inlineLetConstants(query string, lets []LetStatement, budget *parseBudget) string {
	return inlineLetConstantsWithSource(query, lets, budget, nil, nil)
}

func inlineLetConstantsWithSource(query string, lets []LetStatement, budget *parseBudget, protection *typedProtection, recorder *kqlSourceRecorder) string {
	return inlineLetConstantsWithCaptured(query, lets, nil, budget, protection, recorder)
}

func inlineLetConstantsWithCaptured(query string, lets []LetStatement, captured map[string]letConstant, budget *parseBudget, protection *typedProtection, recorder *kqlSourceRecorder) string {
	budget.step()
	// Only substitute in a later top-level statement, after proving that
	// bindings are unique and no function scope or column assignment shadows
	// them. Ambiguous queries keep their bindings and scalar predicates.
	if len(lets) == 0 && len(captured) == 0 {
		return query
	}
	names := make(map[string]bool, len(lets))
	candidates := make(map[string]letConstant, len(lets))
	for name, constant := range captured {
		budget.step()
		names[name], candidates[name] = true, constant
	}
	for _, binding := range lets {
		budget.step()
		if names[binding.Name] {
			return query
		}
		names[binding.Name] = true
		if constant, ok := parseLetConstant(binding.Expression, budget); ok {
			candidates[binding.Name] = constant
		}
	}
	if len(candidates) == 0 {
		return query
	}
	input := &budgetCharStream{CharStream: antlr.NewInputStream(query), budget: budget}
	var lexer antlr.Lexer = NewKQLLexer(input)
	lexer.RemoveErrorListeners()
	if budget != nil {
		lexer = &budgetLexer{Lexer: lexer, budget: budget}
	}
	lists := &letListProof{query: query, constants: candidates, budget: budget, protection: protection}
	bytePosition, runePosition := 0, 0
	var previous, beforePrevious antlr.Token
	for token := lexer.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = lexer.NextToken() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if token.GetTokenType() == KQLLexerLBRACE {
			return query
		}
		if token.GetTokenType() == KQLLexerASSIGN && previous != nil && names[decodeKQLIdentifier(previous.GetText(), budget)] && (beforePrevious == nil || beforePrevious.GetTokenType() != KQLLexerLET) {
			return query
		}
		if constant, known := candidates[decodeKQLIdentifier(token.GetText(), budget)]; known && (previous == nil || previous.GetTokenType() != KQLLexerLET) {
			// An occurrence outside a supported RHS operand can introduce a
			// column (range, mv-expand, summarize BY, project, ...), or occur
			// in another scope. Without schema resolution its binding is unknown.
			for runePosition < token.GetStart() {
				budget.step()
				_, size := utf8.DecodeRuneInString(query[bytePosition:])
				bytePosition += size
				runePosition++
			}
			start := bytePosition
			end := start + len(token.GetText())
			if _, safe := letConstantOperand(query, start, end, constant, lists); !safe {
				return query
			}
		}
		beforePrevious, previous = previous, token
	}
	constants := make(map[string]letConstant, len(lets))
	for name, constant := range captured {
		budget.step()
		constants[name] = constant
	}
	statements := splitStatements(query)
	normalizedBytes := len(statements) - 1
	for _, statement := range statements {
		normalizedBytes += len(statement)
	}
	statementStart := 0
	for index, statement := range statements {
		budget.step()
		name, expression, isLet := parseLetAssignment(strings.TrimSpace(trimLeadingComments(statement)), budget)
		if isLet {
			if constant, ok := parseLetConstant(expression, budget); ok {
				constants[name] = constant
			}
			statementStart += len(statement) + 1
			continue
		}
		// Account for every other statement before growing this one, so
		// splitting the query never resets the normalized-input byte cap.
		otherBytes := normalizedBytes - len(statement)
		statements[index] = inlineLetConstantOperands(statement, constants, budget, otherBytes, protection, recorder, statementStart)
		normalizedBytes = otherBytes + len(statements[index])
		statementStart += len(statement) + 1
	}
	result := strings.Join(statements, ";")
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, budget)
		if recorder.Source.Text != result {
			sourceAbort("let substitution edit text mismatch")
		}
	}
	budget.input(result)
	return result
}

func inlineLetConstantOperands(query string, constants map[string]letConstant, budget *parseBudget, otherBytes int, protection *typedProtection, recorder *kqlSourceRecorder, base int) string {
	if len(constants) == 0 {
		return query
	}

	lists := &letListProof{query: query, constants: constants, budget: budget, protection: protection}
	var b strings.Builder
	write := func(value string) {
		budget.step()
		if budget != nil && len(value) > budget.limits.maxInputBytes-otherBytes-b.Len() {
			budget.reject("normalized input bytes")
		}
		b.WriteString(value)
	}
	last := 0
	for i := 0; i < len(query); {
		budget.step()
		ch := query[i]
		switch {
		case ch == '/' && i+1 < len(query) && query[i+1] == '/':
			for i < len(query) && query[i] != '\r' && query[i] != '\n' {
				i++
			}
		case isStringLiteralStart(query, i):
			i = stringLiteralEnd(query, i)
			if i < 0 {
				i = len(query)
			}
		case isIdentStart(ch) && (i == 0 || !isIdentChar(query[i-1]) && query[i-1] != '.'):
			end := i
			for end < len(query) && isIdentChar(query[end]) {
				end++
			}
			if constant, ok := constants[query[i:end]]; ok {
				if literal, ok := letConstantOperand(query, i, end, constant, lists); ok {
					if protection != nil {
						if constant.list {
							// Every item's origin shares the list source; charge it once.
							budget.reserveMetadataStrings(0, constant.source)
							budget.reserveWork(len(constant.items))
							parts := make([]string, 0, len(constant.items))
							var group *wholeListOrigin
							if constant.captured {
								budget.reserveWork(1)
								group = &wholeListOrigin{marker: protection.next}
							}
							for _, item := range constant.items {
								parts = append(parts, protection.mark(letOrigin{source: item, binding: query[i:end], listSource: constant.source, normalized: item, wholeListOccurrence: group}, budget)+item)
							}
							literal = strings.Join(parts, ", ")
						} else {
							literal = protection.mark(letOrigin{source: constant.items[0], binding: query[i:end], normalized: literal}, budget) + literal
						}
					}
					write(query[last:i])
					write(literal)
					if recorder != nil {
						recorder.replace(base+i, base+end, literal, "")
					}
					last = end
				}
			}
			i = end
		default:
			i++
		}
	}
	if last == 0 {
		return query
	}
	write(query[last:])
	return b.String()
}

var (
	letListOperators = map[string]bool{
		"in": true, "!in": true, "in~": true, "!in~": true, "has_any": true, "has_all": true,
	}
	letComparisonOperators = map[string]bool{
		"==": true, "!=": true, "=~": true, "!~": true, "<": true, "<=": true, ">": true, ">=": true,
		"has": true, "!has": true, "has_cs": true, "!has_cs": true,
		"contains": true, "!contains": true, "contains_cs": true, "!contains_cs": true,
		"startswith": true, "!startswith": true, "startswith_cs": true, "!startswith_cs": true,
		"endswith": true, "!endswith": true, "endswith_cs": true, "!endswith_cs": true,
		"hasprefix": true, "!hasprefix": true, "hasprefix_cs": true, "!hasprefix_cs": true,
		"hassuffix": true, "!hassuffix": true, "hassuffix_cs": true, "!hassuffix_cs": true,
	}
)

// letConstantOperand returns the literal that replaces the let name at
// query[start:end]: the array's elements, or the scalar, when the name is the
// whole list of a list operator; the scalar when the name follows a
// comparison operator.
func letConstantOperand(query string, start, end int, constant letConstant, lists *letListProof) (string, bool) {
	before := strings.TrimRight(query[:start], " \t\r\n")
	after := strings.TrimLeft(query[end:], " \t\r\n")
	if strings.HasSuffix(before, "(") && strings.HasPrefix(after, ")") {
		operator, _ := trailingOperator(before[:len(before)-1])
		if !letListOperators[operator] {
			return "", false
		}
		if constant.normalized != "" {
			return constant.normalized, true
		}
		return strings.Join(constant.items, ", "), true
	}
	if (strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",")) && lists.safeItem(start, end) {
		if constant.normalized != "" {
			return constant.normalized, true
		}
		return strings.Join(constant.items, ", "), true
	}

	if constant.list {
		return "", false
	}
	operator, rest := trailingOperator(before)
	if operator == "regex" {
		operator, _ = trailingOperator(rest)
		if operator != "matches" {
			return "", false
		}
	} else if !letComparisonOperators[operator] {
		return "", false
	}
	if constant.normalized != "" {
		return constant.normalized, true
	}
	return constant.items[0], true
}

// trailingOperator splits the operator that ends s, lower-cased, from the
// text before it: a word such as has or !in~, or a symbol such as >=.
func trailingOperator(s string) (string, string) {
	s = strings.TrimRight(s, " \t\r\n")
	end := len(s)
	i := end
	if i > 0 && s[i-1] == '~' && i > 1 && isIdentChar(s[i-2]) {
		i-- // in~, !in~
	}
	if i > 0 && isIdentChar(s[i-1]) {
		for i > 0 && isIdentChar(s[i-1]) {
			i--
		}
		if i > 0 && s[i-1] == '!' {
			i--
		}
	} else {
		for i > 0 && strings.IndexByte("=<>!~", s[i-1]) >= 0 {
			i--
		}
	}
	return strings.ToLower(s[i:end]), s[:i]
}

// parseLetConstant reads the literal a let binds: a string, number or
// boolean, or dynamic([...]) of those.
func parseLetConstant(expression string, budgets ...*parseBudget) (letConstant, bool) {
	budget := suppliedBudget(budgets)
	expression = strings.TrimSpace(expression)
	if isScalarLiteral(expression) {
		budget.reserveWork(1)
		return letConstant{items: []string{expression}, source: expression}, true
	}
	// Use the same validated concatenation plan as inline string operands.
	// Keep the authored run separate so the substitution marker owns both
	// its exact spelling and binding; later normalization must not replace
	// that marker with an unbound compound-string origin.
	if first, stringStart := compoundStringAt(expression, 0, budget); stringStart && !first.boundary {
		normalized := joinAdjacentStringLiterals(expression, budget)
		if token, ok := compoundStringAt(normalized, 0, budget); ok && token.valid && !token.boundary && token.end == len(normalized) {
			budget.reserveWork(1)
			return letConstant{items: []string{expression}, source: expression, normalized: normalized}, true
		}
		return letConstant{}, false
	}
	body, ok := dynamicArrayBody(expression)
	if !ok {
		return letConstant{}, false
	}
	items := splitListItems(body, budget)
	for _, item := range items {
		if !isScalarLiteral(item) {
			return letConstant{}, false
		}
	}
	if len(items) == 0 {
		return letConstant{}, false
	}
	return letConstant{items: items, list: true, source: expression}, true
}

func dynamicArrayBody(expression string) (string, bool) {
	expression = strings.TrimSpace(expression)
	if !strings.HasPrefix(strings.ToLower(expression), "dynamic") {
		return "", false
	}
	body := strings.TrimSpace(expression[len("dynamic"):])
	if !strings.HasPrefix(body, "(") || !strings.HasSuffix(body, ")") {
		return "", false
	}
	body = strings.TrimSpace(body[1 : len(body)-1])
	if !strings.HasPrefix(body, "[") || !strings.HasSuffix(body, "]") {
		return "", false
	}
	return body[1 : len(body)-1], true
}

// isScalarLiteral reports whether s is exactly one string, number or boolean
// literal.
func isScalarLiteral(s string) bool {
	if isStringLiteralStart(s, 0) {
		return stringLiteralEnd(s, 0) == len(s)
	}
	if numericToken.MatchString(strings.TrimLeft(s, "+-")) {
		return true
	}
	switch strings.ToLower(s) {
	case "true", "false":
		return true
	}
	return false
}

// splitListItems splits the comma-separated elements of an array literal,
// ignoring commas inside strings.
func splitListItems(s string, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	count := 0
	visitListItems(s, budget, func(string) bool { count++; return true })
	budget.reserveWork(count)
	items := make([]string, 0, count)
	visitListItems(s, budget, func(item string) bool { items = append(items, item); return true })
	return items
}

// Scan without materializing a split slice. Callers first count/validate, then
// reserve exact backing capacity before a second pass materializes the items.
func visitListItems(s string, budget *parseBudget, visit func(string) bool) bool {
	start := 0
	for i := 0; i < len(s); {
		budget.step()
		switch {
		case isStringLiteralStart(s, i):
			i = stringLiteralEnd(s, i)
			if i < 0 {
				return visit(strings.TrimSpace(s[start:]))
			}
		case s[i] == ',':
			if !visit(strings.TrimSpace(s[start:i])) {
				return false
			}
			i++
			start = i
		default:
			i++
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" || start > 0 {
		return visit(rest)
	}
	return true
}

// isStringLiteralStart reports whether a regular, verbatim (@"..."), or
// multiline string literal starts at s[i].
func isStringLiteralStart(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	if strings.HasPrefix(s[i:], "```") || strings.HasPrefix(s[i:], `"""`) {
		return true
	}
	if s[i] == '"' || s[i] == '\'' {
		return true
	}
	return s[i] == '@' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'')
}

// stringLiteralEnd returns the index just past the string literal starting
// at s[start], or -1 when it is not closed. Regular strings escape with a
// backslash, verbatim strings double the quote, and multiline strings close
// at the next matching triple delimiter.
func stringLiteralEnd(s string, start int) int {
	if start < 0 || start >= len(s) {
		return -1
	}
	for _, delimiter := range []string{"```", `"""`} {
		if strings.HasPrefix(s[start:], delimiter) {
			close := strings.Index(s[start+len(delimiter):], delimiter)
			if close < 0 {
				return -1
			}
			return start + len(delimiter) + close + len(delimiter)
		}
	}
	verbatim := s[start] == '@'
	i := start
	if verbatim {
		i++
	}
	quote := s[i]
	for i++; i < len(s); i++ {
		switch {
		case verbatim && s[i] == quote && i+1 < len(s) && s[i+1] == quote:
			i++
		case !verbatim && s[i] == '\\':
			i++
		case s[i] == quote:
			return i + 1
		}
	}
	return -1
}

// letListProof lazily validates each list once per normalization pass. Only
// exact item spans from a completely proven list may be substituted.
type letListProof struct {
	query      string
	constants  map[string]letConstant
	budget     *parseBudget
	protection *typedProtection
	spans      map[int]int
}

func (p *letListProof) safeItem(start, end int) bool {
	if p.spans == nil {
		p.build()
	}
	return p.spans[start] == end
}

func (p *letListProof) build() {
	p.spans = make(map[int]int)
	q := p.query
	for i := 0; i < len(q); i++ {
		p.budget.step()
		if isStringLiteralStart(q, i) {
			stop := stringLiteralEnd(q, i)
			if stop < 0 {
				return
			}
			i = stop - 1
			continue
		}
		if q[i] == '/' && i+1 < len(q) && q[i+1] == '/' {
			for i < len(q) && q[i] != '\n' {
				p.budget.step()
				i++
			}
			continue
		}
		if q[i] != '(' {
			continue
		}
		op, _ := trailingOperator(q[:i])
		if !letListOperators[op] {
			continue
		}
		close, spans, valid := p.list(i)
		if close < 0 {
			return
		}
		if valid {
			for start, end := range spans {
				p.budget.step()
				p.budget.reserveWork(1)
				p.spans[start] = end
			}
		}
		i = close
	}
}

func (p *letListProof) list(open int) (int, map[int]int, bool) {
	q := p.query
	spans := make(map[int]int)
	itemStart, depth, valid := open+1, 0, true
	validate := func(stop int) {
		item := strings.TrimSpace(q[itemStart:stop])
		left := itemStart + len(q[itemStart:stop]) - len(strings.TrimLeft(q[itemStart:stop], " \t\r\n"))
		if _, ok := p.constants[item]; ok {
			p.budget.reserveWork(1)
			spans[left] = left + len(item)
			return
		}
		if p.protection != nil {
			if source, ok := p.protection.shields[item]; ok {
				item = source
			}
		}
		if _, ok := parseLetConstant(item, p.budget); !ok {
			valid = false
		}
	}
	for i := open + 1; i < len(q); i++ {
		p.budget.step()
		if isStringLiteralStart(q, i) {
			stop := stringLiteralEnd(q, i)
			if stop < 0 {
				return -1, nil, false
			}
			i = stop - 1
			continue
		}
		switch q[i] {
		case '(', '[':
			depth++
		case ']':
			depth--
			if depth < 0 {
				return -1, nil, false
			}
		case ')':
			if depth == 0 {
				validate(i)
				return i, spans, valid
			}
			depth--
		case ',':
			if depth == 0 {
				validate(i)
				itemStart = i + 1
			}
		}
	}
	return -1, nil, false
}
