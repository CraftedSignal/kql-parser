package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type sourceWrapper struct {
	call, body kqlByteSpan
	depth      int
	tabular    bool
}
type sourceOccurrence struct {
	name string
	at   int
}

// Wrapper recognition uses authored lexer roles, excluding quoted identifiers,
// comments and string contents. Each parenthesis/token is visited once.
func sourceWrappers(query string, tokens []antlr.Token, budget *parseBudget) []sourceWrapper {
	var positions []int
	var stack []int
	var wrappers []sourceWrapper
	braces := 0
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLBRACE:
			braces++
		case KQLLexerRBRACE:
			if braces > 0 {
				braces--
			}
		case KQLLexerLPAREN:
			budget.reserveMetadata(1, 0)
			stack = append(stack, i)
		case KQLLexerRPAREN:
			if len(stack) == 0 {
				continue
			}
			open := stack[len(stack)-1]
			depth := len(stack)
			stack = stack[:len(stack)-1]
			previous := open - 1
			for previous >= 0 && tokens[previous].GetChannel() != antlr.TokenDefaultChannel {
				budget.step()
				previous--
			}
			if previous < 0 {
				continue
			}
			kind := tokens[previous].GetTokenType()
			membership := kind == KQLLexerIN || kind == KQLLexerNOT_IN || kind == KQLLexerIN_CS || kind == KQLLexerNOT_IN_CS || kind == KQLLexerHAS_ANY || kind == KQLLexerHAS_ALL
			if braces > 0 || (!membership && kind != KQLLexerMATERIALIZE && kind != KQLLexerTOSCALAR) {
				continue
			}
			before := previous - 1
			for before >= 0 && tokens[before].GetChannel() != antlr.TokenDefaultChannel {
				budget.step()
				before--
			}
			if before >= 0 && (tokens[before].GetTokenType() == KQLLexerDOT || tokens[before].GetTokenType() == KQLLexerQUESTIONDOT) {
				continue
			}
			if depth > 64 {
				budget.reject("source inventory nesting")
			}
			if positions == nil {
				positions = newKQLRuneByteIndex(query, budget)
			}
			start, end := tokens[previous].GetStart(), token.GetStop()+1
			lo, hi := tokens[open].GetStop()+1, token.GetStart()
			if start < 0 || end >= len(positions) || lo < 0 || hi < lo || hi >= len(positions) {
				sourceAbort("wrapper source span unavailable")
			}
			body := kqlByteSpan{Start: positions[lo], End: positions[hi]}
			if membership {
				// Charge scans and bound split storage before allocating it.
				budget.reserveWork(3 * (body.End - body.Start))
				partCapacity := 1
				for _, inner := range tokens[open+1 : i] {
					budget.step()
					if inner.GetTokenType() == KQLLexerCOMMA && inner.GetChannel() == antlr.TokenDefaultChannel {
						partCapacity++
					}
				}
				budget.reserveMetadata(partCapacity, 0)
				masked := stripKQLComments(query[body.Start:body.End])
				// A query-start operator owns its commas (notably union).
				// Otherwise commas delimit membership list operands.
				parts := splitCommaList(masked)
				unwrapped := stripOuterParens(strings.TrimSpace(masked))
				if hasSourceOperatorPrefix(unwrapped, "union") {
					parts = []string{masked}
				}
				cursor := 0
				for _, part := range parts {
					budget.reserveWork(len(part))
					at := strings.Index(masked[cursor:], part) + cursor
					cursor = at + len(part)
					if !provenTabularSource(part, budget) {
						continue
					}
					budget.reserveMetadata(1, 0)
					span := kqlByteSpan{Start: body.Start + at, End: body.Start + at + len(part)}
					wrappers = append(wrappers, sourceWrapper{call: span, body: span, depth: depth, tabular: true})
				}
				continue
			}
			tabular := kind == KQLLexerMATERIALIZE || provenTabularSource(query[body.Start:body.End], budget)
			budget.reserveMetadata(1, 0)
			wrappers = append(wrappers, sourceWrapper{call: kqlByteSpan{Start: positions[start], End: positions[end]}, body: body, depth: depth, tabular: tabular})
		}
	}
	sort.Slice(wrappers, func(i, j int) bool { budget.step(); return wrappers[i].call.Start < wrappers[j].call.Start })
	return wrappers
}

