package kql

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

type protectedSearchClause struct {
	marker, source string
	selected       bool
}
type searchProtection struct {
	clauses  []protectedSearchClause
	restored int
}
type searchSpan struct{ first, end int }
type tokenRange struct{ first, end int }

func searchTokens(query string, budget *parseBudget) []antlr.Token {
	budget.step()
	if budget != nil {
		return preflight(query, budget, false, nil).GetAllTokens()
	}
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	lexer.RemoveErrorListeners()
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	stream.Fill()
	return stream.GetAllTokens()
}

// Find operators, not spelling inside literals/comments/arguments. This only
// identifies tabular boundaries; the generated search grammar validates syntax.
func searchClauseSpans(tokens []antlr.Token, budget *parseBudget) []searchSpan {
	budget.step()
	var spans []searchSpan
	source, operator, letHeader := true, false, false
	for i := 0; i < len(tokens); i++ {
		budget.step()
		t := tokens[i]
		if t.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := t.GetTokenType()
		if kind == KQLLexerSEARCH && (source || operator || searchStartsToScalarInput(tokens, i, budget)) {
			depth, j := 0, i+1
			for ; j < len(tokens); j++ {
				budget.step()
				if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
					continue
				}
				k := tokens[j].GetTokenType()
				if depth == 0 && (k == KQLLexerPIPE || k == KQLLexerSEMICOLON || k == KQLLexerRPAREN || k == KQLLexerRBRACE || k == KQLLexerRBRACKET || k == antlr.TokenEOF) {
					break
				}
				switch k {
				case KQLLexerLPAREN, KQLLexerLBRACE, KQLLexerLBRACKET:
					depth++
				case KQLLexerRPAREN, KQLLexerRBRACE, KQLLexerRBRACKET:
					depth--
				}
			}
			budget.reserveOutput(1)
			spans = append(spans, searchSpan{i, j})
			i = j - 1
			source, operator = false, false
			continue
		}
		switch kind {
		case KQLLexerPIPE:
			source, operator = false, true
		case KQLLexerSEMICOLON:
			source, operator = true, false
			letHeader = false
		case KQLLexerLET:
			source, operator, letHeader = false, false, true
		case KQLLexerASSIGN:
			source, operator = letHeader, false
			letHeader = false
		case KQLLexerIN:
			// IN can start a tabular subquery after its opening parentheses.
			source, operator = true, false
		case KQLLexerMATERIALIZE:
			// Its argument is a tabular source, even when search leads it.
			source, operator = true, false
		case KQLLexerJOIN, KQLLexerUNION, KQLLexerLOOKUP:
			source, operator = operator, false
		case KQLLexerLPAREN:
			operator = false
		case KQLLexerRPAREN:
			source, operator = false, false
		default:
			source, operator = false, false
		}
	}
	return spans
}

// searchStartsToScalarInput identifies a search operator used as the tabular
// argument of toscalar. The ordinary source/operator state machine is
// intentionally shallow and resets at parentheses, so this local look-behind
// handles the parenthesized argument forms without treating quoted text or
// other scalar-call arguments as search operators.
func searchStartsToScalarInput(tokens []antlr.Token, index int, budget *parseBudget) bool {
	previousDefault := func(before int) int {
		for i := before - 1; i >= 0; i-- {
			budget.step()
			if tokens[i].GetChannel() == antlr.TokenDefaultChannel {
				return i
			}
		}
		return -1
	}

	i := previousDefault(index)
	for i >= 0 && tokens[i].GetTokenType() == KQLLexerLPAREN {
		i = previousDefault(i)
	}
	return i >= 0 && tokens[i].GetTokenType() == KQLLexerTOSCALAR
}

func searchRuneBytes(query string, budget *parseBudget) []int {
	budget.step()
	budget.input(query)
	budget.reserveOutput(1)
	offsets := make([]int, 0, utf8.RuneCountInString(query)+1)
	for index := range query {
		budget.step()
		offsets = append(offsets, index)
	}
	return append(offsets, len(query))
}

