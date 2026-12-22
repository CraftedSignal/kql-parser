package kql

import (
	"context"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// sourcePatternScan follows the existing source-position/first-source heuristic,
// not transitive dependency discovery. Spans refer to its comment-free inventory
// text, never to the query/dataflow source published to callers.
type sourcePatternScan struct {
	constructorProofs *constructorExtentOwner
	text              string
	original          string
	spans             []kqlByteSpan
	patterns          []string
	patternSpans      map[kqlByteSpan]bool
	patternValues     map[kqlByteSpan]string
	seen              map[kqlByteSpan]bool
	patternSeen       map[string]bool
	budget            *parseBudget
	wrappers          []sourceWrapper
	exact             []sourceOccurrence
	letNames          map[string]bool
	collectExact      bool
	aliases           []sourceAliasBinding
	aliasSpans        map[kqlByteSpan]bool
	functionBodies    []kqlByteSpan
	wrappersOnly      bool
}

func authoredDataSourcePatterns(query string, budget *parseBudget, tokenLists ...[]antlr.Token) *sourcePatternScan {
	return authoredDataSourcePatternsWithAliases(query, budget, nil, tokenLists...)
}

func authoredDataSourcePatternsWithAliases(query string, budget *parseBudget, inherited []sourceAliasBinding, tokenLists ...[]antlr.Token) *sourcePatternScan {
	return authoredDataSourcePatternsScan(query, budget, inherited, nil, tokenLists...)
}

func authoredDataSourcePatternsFromStream(stream *antlr.CommonTokenStream, budget *parseBudget, inherited []sourceAliasBinding) *sourcePatternScan {
	owner := authoredConstructorProofs(stream, budget)
	if owner == nil {
		sourceAbort(invalidDatatableExtent)
	}
	return authoredDataSourcePatternsScan(owner.input.original, budget, inherited, owner, stream.GetAllTokens())
}

func authoredDataSourcePatternsScan(query string, budget *parseBudget, inherited []sourceAliasBinding, owner *constructorExtentOwner, tokenLists ...[]antlr.Token) *sourcePatternScan {
	budget.step()
	scan := &sourcePatternScan{constructorProofs: owner, text: query, original: query, patternSpans: map[kqlByteSpan]bool{}, seen: map[kqlByteSpan]bool{}, patternSeen: map[string]bool{}, budget: budget}
	var tokens []antlr.Token
	if len(tokenLists) > 0 {
		tokens = tokenLists[0]
	} else if strings.Contains(query, "as") {
		tokens = searchTokens(query, budget)
	}
	if len(tokens) > 0 {
		scan.aliases = sourceAliasBindings(query, tokens, budget)
	}
	for _, binding := range inherited {
		budget.step()
		budget.reserveMetadataStrings(1, binding.name)
		scan.aliases = append(scan.aliases, binding)
	}
	// Most IOC queries contain no wildcard, table(), bracketed selectors, or
	// tabular wrappers.
	// Do not repeat the statement/let scan for those already bounded inputs.
	if len(tokenLists) > 0 {
		if len(scan.aliases) == 0 && !sourceSelectorsPossible(tokenLists[0], budget) {
			return scan
		}
	} else {
		budget.reserveWork(len(query))
		if !strings.Contains(query, "*") && !strings.Contains(query, "table") && !strings.Contains(query, "[") && !strings.Contains(query, "materialize") && !strings.Contains(query, "toscalar") && !strings.Contains(query, "in") && !strings.Contains(query, "has_any") && !strings.Contains(query, "has_all") && len(scan.aliases) == 0 {
			return scan
		}
	}
	budget.reserveWork(len(query))
	text := stripKQLComments(query)
	scan.text = text
	if len(tokens) > 0 {
		scan.wrappers = sourceWrappers(query, tokens, budget)
	} else {
		scan.wrappers = sourceWrappers(query, searchTokens(query, budget), budget)
	}
	scan.query(text, 0, 0)
	for _, wrapper := range scan.wrappers {
		if wrapper.tabular {
			scan.query(text[wrapper.body.Start:wrapper.body.End], wrapper.body.Start, wrapper.depth)
		}
	}
	scan.orderPatterns()
	return scan
}

func (s *sourcePatternScan) query(text string, offset, depth int) {
	s.budget.reserveWork(len(text))
	if depth > 64 {
		s.budget.reject("source inventory nesting")
	}
	text, offset = unwrapSourceQuery(text, offset, depth, s.budget)
	// Match the existing inventory's line-based let accommodation as well as
	// ordinary semicolon-separated query statements.
	s.parts(text, splitSourceLogicalLines(text, s.budget), offset, func(part string, at int) {
		if _, rhs, ok := parseLetAssignment(strings.TrimSpace(part), s.budget); ok {
			s.statement(rhs, at+strings.Index(part, rhs), true, depth+1)
		}
	})
	segments := splitTopLevelPipeSegments(text)
	cursor := 0
	for i, segment := range segments {
		s.budget.step()
		index := strings.Index(text[cursor:], segment) + cursor
		cursor = index + len(segment)
		s.parts(segment, splitStatements(segment), offset+index, func(part string, at int) { s.statement(part, at, i == 0 || i < len(segments)-1, depth+1) })
	}
}

// splitSourceLogicalLines keeps the line-based let fallback while joining
// physical lines that belong to a quoted or bracketed expression. In
// particular, datatable row data may span lines, and inspecting its first
// line as a complete source selector would falsely reject its open bracket.
func splitSourceLogicalLines(text string, budget *parseBudget) []string {
	budget.step()
	var lines []string
	start, depth := 0, 0
	materializeContinuation := false
	for i := 0; i < len(text); {
		budget.step()
		if token, ok := compoundStringAt(text, i, budget); ok {
			i = token.end
			continue
		}
		if strings.HasPrefix(text[i:], "//") {
			relativeEnd := strings.IndexAny(text[i:], "\r\n")
			if relativeEnd < 0 {
				chargeCommentTrivia(budget, len(text)-i)
				break
			}
			end := i + relativeEnd
			chargeCommentTrivia(budget, end-i)
			i = end
			continue
		}
		if strings.HasPrefix(text[i:], "/*") {
			i = skipBlockComment(text, i, budget)
			continue
		}
		switch text[i] {
		case '(', '[', '{':
			depth++
			if text[i] == '(' {
				materializeContinuation = false
			}
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case '\n':
			if depth == 0 {
				if materializeContinuation {
					break
				}
				if materializeCallContinuesLine(text, start, i, budget) {
					materializeContinuation = true
					break
				}
				budget.reserveOutput(1)
				lines = appendTemporary(lines, budget, text[start:i])
				start = i + 1
			}
		}
		i++
	}
	budget.reserveOutput(1)
	return appendTemporary(lines, budget, text[start:])
}

// materializeCallContinuesLine keeps a Kusto materialize call together when
// whitespace or a comment separates the keyword from its opening parenthesis.
// The scan input is comment-masked, so comment text cannot satisfy the test.
func materializeCallContinuesLine(text string, start, newline int, budget *parseBudget) bool {
	const keyword = "materialize"
	// The entire input line has already been charged by the scanner. Do not
	// charge trailing whitespace a second time here; masked line comments can
	// leave a long run of spaces immediately before the newline.
	end := start + len(strings.TrimRight(text[start:newline], " \t\r\f"))
	// `end` now points just after the final non-whitespace byte.
	if end-start < len(keyword) || text[end-len(keyword):end] != keyword {
		return false
	}
	if end-len(keyword) > start {
		previous, _ := utf8.DecodeLastRuneInString(text[start : end-len(keyword)])
		if unicode.IsLetter(previous) || unicode.IsDigit(previous) || previous == '_' || previous == '.' || previous == '?' {
			return false
		}
	}
	for at := newline + 1; at < len(text); {
		budget.step()
		if strings.ContainsRune(" \t\r\n\f", rune(text[at])) {
			at++
			continue
		}
		if strings.HasPrefix(text[at:], "//") {
			if relativeEnd := strings.IndexAny(text[at+2:], "\r\n"); relativeEnd >= 0 {
				at += 2 + relativeEnd
				continue
			}
			return false
		}
		if strings.HasPrefix(text[at:], "/*") {
			at = skipBlockComment(text, at, budget)
			continue
		}
		return text[at] == '('
	}
	return false
}

func (s *sourcePatternScan) parts(text string, parts []string, offset int, visit func(string, int)) {
	// The split helpers return the original full text as their sole part when
	// there is no top-level separator. There is no span search to perform in
	// that case, and charging len(text) again made large comment trivia exhaust
	// the shared budget despite already being bounded by the source scan.
	if len(parts) == 1 {
		visit(parts[0], offset)
		return
	}
	s.budget.reserveWork(len(text) + len(parts))
	cursor := 0
	for _, part := range parts {
		at := strings.Index(text[cursor:], part)
		if at < 0 {
			sourceAbort("source inventory span unavailable")
		}
		at += cursor
		cursor = at + len(part)
		visit(part, offset+at)
	}
}

func (s *sourcePatternScan) statement(text string, offset int, leading bool, depth int) {
	s.budget.step()
	if depth > 64 {
		s.budget.reject("source inventory nesting")
	}
	trimmed := strings.TrimLeft(text, " \t\r\n,")
	offset += len(text) - len(trimmed)
	text = trimmed
	if strings.HasPrefix(text, "(") {
		text, offset = unwrapSourceQuery(text, offset, depth, s.budget)
	}
	if strings.HasPrefix(text, "(") && len(splitTopLevelPipeSegments(text)) > 1 {
		// A grouped local query may itself contain a leading source operator,
		// e.g. `((search in (T) 'x') | where A==1)`. Rescan the unwrapped
		// pipeline structurally so `search` cannot become a fake table selector.
		s.query(text, offset, depth+1)
		return
	}
	if text == "" {
		return
	}
	if isKQLSetStatement(text, s.budget) {
		return
	}
	if _, rhs, ok := parseLetAssignment(text, s.budget); ok {
		s.statement(rhs, offset+strings.Index(text, rhs), true, depth+1)
		return
	}
	lower := strings.ToLower(text)
	switch {
	case hasKQLSourceOperatorPrefix(text, "search", s.budget):
		if selectors, recognized := parsedSearchTableSelectors(text, s.budget); recognized {
			for _, selector := range selectors {
				s.selector(selector.text, offset+selector.start)
			}
			return
		}
	case strings.HasPrefix(lower, "find in"):
		open := strings.IndexByte(text, '(')
		if open >= 0 {
			if close := findMatchingParen(text, open); close > open {
				body := text[open+1 : close]
				s.parts(body, splitCommaList(body), offset+open+1, func(part string, at int) { s.selector(part, at) })
			}
		}
	case hasSourceOperatorPrefix(lower, "union"):
		rest := skipOperatorParameters(strings.TrimSpace(text[len("union"):]))
		at := offset + strings.Index(text, rest)
		s.parts(rest, splitCommaList(rest), at, func(part string, start int) {
			trimmed := strings.TrimSpace(part)
			leading := strings.Index(part, trimmed)
			if leading >= 0 && len(trimmed) >= 2 && trimmed[0] == '(' {
				// A union operand may be a complete parenthesized query, including
				// another union or a pipeline with nested source operators. Scan it
				// recursively so wildcard selector spans are authenticated before
				// normalized source inventory is collected.
				s.budget.reserveWork(len(trimmed))
				if findMatchingParen(trimmed, 0) == len(trimmed)-1 {
					s.query(trimmed, start+leading, depth+1)
					return
				}
			}
			if end, name, ok := unqualifiedSourceCall(trimmed, s.budget); ok && name != "table" {
				s.add(trimmed[:end], start+leading, false)
				return
			}
			s.selector(part, start)
		})
	case strings.HasPrefix(lower, "join "), strings.HasPrefix(lower, "lookup "):
		space := strings.IndexByte(text, ' ')
		rest := skipOperatorParameters(strings.TrimSpace(text[space+1:]))
		at := offset + strings.Index(text, rest)
		if strings.HasPrefix(rest, "(") {
			if close := findMatchingParen(rest, 0); close > 0 {
				s.query(rest[1:close], at+1, depth+1)
			}
		} else {
			s.selector(rest, at)
		}
	default:
		if leading {
			s.selector(text, offset)
		}
	}
}

type searchTableSelectorSpan struct {
	text  string
	start int
}

// parsedSearchTableSelectors uses the generated search grammar and shared
// search-scope validator so source inventory follows Kusto's actual `in (...)`
// selector list, including options between `search` and `in`.
func parsedSearchTableSelectors(text string, budget *parseBudget) ([]searchTableSelectorSpan, bool) {
	budget.reserveWork(len(text))
	stream := preflight(text, budget, false, nil)
	var first antlr.Token
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			first = token
			break
		}
	}
	if first == nil || first.GetTokenType() != KQLLexerSEARCH {
		return nil, false
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	errors := &errorListener{budget: budget}
	parser.AddErrorListener(errors)
	tree := parser.Query()
	if len(errors.errors) != 0 || tree == nil || tree.TabularExpression() == nil || tree.TabularExpression().TabularSource() == nil {
		return nil, false
	}
	search := tree.TabularExpression().TabularSource().SearchOperator()
	if search == nil {
		return nil, false
	}
	if _, diagnostic := searchPredicateContext(search, budget); diagnostic != "" {
		return nil, false
	}
	selectors := search.AllSearchTableSource()
	if len(selectors) == 0 {
		return nil, true
	}
	budget.reserveOutput(len(selectors))
	result := make([]searchTableSelectorSpan, 0, len(selectors))
	for _, selector := range selectors {
		budget.step()
		start, stop := selector.GetStart(), selector.GetStop()
		if start == nil || stop == nil || stop.GetStop() < start.GetStart() {
			return nil, false
		}
		startByte, endByte := kqlRuneSpanToBytes(text, start.GetStart(), stop.GetStop()+1, budget)
		if startByte < 0 || endByte > len(text) || endByte <= startByte {
			return nil, false
		}
		result = append(result, searchTableSelectorSpan{text: text[startByte:endByte], start: startByte})
	}
	return result, true
}