func simpleFunctionBodySource(tokens []antlr.Token, close, bodyClose int) bool {
	start := close + 2
	if bodyClose == close+1 && start < len(tokens) && tokens[start].GetTokenType() == KQLLexerCLIENT_PARAMETER {
		return false
	}
	return start >= 0 && bodyClose == start+1 && start < len(tokens) && isKQLNameToken(tokens[start])
}

func functionHasFormal(tokens []antlr.Token, open, close int, name string, budget *parseBudget) bool {
	depth, parameterExpected := 0, true
	for i := open + 1; i < close; i++ {
		budget.step()
		typeOf := tokens[i].GetTokenType()
		if typeOf == KQLLexerLPAREN || typeOf == KQLLexerLBRACKET || typeOf == KQLLexerLBRACE {
			depth++
		}
		if typeOf == KQLLexerRPAREN || typeOf == KQLLexerRBRACKET || typeOf == KQLLexerRBRACE {
			depth--
		}
		if depth == 0 && typeOf == KQLLexerCOMMA {
			parameterExpected = true
			continue
		}
		if parameterExpected && depth == 0 && isKQLNameToken(tokens[i]) {
			if tabularBindingName(tokens[i].GetText(), budget) == name {
				return true
			}
			parameterExpected = false
		}
	}
	return false
}

// appendSelectedFunctionWrappers adds toscalar and membership wrappers from
// reachable scalar-function bodies. The ordinary scan intentionally ignores
// function bodies; reachability supplies the declaration identities that may
// contribute authored tabular dependencies.
type authoredPositionMap struct {
	ends       []int
	cumulative []int
	trimmed    int
}

func newAuthoredPositionMap(removed []kqlByteSpan, trimmed int, budget *parseBudget) authoredPositionMap {
	positionMap := authoredPositionMap{ends: make([]int, len(removed)), cumulative: make([]int, len(removed)), trimmed: trimmed}
	removedBytes := 0
	for i, span := range removed {
		budget.step()
		removedBytes += span.End - span.Start
		positionMap.ends[i] = span.End
		positionMap.cumulative[i] = removedBytes
	}
	return positionMap
}

func (m authoredPositionMap) mapOffset(offset int, budget *parseBudget) int {
	i := sort.Search(len(m.ends), func(i int) bool { budget.step(); return m.ends[i] > offset })
	removed := 0
	if i > 0 {
		removed = m.cumulative[i-1]
	}
	return offset - removed - m.trimmed
}

func functionFormalNames(tokens []antlr.Token, open, close int, budget *parseBudget) map[string]bool {
	names := make(map[string]bool)
	depth, parameterExpected := 0, true
	for i := open + 1; i < close; i++ {
		budget.step()
		typeOf := tokens[i].GetTokenType()
		if typeOf == KQLLexerLPAREN || typeOf == KQLLexerLBRACKET || typeOf == KQLLexerLBRACE {
			depth++
		}
		if typeOf == KQLLexerRPAREN || typeOf == KQLLexerRBRACKET || typeOf == KQLLexerRBRACE {
			depth--
		}
		if depth == 0 && typeOf == KQLLexerCOMMA {
			parameterExpected = true
			continue
		}
		if parameterExpected && depth == 0 && isKQLNameToken(tokens[i]) {
			names[tabularBindingName(tokens[i].GetText(), budget)] = true
			parameterExpected = false
		}
	}
	return names
}

