package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type sourceAliasBinding struct {
	name       string
	start, end int
}

// Kusto's as names become visible in token order, including across nested
// tabular parentheses and subsequent statements. Function bodies (braces)
// isolate their declarations. These are inventory bindings, not schema proof.
func sourceAliasBindings(query string, tokens []antlr.Token, budget *parseBudget) []sourceAliasBinding {
	var bindings []sourceAliasBinding
	var scopes [][]int
	var positions []int
	previous := -1
	for i, token := range tokens {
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
			end := i + 1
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
			if positions == nil {
				positions = newKQLRuneByteIndex(query, budget)
			}
			lo, hi := token.GetStop()+1, tokens[end].GetStart()
			if lo < 0 || hi < lo || hi >= len(positions) {
				break
			}
			budget.reserveWork(positions[hi] - positions[lo])
			text := strings.TrimSpace(stripKQLComments(query[positions[lo]:positions[hi]]))
			if strings.HasPrefix(text, "hint.") {
				// Use the original lexer tokens so boolean spellings and identifier
				// boundaries stay identical to the shared language lexer.
				var hint [4]antlr.Token
				n := 0
				for j := i + 1; j < end && n < len(hint); j++ {
					budget.step()
					if tokens[j].GetChannel() == antlr.TokenDefaultChannel {
						hint[n] = tokens[j]
						n++
					}
				}
				if n != len(hint) || hint[0].GetTokenType() != KQLLexerHINT_DOT ||
					hint[1].GetText() != "materialized" || hint[2].GetTokenType() != KQLLexerASSIGN ||
					(hint[3].GetTokenType() != KQLLexerTRUE && hint[3].GetTokenType() != KQLLexerFALSE) {
					break
				}
				aliasStart := positions[hint[3].GetStop()+1]
				budget.reserveWork(positions[hi] - aliasStart)
				text = strings.TrimSpace(stripKQLComments(query[aliasStart:positions[hi]]))
			}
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
			if len(scopes) > 0 {
				budget.reserveMetadata(1, 0)
				scopes[len(scopes)-1] = append(scopes[len(scopes)-1], len(bindings)-1)
			}
		}
		previous = i
	}
	return bindings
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