func kqlRuneSpanToBytes(text string, start, end int, budget *parseBudget) (int, int) {
	if start < 0 || end < start {
		return -1, -1
	}
	byteStart, byteEnd, runeIndex := -1, -1, 0
	for byteIndex := range text {
		budget.step()
		if runeIndex == start {
			byteStart = byteIndex
		}
		if runeIndex == end {
			byteEnd = byteIndex
			break
		}
		runeIndex++
	}
	if byteEnd < 0 && end == runeIndex {
		byteEnd = len(text)
	}
	return byteStart, byteEnd
}

func (s *sourcePatternScan) selector(text string, offset int) {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	offset += len(text) - len(trimmed)
	text = trimmed
	if text == "" {
		return
	}
	s.budget.reserveWork(len(text))
	if end, alias := s.aliasSelector(text, offset); alias {
		s.add(text[:end], offset, false)
		if s.aliasSpans == nil {
			s.aliasSpans = make(map[kqlByteSpan]bool)
		}
		s.aliasSpans[kqlByteSpan{Start: offset, End: offset + end}] = true
		return
	}
	if s.collectExact {
		defer s.exactSelector(text, offset)
	}
	if end, ok := dottedQuotedSource(text, s.budget); ok {
		s.add(text[:end], offset, false)
		return
	}
	if end, ok := indexedSource(text, s.budget); ok {
		s.add(text[:end], offset, false)
		return
	}
	// Suppress only an authenticated constructor occurrence, never an authored
	// table whose name happens to equal a normalized surrogate.
	for _, command := range []string{"datatable", "externaldata"} {
		if !strings.HasPrefix(text, command) {
			continue
		}
		at, ok := letHeaderTrivia(text, len(command), s.budget)
		if ok && at < len(text) && text[at] == '(' {
			// Logical-line fallback may end after the schema or the WITH
			// keyword. Its source offset still names the complete authored
			// occurrence; discover the span there instead of admitting or
			// rejecting a truncated fragment. Delimiters bound the constructor
			// before any enclosing statement, branch or following pipeline.
			authored := s.original[offset:]
			close := findKQLMatchingParen(authored, at, s.budget)
			if close >= 0 {
				var end int
				reused := false
				if s.constructorProofs != nil && command == "datatable" {
					start := membershipSkipTrivia(authored, close+1, s.budget)
					if absolute, ok := s.constructorProofs.end(offset, offset+at, offset+close, offset+start, false); ok {
						end = absolute - offset
						reused = true
					}
				}
				if !reused {
					_, _, end = membershipConstructorEnd(authored, close+1, command == "externaldata", s.budget)
				}
				s.add(authored[:end], offset, false)
			}
			return
		}
	}
	cursor := 0
	qualifierPattern := false
	for {
		open := strings.IndexByte(text[cursor:], '(')
		if open < 0 {
			break
		}
		open += cursor
		name := strings.TrimSpace(text[cursor:open])
		if cursor == 0 && name == "table" {
			close := findMatchingParen(text, open)
			if close < 0 {
				return
			}
			_, tail, ok := identityLiteral(text[open+1:close], s.budget)
			if ok && strings.TrimSpace(tail) == "" && sourceSelectorBoundary(text, close+1) {
				s.add(text[:close+1], offset, false)
			}
			return
		}
		if name != "cluster" && name != "database" && name != "workspace" && name != "app" {
			break
		}
		close := findMatchingParen(text, open)
		if close < 0 {
			return
		}
		next, ok := letHeaderTrivia(text, close+1, s.budget)
		if !ok || next >= len(text) || text[next] != '.' {
			return
		}
		if name == "database" {
			value, tail, valid := identityLiteral(text[open+1:close], s.budget)
			if !valid || strings.TrimSpace(tail) != "" {
				return
			}
			qualifierPattern = qualifierPattern || strings.Contains(value, "*")
		}
		cursor, ok = letHeaderTrivia(text, next+1, s.budget)
		if !ok {
			return
		}
	}
	rest := text[cursor:]
	if strings.HasPrefix(rest, "[") {
		end, _, ok := columnNameSpan(rest, 0, s.budget)
		if !ok {
			return
		}
		if _, valid := decodedColumnName(rest[:end], s.budget); !valid || !sourceSelectorBoundary(rest, end) {
			return
		}
		// Exact quoted names remain in the authored inventory. Mask their
		// mapped normalized copies, which may be property-access surrogates.
		s.add(text[:cursor+end], offset, qualifierPattern)
		return
	}
	end := 0
	for end < len(rest) && (rest[end] == '*' || isIdentChar(rest[end])) {
		end++
	}
	if end == 0 || !sourceSelectorBoundary(rest, end) {
		return
	}
	if !qualifierPattern && !strings.Contains(rest[:end], "*") {
		return
	}
	s.add(text[:cursor+end], offset, true)
}