func appendSelectedFunctionWrappers(scan *sourcePatternScan, query string, tokens []antlr.Token, selected map[int]scalarSubquerySelection, positionMap authoredPositionMap, letNames map[string]bool, budget *parseBudget) {
	if scan == nil || len(selected) == 0 {
		return
	}
	// Token offsets are runes; construct their authored byte map once for all
	// selected bindings. Rebuilding this query-sized index per binding made a
	// long reachable helper chain consume quadratic work.
	byteIndex := newKQLRuneByteIndex(query, budget)
	for i := 0; i+3 < len(tokens); i++ {
		budget.step()
		selection, isSelected := selected[tokens[i+1].GetTokenIndex()]
		if tokens[i].GetTokenType() != KQLLexerLET || tokens[i+2].GetTokenType() != KQLLexerASSIGN || !isSelected {
			continue
		}
		end := findLetRHSBoundary(tokens, i+3, budget)
		if end < i+3 {
			continue
		}
		sourceStart, sourceEnd := i+3, end
		open, close, bodyClose, function := tabularFunctionShape(tokens[i+3:end], budget)
		if function {
			if bodyClose <= close+2 {
				// The lexer may compact a whitespace-free `{Name}` body into a
				// client-parameter token. Preserve its authored interior as a source.
				if bodyClose != close+1 || tokens[i+3+bodyClose].GetTokenType() != KQLLexerCLIENT_PARAMETER || !strings.HasPrefix(tokens[i+3+bodyClose].GetText(), "{") || !strings.HasSuffix(tokens[i+3+bodyClose].GetText(), "}") {
					continue
				}
				sourceStart = i + 3 + bodyClose
				sourceEnd = sourceStart + 1
			} else {
				sourceStart = i + 3 + close + 2
				sourceEnd = i + 3 + bodyClose
			}
		}
		if sourceStart < i || sourceEnd > end || sourceStart >= sourceEnd {
			continue
		}
		startRune := tokens[sourceStart].GetStart()
		endRune := tokens[sourceEnd-1].GetStop() + 1
		if startRune < 0 || endRune < startRune || endRune >= len(byteIndex) {
			sourceAbort("reachable function source span unavailable")
		}
		base := byteIndex[startRune]
		bodyText := query[base:byteIndex[endRune]]
		bracedCompact := function && bodyClose == close+1 && tokens[sourceStart].GetTokenType() == KQLLexerCLIENT_PARAMETER
		if bracedCompact {
			bodyText = strings.TrimSuffix(strings.TrimPrefix(bodyText, "{"), "}")
			base++
		}
		if function {
			// Local declarations are only scanned when the reachability walk
			// selected their own declaration identity. Mask every nested binding
			// from this function body before scanning its direct expression.
			masked := []byte(bodyText)
			for j := sourceStart; j+2 < sourceEnd; j++ {
				budget.step()
				if tokens[j].GetTokenType() != KQLLexerLET || tokens[j+2].GetTokenType() != KQLLexerASSIGN {
					continue
				}
				localEnd := findLetRHSBoundary(tokens[:sourceEnd], j+3, budget)
				if localEnd <= j+3 {
					continue
				}
				loRune, hiRune := tokens[j].GetStart(), tokens[localEnd-1].GetStop()+1
				if loRune < startRune || hiRune < loRune || hiRune > endRune {
					continue
				}
				lo, hi := byteIndex[loRune]-base, byteIndex[hiRune]-base
				for at := lo; at < hi; at++ {
					budget.step()
					if masked[at] != '\n' && masked[at] != '\r' {
						masked[at] = ' '
					}
				}
				j = localEnd - 1
			}
			bodyText = string(masked)
		}
		bodyScan := authoredDataSourcePatterns(bodyText, budget)
		bodyScan.query(bodyText, 0, 0)
		bodyScan.wrappersOnly = true
		bodyLets := extractLetNames(bodyText, budget)
		for name := range functionFormalNames(tokens[i+3:end], open, close, budget) {
			budget.step()
			bodyLets[name] = true
		}
		for name := range letNames {
			budget.step()
			bodyLets[name] = true
		}
		bodyScan.wrapperExactSources(bodyLets)
		mappedBase := positionMap.mapOffset(base, budget)
		budget.reserveWork(len(bodyScan.exact))
		budget.reserveMetadata(len(bodyScan.exact), 0)
		for _, occurrence := range bodyScan.exact {
			budget.step()
			scan.exact = append(scan.exact, sourceOccurrence{name: occurrence.name, at: mappedBase + occurrence.at})
		}
		for _, pattern := range bodyScan.patterns {
			budget.step()
			if !scan.patternSeen[pattern] {
				budget.reserveMetadataStrings(1, pattern)
				scan.patternSeen[pattern] = true
				scan.patterns = append(scan.patterns, pattern)
			}
		}
		if function && selection.tabularResult && !selection.boundBareResult && (simpleFunctionBodySource(tokens[i+3:end], close, bodyClose) || bracedCompact) {
			name := strings.TrimSpace(bodyText)
			if !functionHasFormal(tokens[i+3:end], open, close, tabularBindingName(name, budget), budget) {
				scan.exact = append(scan.exact, sourceOccurrence{name: tabularBindingName(name, budget), at: mappedBase})
			}
		}
		for _, span := range bodyScan.spans {
			budget.step()
			shifted := kqlByteSpan{Start: mappedBase + span.Start, End: mappedBase + span.End}
			scan.spans = append(scan.spans, shifted)
			scan.patternSpans[shifted] = bodyScan.patternSpans[span]
			if bodyScan.patternSpans[span] {
				if scan.patternValues == nil {
					scan.patternValues = make(map[kqlByteSpan]string)
				}
				value := bodyScan.original[span.Start:span.End]
				scan.patternValues[shifted] = value
			}
		}
	}
	scan.orderPatterns()
}

