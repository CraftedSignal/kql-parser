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
	if len(s.wrappers) == 0 && len(s.aliases) == 0 {
		return nil
	}
	s.collectExact = true
	s.letNames = letNames
	s.query(s.text, 0, 0)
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
		authored := s.original[span.Start:span.End]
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