func sourceSelectorBoundary(text string, at int) bool {
	return at == len(text) || strings.ContainsRune(" \t\r\n|,;)", rune(text[at]))
}

func (s *sourcePatternScan) add(selector string, offset int, pattern bool) {
	span := kqlByteSpan{Start: offset, End: offset + len(selector)}
	if s.seen[span] {
		return
	}
	authored := s.original[span.Start:span.End]
	s.budget.reserveMetadataStrings(5, authored)
	s.seen[span] = true
	s.spans = append(s.spans, span)
	if pattern {
		s.patternSpans[span] = true
		if !s.patternSeen[authored] {
			s.patternSeen[authored] = true
			s.patterns = append(s.patterns, authored)
		}
	}
}

func (s *sourcePatternScan) exactQuery() string {
	if len(s.spans) == 0 {
		return s.text
	}
	sort.Slice(s.spans, func(i, j int) bool { s.budget.step(); return s.spans[i].Start < s.spans[j].Start })
	s.budget.reserveWork(len(s.text))
	var out strings.Builder
	cursor := 0
	for _, span := range s.spans {
		s.budget.step()
		if (!s.patternSpans[span] && !s.aliasSpans[span]) || span.Start < cursor {
			continue
		}
		out.WriteString(s.text[cursor:span.Start])
		out.WriteString(" AllTables ")
		cursor = span.End
	}
	out.WriteString(s.text[cursor:])
	return out.String()
}

