package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

const findInputExpressionIncompleteNote = "boolean-expression: find input filters have unknown branch ownership, so no complete expression can be published"

// findOuterWhere returns a byte offset, excluding nested query predicates and
// keywords in strings/comments. Normalization already supplies trimmed input.
func findOuterWhere(query string, budget *parseBudget) int {
	masked := stripKQLComments(query, budget)
	depth := 0
	for i := 0; i < len(masked); i++ {
		budget.step()
		if isStringLiteralStart(masked, i) {
			end := stringLiteralEnd(masked, i)
			if end < 0 {
				return -1
			}
			i = end - 1
			continue
		}
		switch masked[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		}
		if depth == 0 && i+5 <= len(masked) && strings.EqualFold(masked[i:i+5], "where") && (i == 0 || !isIdentChar(masked[i-1])) && (i+5 == len(masked) || !isIdentChar(masked[i+5])) {
			return i
		}
	}
	return -1
}

// Inspect only authored find input lists. These inputs disappear during
// normalization, so their predicates cannot safely be ANDed with the result
// predicate (a predicate can belong to just one of several input branches).
func hasFindInputFilters(tokens []antlr.Token, sourceStart int, bindings []LetStatement, limit int, budget *parseBudget) bool {
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		budget.step()
		if end := findScalarScopeEnd(tokens, i, budget); end > i {
			i = end
			continue
		}
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetStart() < sourceStart || token.GetTokenType() != KQLLexerFIND {
			continue
		}
		previous := previousDefaultTokenType(tokens, i, budget)
		if previous != -1 && previous != KQLLexerSEMICOLON && previous != KQLLexerLPAREN && previous != KQLLexerPIPE {
			continue
		}
		in := false
		depth := 0
		prev := -1
		openSource := false
		unionLevels := make(map[int]int)
		for j := i + 1; j < len(tokens); j++ {
			budget.step()
			t := tokens[j]
			if t.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			typ := t.GetTokenType()
			if end := findScalarScopeEnd(tokens, j, budget); end > j {
				j = end
				prev = KQLLexerRPAREN
				continue
			}
			if !in {
				if typ == KQLLexerIN {
					in = true
					continue
				}
				if typ == KQLLexerWHERE || typ == KQLLexerPIPE || typ == antlr.TokenEOF {
					break
				}
				continue
			}
			if depth == 0 && typ != KQLLexerLPAREN {
				break
			}
			if prev == KQLLexerPIPE && findStageMayHidePredicates(typ) || prev == KQLLexerLPAREN && (typ == KQLLexerWHERE || typ == KQLLexerSEARCH || typ == KQLLexerPARSE_WHERE || typ == KQLLexerFIND) {
				return true
			}
			// A source at the beginning of an input or union branch may be a let.
			if j+1 == unionLevels[depth] || prev == KQLLexerLPAREN && openSource || prev == KQLLexerCOMMA && (depth == 1 || unionLevels[depth] > 0) {
				if findOpaqueSourceCall(tokens, j, budget) {
					return true
				}
				name := findInputSourceName(tokens, j, budget)
				for k := limit - 1; k >= 0; k-- {
					budget.step()
					if bindings[k].Name != name {
						continue
					}
					stream := preflight(bindings[k].Expression, budget, false, &errorListener{budget: budget})
					if findSourceHasFilters(stream.GetAllTokens(), bindings, k, budget) {
						return true
					}
					break
				}
			}
			if typ == KQLLexerUNION && (prev == KQLLexerLPAREN || prev == KQLLexerPIPE) {
				budget.reserveWork(1)
				unionLevels[depth] = findUnionFirstSource(tokens, j, budget) + 1
			}
			if typ == KQLLexerPIPE {
				unionLevels[depth] = 0
			}
			if typ == KQLLexerLPAREN {
				openSource = j+1 == unionLevels[depth] || depth == 0 || prev == KQLLexerLPAREN || prev == KQLLexerCOMMA || prev == KQLLexerUNION || prev == KQLLexerMATERIALIZE || findJoinSourceOpen(tokens, j, budget)
				depth++
				unionLevels[depth] = 0
			}
			if typ == KQLLexerRPAREN {
				depth--
				if depth == 0 {
					break
				}
			}
			prev = typ
		}
	}
	return false
}

