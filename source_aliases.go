package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type sourceAliasBinding struct {
	name       string
	start, end int
}

// inheritedSourceAliases clips bindings already visible at the child boundary
// into that child's authored coordinate space. Later bindings are rescanned in
// the child; expired function-local bindings cannot escape their body.
func inheritedSourceAliases(bindings []sourceAliasBinding, span kqlByteSpan, budget *parseBudget) []sourceAliasBinding {
	var inherited []sourceAliasBinding
	for _, binding := range bindings {
		budget.step()
		if binding.start <= span.Start && binding.end > span.Start {
			budget.reserveMetadataStrings(1, binding.name)
			inherited = append(inherited, sourceAliasBinding{name: binding.name, start: 0, end: min(binding.end, span.End) - span.Start})
		}
	}
	return inherited
}

// Kusto's as names become visible in token order, including across nested
// tabular parentheses and subsequent statements. Function bodies (braces)
// isolate their declarations. These are inventory bindings, not schema proof.
func sourceAliasBindings(query string, tokens []antlr.Token, budget *parseBudget) []sourceAliasBinding {
	var bindings []sourceAliasBinding
	var scopes [][]int
	var positions []int
	previous := -1
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLBRACE:
			budget.reserveMetadata(1, 0)
			scopes = append(scopes, nil)
		case KQLLexerRBRACE:
			if len(scopes) > 0 {
				if positions == nil {
					positions = newKQLRuneByteIndex(query, budget)
				}
				for _, index := range scopes[len(scopes)-1] {
					budget.step()
					bindings[index].end = positions[token.GetStart()]
				}
				scopes = scopes[:len(scopes)-1]
			}
		case KQLLexerAS:
			if previous < 0 || tokens[previous].GetTokenType() != KQLLexerPIPE {
				break
			}
			if positions == nil {
				positions = newKQLRuneByteIndex(query, budget)
			}
			start, valid := sourceAliasNameStart(tokens, i+1, budget)
			if !valid {
				break
			}
			end := start
			for end < len(tokens) {
				budget.step()
				t := tokens[end]
				if t.GetChannel() == antlr.TokenDefaultChannel {
					switch t.GetTokenType() {
					case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerRPAREN, KQLLexerRBRACE, antlr.TokenEOF:
						goto aliasEnd
					}
				}
				end++
			}
		aliasEnd:
			if end >= len(tokens) {
				break
			}
			lo, hi := tokens[start].GetStart(), tokens[end].GetStart()
			if lo < 0 || hi < lo || hi >= len(positions) {
				break
			}
			budget.reserveWork(positions[hi] - positions[lo])
			text := strings.TrimSpace(stripKQLComments(query[positions[lo]:positions[hi]]))

			name := text
			if strings.HasPrefix(name, "[") {
				decoded, ok := decodedColumnName(name, budget)
				if !ok {
					break
				}
				name = decoded
			} else if !isSimpleIdentifier(name) {
				break
			}
			budget.reserveMetadataStrings(1, name)
			bindings = append(bindings, sourceAliasBinding{name: name, start: positions[hi], end: len(query)})
			i = end - 1
			if len(scopes) > 0 {
				budget.reserveMetadata(1, 0)
				scopes[len(scopes)-1] = append(scopes[len(scopes)-1], len(bindings)-1)
			}
		}
		previous = i
	}
	return bindings
}

// sourceAliasNameStart authenticates the optional hint before choosing the
// alias span. The lexer keeps the typed bool hint and its payload opaque.
func sourceAliasNameStart(tokens []antlr.Token, start int, budget *parseBudget) (int, bool) {
	next := func(at int) int {
		for at < len(tokens) && tokens[at].GetChannel() != antlr.TokenDefaultChannel {
			budget.step()
			at++
		}
		return at
	}
	at := next(start)
	if at >= len(tokens) {
		return 0, false
	}
	if tokens[at].GetTokenType() == KQLLexerMATERIALIZED_BOOL_HINT {
		return next(at + 1), true
	}
	if tokens[at].GetTokenType() != KQLLexerHINT_DOT {
		return at, true
	}
	option := next(at + 1)
	if option >= len(tokens) || tokens[option].GetText() != "materialized" {
		return 0, false
	}
	assign := next(option + 1)
	if assign >= len(tokens) || tokens[assign].GetTokenType() != KQLLexerASSIGN {
		return 0, false
	}
	value := next(assign + 1)
	if value >= len(tokens) {
		return 0, false
	}
	switch tokens[value].GetTokenType() {
	case KQLLexerTRUE, KQLLexerFALSE:
		return next(value + 1), true
	}
	return 0, false
}

// Only unqualified source names reference aliases. database(...).U and
// table("U") explicitly select physical entities even when U is bound locally.
func (s *sourcePatternScan) aliasSelector(text string, offset int) (int, bool) {
	if len(s.aliases) == 0 {
		return 0, false
	}
	end := 0
	name := ""
	if strings.HasPrefix(text, "[") {
		var ok bool
		end, _, ok = columnNameSpan(text, 0, s.budget)
		if !ok {
			return 0, false
		}
		name, ok = decodedColumnName(text[:end], s.budget)
		if !ok {
			return 0, false
		}
	} else {
		for end < len(text) && isIdentChar(text[end]) {
			s.budget.step()
			end++
		}
		name = text[:end]
	}
	if name == "" || !sourceSelectorBoundary(text, end) {
		return 0, false
	}
	for _, binding := range s.aliases {
		s.budget.step()
		if binding.name == name && offset >= binding.start && offset < binding.end {
			return end, true
		}
	}
	return 0, false
}

// materializedBoolHintEnd mirrors MATERIALIZED_BOOL_HINT for authored-source
// scanners. Its payload is opaque through the first ')' and cannot span lines.
func materializedBoolHintEnd(text string, at, end int, budget *parseBudget) (int, bool) {
	const prefix = "hint.materialized"
	if at < 0 || at >= end || !strings.HasPrefix(text[at:end], prefix) || at > 0 && (isIdentChar(text[at-1]) || text[at-1] == '.') {
		return at, false
	}
	i, ok := letHeaderTrivia(text[:end], at+len(prefix), budget)
	if !ok || i >= end || text[i] != '=' {
		return at, false
	}
	i, ok = letHeaderTrivia(text[:end], i+1, budget)
	if !ok || !strings.HasPrefix(text[i:end], "bool(") {
		return at, false
	}
	for i += len("bool("); i < end; i++ {
		budget.step()
		switch text[i] {
		case ')':
			return i + 1, true
		case '\r', '\n':
			return at, false
		}
	}
	return at, false
}