func hasSourceOperatorPrefix(text, keyword string) bool {
	if !strings.HasPrefix(text, keyword) || len(text) == len(keyword) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(text[len(keyword):])
	return unicode.IsSpace(next)
}

// Use the existing normalization source map to mask only selector-owned text.
// Exact copied pieces preserve unrelated occurrences even when their spelling
// equals a wildcard-stripped table. Synthetic overlapping pieces are withheld
// conservatively; they cannot establish independent authored table identity.
func (s *sourcePatternScan) normalizedQuery(text string, mapped *kqlMappedSource, constructorSpans ...kqlByteSpan) string {
	if len(s.spans) == 0 && len(s.wrappers) == 0 && len(constructorSpans) == 0 {
		return text
	}
	if mapped == nil || mapped.Original != s.original || mapped.Text != text {
		return ""
	}
	s.budget.reserveMetadata(len(s.spans)+len(s.wrappers), 0)
	spans := make([]kqlByteSpan, len(s.spans), len(s.spans)+len(s.wrappers))
	copy(spans, s.spans)
	for _, wrapper := range s.wrappers {
		s.budget.step()
		spans = append(spans, wrapper.call)
	}
	spans = mergeSourceSpans(spans, s.budget)
	s.budget.reserveWork(len(text))
	s.budget.reserveMetadata(1, len(text))
	masked := make([]bool, len(text))
	// These spans already address the same extractor's normalized byte space;
	// retain the identity/reachability guard above before consuming them.
	for _, span := range constructorSpans {
		s.budget.step()
		checkedKQLSpan(span, text)
		s.budget.reserveWork(span.End - span.Start)
		for i := span.Start; i < span.End; i++ {
			masked[i] = true
		}
	}
	at := 0
	for _, piece := range mapped.Pieces {
		s.budget.step()
		end := at + len(piece.Text)
		for i := sort.Search(len(spans), func(i int) bool { s.budget.step(); return spans[i].End > piece.Origin.Start }); i < len(spans) && spans[i].Start < piece.Origin.End; i++ {
			s.budget.step()
			lo, hi := at, end
			if piece.Exact && len(piece.Text) == piece.Origin.End-piece.Origin.Start {
				lo = at + max(spans[i].Start, piece.Origin.Start) - piece.Origin.Start
				hi = at + min(spans[i].End, piece.Origin.End) - piece.Origin.Start
			}
			s.budget.reserveWork(hi - lo)
			for j := lo; j < hi; j++ {
				masked[j] = true
			}
		}
		at = end
	}
	if at != len(text) {
		sourceAbort("source inventory mapping mismatch")
	}
	var out strings.Builder
	for i := 0; i < len(text); {
		if !masked[i] {
			out.WriteByte(text[i])
			i++
			continue
		}
		out.WriteString(" AllTables ")
		for i < len(text) && masked[i] {
			i++
		}
	}
	return out.String()
}