// toscalar accepts scalar and tabular values. A bare unknown identifier is
// ambiguous without a server schema; declarations are inventoried independently.
func provenTabularSource(text string, budget *parseBudget) bool {
	budget.reserveWork(len(text))
	text = stripOuterParens(strings.TrimSpace(stripKQLComments(text)))
	segments := splitTopLevelPipeSegments(text)
	head := stripOuterParens(strings.TrimSpace(segments[0]))
	for _, keyword := range []string{"union", "search", "find", "range", "print", "datatable", "externaldata"} {
		if hasSourceOperatorPrefix(head, keyword) {
			return true
		}
	}
	// A pipeline establishes a tabular query role independently of its head's
	// supported selector spelling (including grouped and indexed expressions).
	// Keep source extraction responsible for those existing shapes.
	if len(segments) > 1 {
		return true
	}
	for _, name := range []string{"materialize", "table", "database", "cluster", "workspace", "app"} {
		if strings.HasPrefix(head, name) {
			at, ok := letHeaderTrivia(head, len(name), budget)
			if ok && at < len(head) && head[at] == '(' {
				return completeSourceOperand(head, budget)
			}
		}
	}
	return false
}

// Consume a whole source expression, rather than recognizing a call prefix.
// This proves a syntactic source role only; it cannot resolve server types.
func completeSourceOperand(text string, budget *parseBudget) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if end, indexed := indexedSource(text, budget); indexed {
		return strings.TrimSpace(text[end:]) == ""
	}
	at := 0
	for {
		budget.step()
		if at >= len(text) {
			return false
		}
		if text[at] == '[' {
			end, _, ok := columnNameSpan(text, at, budget)
			return ok && strings.TrimSpace(text[end:]) == ""
		}
		if !isIdentStart(text[at]) && text[at] != '*' {
			return false
		}
		for at < len(text) && (isIdentChar(text[at]) || text[at] == '*') {
			budget.step()
			at++
		}
		var ok bool
		at, ok = letHeaderTrivia(text, at, budget)
		if !ok {
			return false
		}
		if at < len(text) && text[at] == '(' {
			close := findKQLMatchingParen(text, at, budget)
			if close < 0 {
				return false
			}
			at, ok = letHeaderTrivia(text, close+1, budget)
			if !ok {
				return false
			}
		}
		if at == len(text) {
			return true
		}
		if text[at] != '.' {
			return false
		}
		at, ok = letHeaderTrivia(text, at+1, budget)
		if !ok {
			return false
		}
	}
}