func protectSearchClauses(query string, budget *parseBudget, selectedStarts ...int) (string, *searchProtection) {
	return protectSearchClausesWithSource(query, budget, nil, selectedStarts...)
}

func protectSearchClausesWithSource(query string, budget *parseBudget, recorder *kqlSourceRecorder, selectedStarts ...int) (string, *searchProtection) {
	budget.step()
	protection := &searchProtection{}
	selectedStart := 0
	if len(selectedStarts) != 0 {
		selectedStart = selectedStarts[0]
	}
	tokens := searchTokens(query, budget)
	spans := searchClauseSpans(tokens, budget)
	if len(spans) == 0 {
		return query, protection
	}
	partitionBodies := partitionBodyTokenRanges(tokens, budget)
	allowBuiltinStringCalls := !partitionLetShadowsStringBuiltins(tokens, budget)
	positions := searchRuneBytes(query, budget)
	var out strings.Builder
	last := 0
	var sourceEdits []kqlSourceEdit
	for index, span := range spans {
		budget.step()
		start, end := positions[tokens[span.first].GetStart()], len(query)
		if span.end < len(tokens) && tokens[span.end].GetStart() >= 0 {
			end = positions[tokens[span.end].GetStart()]
		}
		marker := "__kql_search_" + strconv.Itoa(index) + "__"
		for strings.Contains(query, marker) {
			budget.step()
			marker += "_"
		}
		replacement := "search " + strconv.Quote(marker) + " "
		if recorder != nil && recorder.Source.Text == query {
			recorder.Source.Protected[marker] = kqlPiecesInRange(recorder.Source, start, end, budget)
			owner := kqlOccurrenceAt(recorder.Source, start, budget)
			origin := originOfEdit(recorder.Source, kqlSourceEdit{Start: start, End: end}, budget)
			if owner >= 0 {
				origin = recorder.Source.Occurrences[owner].Span
			}
			sourceEdits = append(sourceEdits, kqlSourceEdit{Start: start, End: end, Parts: []kqlSourcePart{{Text: replacement, Origin: origin, OccurrenceID: owner}}})
		}
		reserveSearchBytes(out.Len()+start-last+len(replacement)+len(query)-end, budget)
		budget.reserveOutput(1)
		selected := start >= selectedStart
		if selected && partitionBodyIsSupportedSearchScope(span.first, tokens, partitionBodies, allowBuiltinStringCalls, budget) {
			selected = false
		}
		protection.clauses = append(protection.clauses, protectedSearchClause{
			marker: marker, source: query[start:end], selected: selected,
		})
		out.WriteString(query[last:start])
		out.WriteString(replacement)
		last = end
	}
	out.WriteString(query[last:])
	result := out.String()
	if len(sourceEdits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, sourceEdits, budget)
		if recorder.Source.Text != result {
			sourceAbort("search protection edit mismatch")
		}
	}
	return result, protection
}

// partitionBodyTokenRanges marks parenthesized partition bodies whose text is
// intentionally replaced by normalizePartitionOperator. Search clauses in
// those bodies are parsed again from their authored body when a scoped
// partition result is built, so the parent normalization must not require the
// temporary search marker to survive that replacement.
func partitionBodyTokenRanges(tokens []antlr.Token, budget *parseBudget) []tokenRange {
	var ranges []tokenRange
	for i := 0; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel || tokens[i].GetTokenType() != KQLLexerPARTITION {
			continue
		}
		by := -1
		for j := i + 1; j < len(tokens); j++ {
			budget.step()
			token := tokens[j]
			if token.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch token.GetTokenType() {
			case KQLLexerBY:
				by = j
			case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE, antlr.TokenEOF:
				j = len(tokens)
			}
			if by >= 0 {
				break
			}
		}
		if by < 0 {
			continue
		}
		open := -1
		for j := by + 1; j < len(tokens); j++ {
			budget.step()
			token := tokens[j]
			if token.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch token.GetTokenType() {
			case KQLLexerLPAREN:
				open = j
			case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE, antlr.TokenEOF:
				j = len(tokens)
			}
			if open >= 0 {
				break
			}
		}
		if open < 0 {
			continue
		}
		depth, close := 1, -1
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
				if depth == 0 {
					close = j
				}
			case antlr.TokenEOF:
				j = len(tokens)
			}
			if close >= 0 {
				break
			}
		}
		if close >= 0 {
			budget.reserveOutput(1)
			ranges = append(ranges, tokenRange{first: open + 1, end: close})
			i = close
		}
	}
	return ranges
}