// Inspect the already-budgeted raw tokens rather than rescanning large literal
// IOC lists. Only union can introduce wildcard tables/databases. table() and
// qualified bracket names need protection without wildcards as well. String
// predicates are not source roles.
func sourceSelectorsPossible(tokens []antlr.Token, budget *parseBudget) bool {
	union, star, database, qualifier, bracket, call := false, false, false, false, false, false
	var previous antlr.Token
	parenDepth, membershipDepth := 0, 0
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if kind == KQLLexerLPAREN {
			parenDepth++
			if previous != nil {
				switch previous.GetTokenType() {
				case KQLLexerIN, KQLLexerNOT_IN, KQLLexerIN_CS, KQLLexerNOT_IN_CS, KQLLexerHAS_ANY, KQLLexerHAS_ALL:
					if membershipDepth == 0 {
						membershipDepth = parenDepth
					}
				}
			}
		}
		if kind == KQLLexerRPAREN {
			if parenDepth == membershipDepth {
				membershipDepth = 0
			}
			if parenDepth > 0 {
				parenDepth--
			}
		}
		if kind == KQLLexerPIPE && membershipDepth > 0 {
			return true
		}
		if (kind == KQLLexerQUOTED_IDENTIFIER || kind == KQLLexerLBRACKET) && previous != nil {
			switch previous.GetTokenType() {
			case KQLLexerDOT, KQLLexerQUOTED_IDENTIFIER, KQLLexerRBRACKET, KQLLexerRPAREN:
				return true
			default:
				if isSimpleIdentifier(previous.GetText()) {
					return true
				}
			}
		}
		if kind == KQLLexerLPAREN && previous != nil && isSimpleIdentifier(previous.GetText()) {
			if membershipDepth > 0 {
				switch previous.GetText() {
				case "database", "cluster", "workspace", "app":
					return true
				}
			}
			call = true
		}
		previous = token
		switch kind {
		case KQLLexerTOSCALAR, KQLLexerMATERIALIZE, KQLLexerDATATABLE:
			return true
		case KQLLexerUNION:
			union = true
		case KQLLexerSTAR:
			star = true
		case KQLLexerQUOTED_IDENTIFIER, KQLLexerLBRACKET:
			bracket = true
		case KQLLexerIDENTIFIER:
			switch token.GetText() {
			case "table":
				return true
			case "database":
				database = true
				qualifier = true
			case "cluster", "workspace", "app":
				qualifier = true
			}
		}
	}
	return union && (star || database || call) || qualifier && bracket
}