func (s *sourcePatternScan) exactSelector(text string, offset int) {
	for span := range s.patternSpans {
		s.budget.step()
		if span.Start == offset {
			return
		}
	}
	name := sourcePositionDataSource(text, s.letNames, s.budget)
	if name == "" {
		return
	}
	s.budget.reserveMetadataStrings(1, name)
	s.exact = append(s.exact, sourceOccurrence{name: name, at: offset})
}

func (s *sourcePatternScan) wrapperExactSources(letNames map[string]bool) []string {
	if len(s.wrappers) == 0 && len(s.aliases) == 0 && len(s.functionBodies) == 0 && len(s.exact) == 0 {
		return nil
	}
	s.collectExact = true
	s.letNames = letNames
	// The fast path in authoredDataSourcePatterns may defer comment masking
	// until exact source collection is requested. Keep comment trivia out of
	// selector scans while preserving the original text for authored values.
	if s.text == s.original && (strings.Contains(s.text, "//") || strings.Contains(s.text, "/*")) {
		s.text = stripKQLComments(s.text)
	}
	if !s.wrappersOnly {
		s.query(s.text, 0, 0)
	}
	for _, body := range s.functionBodies {
		s.budget.step()
		if body.Start >= 0 && body.End >= body.Start && body.End <= len(s.text) {
			s.query(s.text[body.Start:body.End], body.Start, 0)
		}
	}
	for _, wrapper := range s.wrappers {
		s.budget.step()
		if wrapper.tabular {
			s.query(s.text[wrapper.body.Start:wrapper.body.End], wrapper.body.Start, wrapper.depth)
		}
	}
	s.collectExact = false
	sort.SliceStable(s.exact, func(i, j int) bool { s.budget.step(); return s.exact[i].at < s.exact[j].at })
	var sources []string
	seen := map[string]bool{}
	for _, source := range s.exact {
		s.budget.step()
		if !seen[source.name] {
			seen[source.name] = true
			s.budget.reserveMetadataStrings(1, source.name)
			sources = append(sources, source.name)
		}
	}
	return sources
}

func mergeSourceSpans(spans []kqlByteSpan, budget *parseBudget) []kqlByteSpan {
	budget.reserveMetadata(len(spans), 0)
	sort.Slice(spans, func(i, j int) bool { budget.step(); return spans[i].Start < spans[j].Start })
	var out []kqlByteSpan
	for _, span := range spans {
		budget.step()
		if len(out) > 0 && span.Start <= out[len(out)-1].End {
			out[len(out)-1].End = max(out[len(out)-1].End, span.End)
		} else {
			out = append(out, span)
		}
	}
	return out
}

func (s *sourcePatternScan) orderPatterns() {
	sort.Slice(s.spans, func(i, j int) bool { s.budget.step(); return s.spans[i].Start < s.spans[j].Start })
	s.budget.reserveMetadata(len(s.patterns), 0)
	seen := make(map[string]bool, len(s.patterns))
	s.patterns = s.patterns[:0]
	for _, span := range s.spans {
		s.budget.step()
		if !s.patternSpans[span] {
			continue
		}
		authored, ok := s.patternValues[span]
		if !ok {
			authored = s.original[span.Start:span.End]
		}
		if !seen[authored] {
			seen[authored] = true
			s.patterns = append(s.patterns, authored)
		}
	}
}

// Strip complete grouping only, retaining exact authored offsets and charging
// repeated delimiter scans. Partial prefixes remain the existing opaque input.
func unwrapSourceQuery(text string, offset, depth int, budget *parseBudget) (string, int) {
	for {
		budget.reserveWork(len(text))
		trimmed := strings.TrimSpace(text)
		offset += strings.Index(text, trimmed)
		text = trimmed
		if len(text) < 2 || text[0] != '(' {
			return text, offset
		}
		if findMatchingParen(text, 0) != len(text)-1 {
			return text, offset
		}
		depth++
		if depth > 64 {
			budget.reject("source inventory nesting")
		}
		text = text[1 : len(text)-1]
		offset++
	}
}