// findInputSyntaxErrors parses the authored query before find normalization
// discards its input list. The normalized root parse cannot diagnose malformed
// child predicates because those tokens no longer exist there.
func findInputSyntaxErrors(query string, tokens []antlr.Token, budget *parseBudget) []string {
	runes := []rune(query)
	for i := 0; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel || tokens[i].GetTokenType() != KQLLexerFIND {
			continue
		}
		in := i + 1
		for in < len(tokens) && tokens[in].GetTokenType() != KQLLexerIN && tokens[in].GetTokenType() != antlr.TokenEOF {
			budget.step()
			in++
		}
		if in >= len(tokens) || tokens[in].GetTokenType() != KQLLexerIN {
			continue
		}
		open := in + 1
		for open < len(tokens) && tokens[open].GetTokenType() != KQLLexerLPAREN && tokens[open].GetTokenType() != KQLLexerWHERE {
			budget.step()
			open++
		}
		if open >= len(tokens) || tokens[open].GetTokenType() != KQLLexerLPAREN {
			continue
		}
		depth, branchStart := 1, open+1
		for j := open + 1; j < len(tokens); j++ {
			budget.step()
			token := tokens[j]
			if token.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch token.GetTokenType() {
			case KQLLexerLPAREN:
				depth++
			case KQLLexerRPAREN:
				depth--
			case KQLLexerCOMMA:
				if depth == 1 {
					if diagnostic := parseFindInputBranch(runes, tokens, branchStart, j-1, budget); diagnostic != "" {
						return []string{diagnostic}
					}
					branchStart = j + 1
				}
			}
			if depth == 0 {
				if diagnostic := parseFindInputBranch(runes, tokens, branchStart, j-1, budget); diagnostic != "" {
					return []string{diagnostic}
				}
				break
			}
		}
	}
	return nil
}

func parseFindInputBranch(runes []rune, tokens []antlr.Token, start, end int, budget *parseBudget) string {
	for start <= end && tokens[start].GetChannel() != antlr.TokenDefaultChannel {
		start++
	}
	for end >= start && tokens[end].GetChannel() != antlr.TokenDefaultChannel {
		end--
	}
	if start > end {
		return ""
	}
	// Find input items commonly wrap a complete query expression in one
	// additional pair of parentheses. The root Query rule accepts the contents
	// but rejects that wrapper around a union expression.
	for start < end && tokens[start].GetTokenType() == KQLLexerLPAREN && tokens[end].GetTokenType() == KQLLexerRPAREN {
		depth, matchingEnd := 0, -1
		for i := start; i <= end; i++ {
			budget.step()
			if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch tokens[i].GetTokenType() {
			case KQLLexerLPAREN:
				depth++
			case KQLLexerRPAREN:
				depth--
				if depth == 0 {
					matchingEnd = i
				}
			}
			if depth < 0 || depth == 0 && matchingEnd >= 0 {
				break
			}
		}
		if matchingEnd != end {
			break
		}
		innerStart := start + 1
		for innerStart < matchingEnd && tokens[innerStart].GetChannel() != antlr.TokenDefaultChannel {
			innerStart++
		}
		if innerStart >= matchingEnd || tokens[innerStart].GetTokenType() != KQLLexerUNION {
			break
		}
		start++
		end--
		for start <= end && tokens[start].GetChannel() != antlr.TokenDefaultChannel {
			start++
		}
		for end >= start && tokens[end].GetChannel() != antlr.TokenDefaultChannel {
			end--
		}
	}
	from, to := tokens[start].GetStart(), tokens[end].GetStop()+1
	if from < 0 || to > len(runes) || from >= to {
		return ""
	}
	branch := string(runes[from:to])
	if start <= end && tokens[start].GetTokenType() == KQLLexerUNION {
		// In this grammar union is a pipeline stage. Supply a harmless table
		// prefix so the authored union item is checked in its valid context.
		branch = "T | " + branch
	}
	lexerErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	stream := preflight(branch, budget, false, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	parser.AddErrorListener(parserErrors)
	parser.Query()
	if len(lexerErrors.errors) != 0 {
		return lexerErrors.errors[0]
	}
	if len(parserErrors.errors) != 0 {
		return parserErrors.errors[0]
	}
	return ""
}

func findSourceHasFilters(tokens []antlr.Token, bindings []LetStatement, limit int, budget *parseBudget) bool {
	prev := -1
	depth := 0
	openSource := false
	unionLevels := make(map[int]int)
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := token.GetTokenType()
		if end := findScalarScopeEnd(tokens, i, budget); end > i {
			i = end
			prev = KQLLexerRPAREN
			continue
		}
		if prev == KQLLexerPIPE && findStageMayHidePredicates(typ) || (prev == -1 || prev == KQLLexerLPAREN) && (typ == KQLLexerWHERE || typ == KQLLexerSEARCH || typ == KQLLexerPARSE_WHERE) {
			return true
		}
		if prev == -1 || i+1 == unionLevels[depth] || prev == KQLLexerLPAREN && openSource || prev == KQLLexerCOMMA && unionLevels[depth] > 0 || findBareJoinSource(tokens, i, budget) {
			if findOpaqueSourceCall(tokens, i, budget) {
				return true
			}
			name := findInputSourceName(tokens, i, budget)
			for k := limit - 1; k >= 0; k-- {
				budget.step()
				if bindings[k].Name != name {
					continue
				}
				stream := preflight(bindings[k].Expression, budget, false, &errorListener{budget: budget})
				if findSourceHasFilters(stream.GetAllTokens(), bindings, k, budget) {
					return true
				}
				break
			}
		}
		if typ == KQLLexerUNION && (prev == -1 || prev == KQLLexerLPAREN || prev == KQLLexerPIPE) {
			budget.reserveWork(1)
			unionLevels[depth] = findUnionFirstSource(tokens, i, budget) + 1
		}
		if typ == KQLLexerPIPE {
			unionLevels[depth] = 0
		}
		if typ == KQLLexerLPAREN {
			openSource = i+1 == unionLevels[depth] || prev == -1 || prev == KQLLexerLPAREN || prev == KQLLexerCOMMA || prev == KQLLexerUNION || prev == KQLLexerMATERIALIZE || findJoinSourceOpen(tokens, i, budget)
			depth++
			unionLevels[depth] = 0
		}
		if typ == KQLLexerRPAREN {
			depth--
		}
		prev = typ
	}
	return hasFindInputFilters(tokens, 0, bindings, limit, budget)
}