type sourceInventoryContext struct {
	mapped              *kqlMappedSource
	constructorSpans    []kqlByteSpan
	tokens              []antlr.Token
	selectedTokens      []antlr.Token
	selectors           *sourcePatternScan
	scalarFunctionDecls map[int]scalarSubquerySelection
}

// isKQLSetStatement recognizes the statement form in KQLParser.g4. Source
// inventory also scans text without relying on the top-level parse tree, so
// `set option=value` must be filtered before its SET token can look like a
// table selector. A lone `set` is left to ordinary selector handling.
func isKQLSetStatement(text string, budget *parseBudget) bool {
	if budget == nil {
		var cancel context.CancelFunc
		budget, cancel = newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
	}
	start := skipKQLSourceTrivia(text, 0, len(text), budget)
	if len(text)-start < 3 || !strings.EqualFold(text[start:start+3], "set") {
		return false
	}
	if end := start + 3; end < len(text) && isKQLIdentifierRune(rune(text[end])) {
		return false
	}
	// Reuse the grammar's identifier rule so keyword and numeric option names
	// stay in sync with KQLParser.g4. Normalize only the statement keyword;
	// Kusto keywords are case-insensitive, while the lexer keeps authored case.
	normalized := text[:start] + "set" + text[start+3:]
	stream := preflight(normalized, budget, false, nil)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	errors := &errorListener{budget: budget}
	parser.AddErrorListener(errors)
	statement := parser.SetStatement()
	return len(errors.errors) == 0 && statement != nil && parser.GetTokenStream().LA(1) == antlr.TokenEOF
}

