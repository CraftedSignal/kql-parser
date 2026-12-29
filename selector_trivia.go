package kql

import (
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// selectorTokenRoles tracks only significant token roles shared by the legacy
// inventory and native syntax tokenization. It performs no selector parsing.
type selectorTokenRoles struct {
	previous              antlr.Token
	beforePrevious        antlr.Token
	parenConstructors     []int
	lastClosedConstructor int
}

const noParenConstructor = -1

func (roles *selectorTokenRoles) preparePublished(token antlr.Token, budget *parseBudget) {
	if token.GetChannel() != antlr.TokenDefaultChannel {
		return
	}
	kind := token.GetTokenType()
	previous := roles.previous
	switch kind {
	case KQLLexerLPAREN:
		constructor := noParenConstructor
		if previous != nil && (previous.GetTokenType() == KQLLexerDATATABLE || previous.GetTokenType() == KQLLexerEXTERNALDATA) {
			constructor = previous.GetTokenType()
		}
		roles.parenConstructors = appendTemporary(roles.parenConstructors, budget, constructor)
	case KQLLexerRPAREN:
		roles.lastClosedConstructor = noParenConstructor
		if len(roles.parenConstructors) > 0 {
			roles.lastClosedConstructor = roles.parenConstructors[len(roles.parenConstructors)-1]
			roles.parenConstructors = roles.parenConstructors[:len(roles.parenConstructors)-1]
		}
	}
}

func (roles *selectorTokenRoles) finishPublished(token antlr.Token) {
	if token.GetChannel() == antlr.TokenDefaultChannel {
		roles.beforePrevious, roles.previous = roles.previous, token
	}
}

func (roles *selectorTokenRoles) observePublished(token antlr.Token, budget *parseBudget) {
	roles.preparePublished(token, budget)
	roles.finishPublished(token)
}

func (roles *selectorTokenRoles) isPostfixCandidate(token antlr.Token) bool {
	return token.GetTokenType() == KQLLexerQUOTED_IDENTIFIER && selectorBaseToken(roles.previous, roles.lastClosedConstructorIsConstructor()) &&
		!selectorHintSourceName(roles.previous, roles.beforePrevious)
}

func (roles *selectorTokenRoles) lastClosedConstructorIsConstructor() bool {
	return roles.lastClosedConstructor == KQLLexerDATATABLE || roles.lastClosedConstructor == KQLLexerEXTERNALDATA
}

func (roles *selectorTokenRoles) isExternalDataBracketCandidate(token antlr.Token) bool {
	return token.GetTokenType() == KQLLexerQUOTED_IDENTIFIER && roles.previous != nil &&
		roles.previous.GetTokenType() == KQLLexerRPAREN && roles.lastClosedConstructor == KQLLexerEXTERNALDATA
}

// The required raw preflight already distinguishes syntax from hidden trivia.
// Keep a conservative candidate inventory while tokens are emitted, avoiding a
// second source scan when no separated selector can reach normalization.
type kqlSelectorPreflight struct {
	selectorTokenRoles
	possible             bool
	dottedSourcePossible bool
	emptyIndex           bool
	malformedIndex       bool
	indexBlockComment    bool
	indexStart           antlr.Token
	indexDepth           int
	indexStructural      bool
}

func (inventory *kqlSelectorPreflight) observe(token antlr.Token, budget *parseBudget) {
	if token.GetChannel() != antlr.TokenDefaultChannel {
		return
	}
	inventory.preparePublished(token, budget)
	kind := token.GetTokenType()
	previous := inventory.previous
	selectorBase := selectorBaseToken(previous, inventory.lastClosedConstructorIsConstructor())
	// The token after `as hint.materialized=true` can be a bracket-quoted
	// source name. It is not a postfix selector even though TRUE is normally a
	// valid scalar base.
	if selectorHintSourceName(previous, inventory.beforePrevious) {
		selectorBase = false
	}
	if inventory.indexStart == nil && (indexBaseToken(previous, inventory.lastClosedConstructorIsConstructor()) || selectorBase) {
		switch kind {
		case KQLLexerLBRACKET:
			inventory.indexStart, inventory.indexDepth = token, 1
			inventory.indexStructural = selectorBase
		case KQLLexerQUOTED_IDENTIFIER:
			text := token.GetText()
			if strings.Count(text, "[") > strings.Count(text, "]") {
				if depth := indexBracketBalance(text, budget); depth > 0 {
					inventory.indexStart, inventory.indexDepth = token, depth
					inventory.indexStructural = selectorBase
				}
			}
		}
	} else if inventory.indexStart != nil {
		switch kind {
		case KQLLexerLBRACKET:
			inventory.indexDepth++
		case KQLLexerQUOTED_IDENTIFIER:
			text := token.GetText()
			if strings.Count(text, "[") != strings.Count(text, "]") {
				inventory.indexDepth += indexBracketBalance(text, budget)
			}
		case KQLLexerRBRACKET:
			inventory.indexDepth--
			if inventory.indexDepth == 0 {
				raw := inventory.indexStart.GetInputStream().GetText(inventory.indexStart.GetStart(), token.GetStop())
				budget.reserveWork(len(raw))
				malformed, block := malformedIndexTextWithStructure(raw, budget, inventory.indexStructural)
				inventory.malformedIndex = inventory.malformedIndex || malformed
				inventory.indexBlockComment = inventory.indexBlockComment || block
				inventory.indexStart = nil
				inventory.indexStructural = false
			}
		}
	}
	if !inventory.emptyIndex && emptyIndexToken(token, previous, inventory.beforePrevious, inventory.lastClosedConstructorIsConstructor(), budget) {
		inventory.emptyIndex = true
	}
	if !inventory.malformedIndex || !inventory.indexBlockComment {
		hintSourceName := selectorHintSourceName(previous, inventory.beforePrevious)
		malformed, block := false, false
		if !hintSourceName {
			malformed, block = malformedIndexToken(token, previous, inventory.lastClosedConstructorIsConstructor(), budget)
		}
		inventory.malformedIndex = inventory.malformedIndex || malformed
		inventory.indexBlockComment = inventory.indexBlockComment || block
	}
	if kind == KQLLexerERROR_CHAR {
		inventory.possible = true
		inventory.dottedSourcePossible = true
	} else {
		if previous != nil && ((kind == KQLLexerDOT && previous.GetTokenType() == KQLLexerQUOTED_IDENTIFIER) || (kind == KQLLexerQUOTED_IDENTIFIER && previous.GetTokenType() == KQLLexerDOT)) {
			inventory.dottedSourcePossible = true
		}
		if !inventory.possible && kind == KQLLexerQUOTED_IDENTIFIER {
			budget.step()
			if previous != nil && token.GetStart() > previous.GetStop()+1 {
				switch previous.GetTokenType() {
				case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER, KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerCLIENT_PARAMETER, KQLLexerPATTERN, KQLLexerNODES:
					inventory.possible = true
				}
			}
		}
	}
	inventory.finishPublished(token)
}

func selectorHintSourceName(previous, before antlr.Token) bool {
	return previous != nil && (previous.GetTokenType() == KQLLexerTRUE || previous.GetTokenType() == KQLLexerFALSE) &&
		before != nil && before.GetTokenType() == KQLLexerASSIGN
}

// normalizeFilterSelectorTrivia joins a separated quoted selector to a scalar
// base inside filter, project, extend, and summarize expressions. Tokens
// establish context; literal/comment spelling cannot turn an operator or a
// standalone quoted column into a base. Nested tabular scopes start in source
// context.
func normalizeFilterSelectorTrivia(query string, p *typedProtection, budget *parseBudget, recorder *kqlSourceRecorder, inventories ...*kqlSelectorPreflight) string {
	if len(inventories) > 0 && inventories[0] != nil && !inventories[0].possible {
		budget.step()
		return query
	}
	// Most queries have no separated quoted selector. Avoid a second lexer
	// pass (and its shared work cost) for ordinary IOC lists or long comments.
	candidate := false
	for at := 0; at < len(query); {
		budget.step()
		if strings.HasPrefix(query[at:], "/*") {
			if end := strings.Index(query[at+2:], "*/"); end >= 0 {
				at += end + 4
				continue
			}
		}
		if strings.HasPrefix(query[at:], "//") {
			if end := strings.IndexAny(query[at+2:], "\r\n"); end >= 0 {
				at += end + 2
				continue
			}
			break
		}
		if isStringLiteralStart(query, at) {
			if end := stringLiteralEnd(query, at); end > at {
				at = end
				continue
			}
		}
		if query[at] == '[' && at > 0 && strings.ContainsRune(" \t\r\n\f/", rune(query[at-1])) {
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
	tabular := make([]bool, len(tokens)+1)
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
					tabular[s.start] = true
				}
			}
		}
	}
	for _, s := range scopes {
		if s.tabular {
			tabular[s.start] = true
		}
	}
	var out strings.Builder
	last, previous := 0, -1
	type expressionScope struct{ filter, project, assignment, assignmentStage, operator bool }
	state := expressionScope{}
	var states []expressionScope
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		switch kind {
		case KQLLexerLPAREN:
			states = appendTemporary(states, budget, state)
			if tabular[i] {
				state = expressionScope{}
			} else {
				state.operator = false
			}
		case KQLLexerRPAREN:
			if len(states) > 0 {
				state = states[len(states)-1]
				states = states[:len(states)-1]
			}
		case KQLLexerPIPE:
			state = expressionScope{operator: true}
		case KQLLexerSEMICOLON:
			state = expressionScope{}
		default:
			if state.operator {
				state.filter = kind == KQLLexerWHERE
				state.project = kind == KQLLexerPROJECT
				state.assignmentStage = kind == KQLLexerEXTEND || kind == KQLLexerSUMMARIZE
				state.operator = false
			} else if state.assignmentStage && kind == KQLLexerASSIGN {
				state.assignment = true
			}
		}
		if (state.filter || state.project || state.assignmentStage && state.assignment) && kind == KQLLexerQUOTED_IDENTIFIER && previous >= 0 {
			base := tokens[previous]
			valueEnd := base.GetTokenType() == KQLLexerIDENTIFIER || base.GetTokenType() == KQLLexerQUOTED_IDENTIFIER || base.GetTokenType() == KQLLexerRPAREN || base.GetTokenType() == KQLLexerRBRACKET
			if valueEnd && token.GetStart() > base.GetStop()+1 {
				gapStart, gapEnd := offsets[base.GetStop()+1], offsets[token.GetStart()]
				if strings.Contains(query[gapStart:gapEnd], "/*") {
					previous = i
					continue
				}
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
