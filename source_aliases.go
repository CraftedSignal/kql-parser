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
// tabular parentheses and subsequent statements. Function and partition bodies
// isolate their declarations. Implicit operator bodies export only in contexts
// established by the pinned Microsoft binding oracle. These are inventory
// bindings, not schema proof.
func sourceAliasBindings(query string, tokens []antlr.Token, budget *parseBudget) []sourceAliasBinding {
	var bindings []sourceAliasBinding
	scopeEnds := sourceAliasScopeEnds(query, tokens, budget)
	var positions []int
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if token.GetTokenType() == KQLLexerAS {
			scopeEnd, operator := scopeEnds[i]
			if !operator {
				continue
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
			bindings = append(bindings, sourceAliasBinding{name: name, start: positions[hi], end: scopeEnd})
			i = end - 1
		}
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

// sourceAliasScopeEnds is a bounded structural pass over authored tokens. The
// normalized parser cannot supply these contexts: normalization replaces mv-apply
// and partition bodies with opaque stages before building its parse tree.
// Each delimiter frame tracks its current pipeline operator, so scalar function
// parentheses cannot masquerade as an implicit tabular operator body. Ordinary
// query parentheses export bindings; partition and function bodies contain them.
func sourceAliasScopeEnds(query string, tokens []antlr.Token, budget *parseBudget) map[int]int {
	type frame struct {
		close, operator          int
		head, implicit, isolated bool
		on, by, with             bool
		aliases                  []int
	}
	frames := []frame{{head: true, isolated: true}}
	ends := make(map[int]int)
	var positions []int
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := token.GetTokenType()
		current := &frames[len(frames)-1]
		if typ == KQLLexerRPAREN || typ == KQLLexerRBRACE || typ == KQLLexerRBRACKET {
			if len(frames) > 1 && current.close == typ {
				if current.isolated && len(current.aliases) > 0 {
					if positions == nil {
						positions = newKQLRuneByteIndex(query, budget)
					}
					for _, alias := range current.aliases {
						budget.step()
						ends[alias] = positions[token.GetStart()]
					}
				}
				frames = frames[:len(frames)-1]
			}
			continue
		}
		if typ == KQLLexerLPAREN || typ == KQLLexerLBRACE || typ == KQLLexerLBRACKET {
			implicit := current.operator == KQLLexerMV_APPLY && current.on || current.operator == KQLLexerFORK || current.operator == KQLLexerFACET && current.with || current.implicit && current.head
			partition := typ == KQLLexerLPAREN && current.operator == KQLLexerPARTITION && current.by
			close := KQLLexerRPAREN
			if typ == KQLLexerLBRACE {
				close = KQLLexerRBRACE
			}
			if typ == KQLLexerLBRACKET {
				close = KQLLexerRBRACKET
			}
			if typ != KQLLexerLPAREN {
				implicit = false
			}
			current.head = false
			if implicit || partition {
				current.on = false
				current.by = false
				current.with = false
			}
			budget.reserveMetadata(1, 0)
			frames = append(frames, frame{close: close, head: true, implicit: implicit || partition, isolated: typ == KQLLexerLBRACE || partition})
			continue
		}
		if typ == KQLLexerPIPE || typ == KQLLexerSEMICOLON {
			current.head = true
			current.operator = 0
			current.on = false
			current.by = false
			current.with = false
			// A pipe authenticates the next token as an operator; a statement
			// boundary starts a source instead.
			current.implicit = typ == KQLLexerPIPE
			continue
		}
		if current.head {
			if typ == KQLLexerAS && current.implicit {
				budget.reserveMetadata(1, 0)
				ends[i] = len(query)
				for j := len(frames) - 1; j >= 0; j-- {
					budget.step()
					if frames[j].isolated {
						budget.reserveMetadata(1, 0)
						frames[j].aliases = append(frames[j].aliases, i)
						break
					}
				}
			}
			current.operator = typ
			current.head = false
		} else {
			if current.operator == KQLLexerMV_APPLY && typ == KQLLexerON {
				current.on = true
			}
			if current.operator == KQLLexerPARTITION && typ == KQLLexerBY {
				current.by = true
			}
			if current.operator == KQLLexerFACET && typ == KQLLexerWITH {
				current.with = true
			}
		}
	}
	return ends
}