// The span comes from authenticated normalized-to-authored occurrence mapping,
// never a search by surrogate spelling. Selector spans are sorted and disjoint.
func (s *sourcePatternScan) fullSourceSelector(origin kqlByteSpan, fallback string) string {
	at := sort.Search(len(s.spans), func(i int) bool { s.budget.step(); return s.spans[i].End > origin.Start })
	if at < len(s.spans) {
		span := s.spans[at]
		if span.Start <= origin.Start && origin.End <= span.End {
			source := s.original[span.Start:span.End]
			// Union normalization may remove member-call arguments. Restore
			// the complete authenticated opaque source before binding lineage.
			// An inner pipeline has its own source boundary and must retain it.
			if s.patternSpans[span] {
				return source
			}
			if origin.Start == span.Start {
				if _, _, call := unqualifiedSourceCall(source, s.budget); call {
					return source
				}
				if _, opaque := indexedSource(source, s.budget); opaque {
					return source
				}
			}
		}
	}
	return fallback
}

// unqualifiedSourceCall recognizes a complete authored call at a source
// boundary. It identifies syntax only; function names do not prove tables.
func unqualifiedSourceCall(text string, budget *parseBudget) (int, string, bool) {
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok || at >= len(text) || !isIdentStart(text[at]) {
		return 0, "", false
	}
	start := at
	for at < len(text) && isIdentChar(text[at]) {
		budget.step()
		at++
	}
	name := text[start:at]
	switch name {
	case "materialize", "toscalar", "datatable", "externaldata":
		return 0, "", false
	}
	at, ok = letHeaderTrivia(text, at, budget)
	if !ok || at >= len(text) || text[at] != '(' {
		return 0, "", false
	}
	close := findKQLMatchingParen(text, at, budget)
	if close < 0 {
		return 0, "", false
	}
	tail, ok := letHeaderTrivia(text, close+1, budget)
	if !ok || tail < len(text) && !strings.ContainsRune("|,;)", rune(text[tail])) {
		return 0, "", false
	}
	return close + 1, name, true
}