// Scalar subqueries compute values; their filters do not filter the input rows.
func findScalarScopeEnd(tokens []antlr.Token, index int, budget *parseBudget) int {
	if tokens[index].GetTokenType() != KQLLexerLPAREN {
		return index
	}
	previous := index - 1
	for previous >= 0 && tokens[previous].GetChannel() != antlr.TokenDefaultChannel {
		budget.step()
		previous--
	}
	if previous < 0 || !strings.EqualFold(tokens[previous].GetText(), "toscalar") {
		return index
	}
	depth := 1
	for i := index + 1; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return index
}

func findInputSourceName(tokens []antlr.Token, index int, budget *parseBudget) string {
	if tokens[index].GetTokenType() != KQLLexerLBRACKET {
		return decodeKQLIdentifier(tokens[index].GetText(), budget)
	}
	var name strings.Builder
	for i := index; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		text := tokens[i].GetText()
		budget.reserveWork(len(text))
		name.WriteString(text)
		if tokens[i].GetTokenType() == KQLLexerRBRACKET {
			return decodeKQLIdentifier(name.String(), budget)
		}
		if i > index+3 {
			break
		}
	}
	return ""
}

// findBareJoinSource identifies an unqualified table-name RHS immediately
// before ON, after optional join/lookup kinds and hints. Nested parentheses in
// hint expressions do not change which join operator owns the source.
func findBareJoinSource(tokens []antlr.Token, index int, budget *parseBudget) bool {
	if index < 0 || index >= len(tokens) {
		return false
	}
	if typ := tokens[index].GetTokenType(); typ != KQLLexerIDENTIFIER && typ != KQLLexerQUOTED_IDENTIFIER {
		return false
	}
	if nextDefaultTokenType(tokens, index, budget) != KQLLexerON || previousDefaultTokenType(tokens, index, budget) == KQLLexerDOT {
		return false
	}
	depth := 0
	for i := index - 1; i >= 0; i-- {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := tokens[i].GetTokenType()
		switch typ {
		case KQLLexerRPAREN:
			depth++
		case KQLLexerLPAREN:
			if depth == 0 {
				return false
			}
			depth--
		case KQLLexerJOIN, KQLLexerLOOKUP:
			if depth == 0 {
				return previousDefaultTokenType(tokens, i, budget) == KQLLexerPIPE
			}
		case KQLLexerPIPE, KQLLexerSEMICOLON:
			if depth == 0 {
				return false
			}
		}
	}
	return false
}

// Join and lookup accept options before their parenthesized RHS. Stop at
// expression delimiters and on-clauses so parentheses in computed expressions
// cannot accidentally acquire source identity.
func findJoinSourceOpen(tokens []antlr.Token, index int, budget *parseBudget) bool {
	for i := index - 1; i >= 0; i-- {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch tokens[i].GetTokenType() {
		case KQLLexerJOIN, KQLLexerLOOKUP:
			return previousDefaultTokenType(tokens, i, budget) == KQLLexerPIPE
		case KQLLexerPIPE, KQLLexerLPAREN, KQLLexerRPAREN, KQLLexerON, KQLLexerSEMICOLON:
			return false
		}
	}
	return false
}

