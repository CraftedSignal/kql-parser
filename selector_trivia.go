package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// normalizeFilterSelectorTrivia joins a separated quoted selector to a scalar
// base only inside a where stage. Tokens establish context; literal/comment
// spelling cannot turn an operator or a standalone quoted column into a base.
// Parenthesized tabular syntax is deliberately outside this recognition subset.
func normalizeFilterSelectorTrivia(query string, p *typedProtection, budget *parseBudget, recorder *kqlSourceRecorder) string {
	// Most queries have no separated quoted selector. Avoid a second lexer
	// pass (and its shared work cost) for ordinary IOC lists or long comments.
	candidate := false
	for at := 0; at < len(query); {
		budget.step()
		next := strings.IndexByte(query[at:], '[')
		if next < 0 {
			break
		}
		at += next
		if at > 0 && strings.ContainsRune(" \t\r\n\f/", rune(query[at-1])) {
			candidate = true
			break
		}
		at++
	}
	if !candidate {
		return query
	}
	tokens := searchTokens(query, budget)
	offsets := newKQLRuneByteIndex(query, budget)
	budget.reserveWork(len(tokens) + 1)
	deltas := make([]int, len(tokens)+1)
	type scope struct {
		start   int
		tabular bool
	}
	var scopes []scope
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			scopes = appendTemporary(scopes, budget, scope{start: i})
		case KQLLexerPIPE:
			if len(scopes) > 0 {
				scopes[len(scopes)-1].tabular = true
			}
		case KQLLexerRPAREN:
			if len(scopes) > 0 {
				s := scopes[len(scopes)-1]
				scopes = scopes[:len(scopes)-1]
				if s.tabular {
					deltas[s.start]++
					deltas[i+1]--
				}
			}
		}
	}
	// An unclosed tabular parenthesis is uncertain through end of input.
	for _, s := range scopes {
		if s.tabular {
			deltas[s.start]++
		}
	}
	var out strings.Builder
	last, previous, blocked := 0, -1, 0
	filter, operator := false, false
	for i, token := range tokens {
		budget.step()
		blocked += deltas[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if blocked > 0 {
			previous = -1
			continue
		}
		switch kind {
		case KQLLexerPIPE:
			filter, operator = false, true
		case KQLLexerSEMICOLON:
			filter, operator = false, false
		default:
			if operator {
				filter = kind == KQLLexerWHERE
				operator = false
			}
		}
		if filter && kind == KQLLexerQUOTED_IDENTIFIER && previous >= 0 {
			base := tokens[previous]
			valueEnd := base.GetTokenType() == KQLLexerIDENTIFIER || base.GetTokenType() == KQLLexerQUOTED_IDENTIFIER || base.GetTokenType() == KQLLexerRPAREN || base.GetTokenType() == KQLLexerRBRACKET
			if valueEnd && token.GetStart() > base.GetStop()+1 {
				start, end := offsets[token.GetStart()], offsets[token.GetStop()+1]
				source := query[start:end]
				key, ok := decodedColumnName(source, budget)
				if ok {
					replacement := "._dyn"
					origin := letOrigin{source: source, normalized: replacement, opaqueReference: true, bracketReference: true, selectorTrivia: true}
					if isValidPropertyKey(key) && !grammarReservedWords[strings.ToLower(key)] {
						replacement = "." + key
						origin.normalized, origin.referenceValue, origin.opaqueReference = replacement, replacement, false
					}
					if p != nil {
						replacement = p.mark(origin, budget) + replacement
					}
					out.WriteString(query[last:start])
					out.WriteString(replacement)
					if recorder != nil {
						recorder.Replace(start, end, replacement, "")
					}
					last = end
				}
			}
		}
		previous = i
	}
	if last == 0 {
		return query
	}
	out.WriteString(query[last:])
	return finishKQLRecorded(query, out.String(), recorder)
}

func (p *typedProtection) hasSelectorTrivia(ctx antlr.ParserRuleContext) bool {
	if p == nil || ctx == nil || ctx.GetStart() == nil || ctx.GetStop() == nil {
		return false
	}
	start, stop := ctx.GetStart().GetStart(), ctx.GetStop().GetStop()
	for i := sort.SearchInts(p.starts, start); i < len(p.starts) && p.starts[i] <= stop; i++ {
		p.budget.step()
		if p.byStart[p.starts[i]].selectorTrivia {
			return true
		}
	}
	return false
}