func tokenIndexInRanges(index int, ranges []tokenRange, budget *parseBudget) bool {
	for _, interval := range ranges {
		budget.step()
		if index >= interval.first && index < interval.end {
			return true
		}
	}
	return false
}

func partitionBodyIsSupportedSearchScope(index int, tokens []antlr.Token, ranges []tokenRange, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	for _, interval := range ranges {
		budget.step()
		if index >= interval.first && index < interval.end {
			return partitionBodyHasSupportedLocalShapeWithStringCalls(tokens[interval.first:interval.end], allowBuiltinStringCalls, budget)
		}
	}
	return false
}

func reserveSearchBytes(size int, budget *parseBudget) {
	budget.step()
	if budget != nil && size > budget.limits.maxInputBytes {
		budget.reject("input bytes")
	}
}

func (p *searchProtection) restore(query string, budget *parseBudget, recorders ...*kqlSourceRecorder) string {
	budget.step()
	if len(p.clauses) == 0 {
		return query
	}
	tokens := searchTokens(query, budget)
	spans := searchClauseSpans(tokens, budget)
	positions := searchRuneBytes(query, budget)
	used := make(map[string]bool)
	var out strings.Builder
	last := 0
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	var sourceEdits []kqlSourceEdit
	for _, span := range spans {
		budget.step()
		start, end := positions[tokens[span.first].GetStart()], len(query)
		if span.end < len(tokens) && tokens[span.end].GetStart() >= 0 {
			end = positions[tokens[span.end].GetStart()]
		}
		clause := strings.TrimSpace(query[start:end])
		var entry *protectedSearchClause
		for i := range p.clauses {
			budget.step()
			if clause == "search "+strconv.Quote(p.clauses[i].marker) {
				entry = &p.clauses[i]
				break
			}
		}
		if entry == nil || used[entry.marker] {
			panic(budgetAbort{fmt.Errorf("search source preservation failed")})
		}
		budget.reserveOutput(1)
		used[entry.marker] = true
		p.restored++
		reserveSearchBytes(out.Len()+start-last+len(entry.source)+len(query)-end, budget)
		out.WriteString(query[last:start])
		out.WriteString(entry.source)
		if recorder != nil {
			var parts []kqlSourcePart
			for _, piece := range recorder.Source.Protected[entry.marker] {
				budget.step()
				parts = append(parts, kqlSourcePart{Text: piece.Text, Origin: piece.Origin, OccurrenceID: piece.OccurrenceID, Exact: piece.Exact})
			}
			if len(parts) == 0 {
				sourceAbort("search marker lost protected source")
			}
			sourceEdits = append(sourceEdits, kqlSourceEdit{Start: start, End: end, Parts: parts})
		}
		last = end
	}
	out.WriteString(query[last:])
	for _, entry := range p.clauses {
		budget.step()
		if entry.selected && !used[entry.marker] {
			panic(budgetAbort{fmt.Errorf("search source preservation failed")})
		}
	}
	result := out.String()
	if len(sourceEdits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, sourceEdits, budget)
		if recorder.Source.Text != result {
			sourceAbort("search restoration edit mismatch")
		}
	}
	return result
}