// Union options belong to the operator header, not to its source list. Keep
// the exact first source position so option values never resolve as let names.
func findUnionFirstSource(tokens []antlr.Token, index int, budget *parseBudget) int {
	next := func(at int) int {
		for at++; at < len(tokens); at++ {
			budget.step()
			if tokens[at].GetChannel() == antlr.TokenDefaultChannel {
				return at
			}
		}
		return len(tokens)
	}
	at := next(index)
	for at < len(tokens) {
		key := strings.ToLower(tokens[at].GetText())
		keyEnd := at
		if key == "hint." {
			keyEnd = next(at)
			if keyEnd >= len(tokens) {
				return at
			}
			key += strings.ToLower(tokens[keyEnd].GetText())
		}
		if key != "kind" && key != "withsource" && key != "isfuzzy" && key != "hint.concurrency" && key != "hint.spread" {
			return at
		}
		equals := next(keyEnd)
		if equals >= len(tokens) || tokens[equals].GetText() != "=" {
			return at
		}
		value := next(equals)
		if value >= len(tokens) {
			return value
		}
		end := value
		if tokens[value].GetTokenType() == KQLLexerLBRACKET {
			for end < len(tokens) && tokens[end].GetTokenType() != KQLLexerRBRACKET {
				end = next(end)
			}
		}
		at = next(end)
	}
	return at
}

// Boolean completeness is narrower than result equivalence: limits, sorting,
// aggregation and expansion do not add a missing Boolean predicate. Operators
// that can execute opaque code (invoke/evaluate), and unknown stages, do not
// receive that exemption. Nested source predicates are inspected separately.
func findStageMayHidePredicates(typ int) bool {
	switch typ {
	case KQLLexerPROJECT, KQLLexerPROJECT_AWAY, KQLLexerPROJECT_KEEP, KQLLexerPROJECT_RENAME, KQLLexerPROJECT_REORDER,
		KQLLexerEXTEND, KQLLexerPARSE, KQLLexerPARSE_KV, KQLLexerSORT, KQLLexerORDER, KQLLexerTOP, KQLLexerTOP_NESTED, KQLLexerTOP_HITTERS,
		KQLLexerSUMMARIZE, KQLLexerMAKE_SERIES, KQLLexerCOUNT, KQLLexerTAKE, KQLLexerLIMIT, KQLLexerSAMPLE, KQLLexerSAMPLE_DISTINCT,
		KQLLexerDISTINCT, KQLLexerGETSCHEMA, KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerUNION, KQLLexerAS, KQLLexerMV_EXPAND, KQLLexerMV_APPLY,
		KQLLexerSERIALIZE, KQLLexerRENDER, KQLLexerCONSUME:
		return false
	default:
		return true
	}
}

func findOpaqueSourceCall(tokens []antlr.Token, index int, budget *parseBudget) bool {
	nextDefault := func(at int) int {
		for at++; at < len(tokens); at++ {
			budget.step()
			if tokens[at].GetChannel() == antlr.TokenDefaultChannel {
				return at
			}
		}
		return len(tokens)
	}
	for index < len(tokens) {
		budget.step()
		typ := tokens[index].GetTokenType()
		if typ != KQLLexerIDENTIFIER && typ != KQLLexerQUOTED_IDENTIFIER && typ != KQLLexerLBRACKET {
			return false
		}
		next := nextDefault(index)
		if typ == KQLLexerLBRACKET {
			for next < len(tokens) && tokens[next].GetTokenType() != KQLLexerRBRACKET {
				next = nextDefault(next)
			}
			next = nextDefault(next)
		}
		if next >= len(tokens) || tokens[next].GetTokenType() != KQLLexerLPAREN {
			return false
		}
		name := strings.ToLower(findInputSourceName(tokens, index, budget))
		switch name {
		case "database", "cluster":
			// Namespace calls may lead to either an ordinary table or an opaque UDF.
			depth := 1
			for next = nextDefault(next); next < len(tokens); next = nextDefault(next) {
				switch tokens[next].GetTokenType() {
				case KQLLexerLPAREN:
					depth++
				case KQLLexerRPAREN:
					depth--
				}
				if depth == 0 {
					break
				}
			}
			dot := nextDefault(next)
			if dot >= len(tokens) || tokens[dot].GetTokenType() != KQLLexerDOT {
				return false
			}
			index = nextDefault(dot)
		case "materialize", "table", "external_table", "datatable", "externaldata", "range", "print":
			return false
		default:
			return true
		}
	}
	return false
}
