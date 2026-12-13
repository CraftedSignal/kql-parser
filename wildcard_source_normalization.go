package kql

import (
	"context"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type wildcardRoleToken struct{ kind, start, end int }

// wildcardSourceWalker authorizes edits only in completely consumed tabular
// operands. Every offset refers to the immutable current text.
type wildcardSourceWalker struct {
	text                string
	tokens              []wildcardRoleToken
	pair                []int
	budget              *parseBudget
	allowed, standalone map[int]bool
}

type wildcardMode uint8

const (
	wildcardAttached wildcardMode = 1 << iota
	wildcardStandalone
	wildcardBoth = wildcardAttached | wildcardStandalone
)

// skipWildcardLineComment keeps the terminator as trivia for its caller.
func skipWildcardLineComment(text string, start int, budget *parseBudget) int {
	end := len(text)
	if n := strings.IndexAny(text[start+2:], "\r\n"); n >= 0 {
		end = start + 2 + n
	}
	chargeCommentTrivia(budget, end-start)
	return end
}

// lexWildcardRoles is a conservative structural tokenizer, not a syntax
// validator. Opaque material blocks selector recognition; comments and quoted
// atoms are never interpreted as roles or editable stars.
func lexWildcardRoles(text string, budget *parseBudget) ([]wildcardRoleToken, bool) {
	budget.input(text)
	var tokens []wildcardRoleToken
	emit := func(kind, start, end int) {
		tokens = appendTemporary(tokens, budget, wildcardRoleToken{kind, start, end})
	}
	for i := 0; i < len(text); {
		budget.step()
		start := i
		if strings.ContainsRune(" \t\r\n\f", rune(text[i])) {
			for i < len(text) && strings.ContainsRune(" \t\r\n\f", rune(text[i])) {
				i++
			}
			chargeCommentTrivia(budget, i-start)
			continue
		}
		if strings.HasPrefix(text[i:], "//") {
			i = skipWildcardLineComment(text, i, budget)
			continue
		}
		if strings.HasPrefix(text[i:], "/*") {
			n := strings.Index(text[i+2:], "*/")
			if n < 0 {
				return nil, false
			}
			i += 2 + n + 2
			chargeCommentTrivia(budget, i-start)
			continue
		}
		quoteStart := i
		if (text[i] == 'h' || text[i] == 'H') && i+1 < len(text) && isStringLiteralStart(text, i+1) {
			quoteStart = i + 1
		}
		if isStringLiteralStart(text, quoteStart) {
			end := stringLiteralEnd(text, quoteStart)
			if end < 0 {
				return nil, false
			}
			i = end
			chargeCommentTrivia(budget, i-start)
			emit(KQLLexerSTRING_LITERAL, start, i)
			continue
		}
		if text[i] == '[' {
			i++
			closed := false
			for i < len(text) {
				if strings.HasPrefix(text[i:], "//") {
					i = skipWildcardLineComment(text, i, budget)
					continue
				}
				if isStringLiteralStart(text, i) {
					end := stringLiteralEnd(text, i)
					if end < 0 {
						return nil, false
					}
					i = end
					continue
				}
				if text[i] == ']' {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, false
			}
			chargeCommentTrivia(budget, i-start)
			emit(KQLLexerQUOTED_IDENTIFIER, start, i)
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 && text[i] >= 0x80 {
			return nil, false
		}
		if unicode.IsLetter(r) || r == '_' {
			i += size
			for i < len(text) {
				r, size = utf8.DecodeRuneInString(text[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					break
				}
				i += size
			}
			emit(KQLLexerIDENTIFIER, start, i)
			continue
		}
		if unicode.IsDigit(r) {
			i += size
			for i < len(text) {
				r, size = utf8.DecodeRuneInString(text[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					break
				}
				i += size
			}
			emit(KQLLexerINT_NUMBER, start, i)
			continue
		}
		// Composite operators cannot act as role boundaries or wildcard tokens.
		if i+1 < len(text) && strings.Contains(" == =~ => != !~ <= >= || && ?? ?. ** *= .. ", " "+text[i:i+2]+" ") {
			i += 2
			emit(KQLLexerERROR_CHAR, start, i)
			continue
		}
		i += size
		kind := KQLLexerERROR_CHAR
		switch text[start:i] {
		case "(":
			kind = KQLLexerLPAREN
		case ")":
			kind = KQLLexerRPAREN
		case "{":
			kind = KQLLexerLBRACE
		case "}":
			kind = KQLLexerRBRACE
		case ",":
			kind = KQLLexerCOMMA
		case ";":
			kind = KQLLexerSEMICOLON
		case "|":
			kind = KQLLexerPIPE
		case ".":
			kind = KQLLexerDOT
		case "=":
			kind = KQLLexerASSIGN
		case "*":
			kind = KQLLexerSTAR
		}
		emit(kind, start, i)
	}
	return tokens, true
}

func tableWildcardDeletionOffsets(text string, budget *parseBudget) map[int]bool {
	allowed, _ := tableWildcardPermissions(text, budget)
	return allowed
}
func tableWildcardPermissions(text string, budget *parseBudget) (map[int]bool, map[int]bool) {
	allowed, standalone := map[int]bool{}, map[int]bool{}
	if !strings.Contains(text, "*") {
		return allowed, standalone
	}
	if budget == nil {
		var cancel context.CancelFunc
		budget, cancel = newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
	}
	tokens, ok := lexWildcardRoles(text, budget)
	if !ok {
		return allowed, standalone
	}
	w := &wildcardSourceWalker{text: text, tokens: tokens, budget: budget, allowed: allowed, standalone: standalone}
	for range tokens {
		w.pair = appendTemporary(w.pair, budget, -1)
	}
	var stack []int
	for i := range tokens {
		budget.step()
		switch w.kind(i) {
		case KQLLexerLPAREN, KQLLexerLBRACE:
			stack = appendTemporary(stack, budget, i)
		case KQLLexerRPAREN, KQLLexerRBRACE:
			if len(stack) == 0 {
				return map[int]bool{}, map[int]bool{}
			}
			j := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if (w.kind(j) != KQLLexerLPAREN || w.kind(i) != KQLLexerRPAREN) && (w.kind(j) != KQLLexerLBRACE || w.kind(i) != KQLLexerRBRACE) {
				return map[int]bool{}, map[int]bool{}
			}
			w.pair[j], w.pair[i] = i, j
		}
	}
	if len(stack) != 0 {
		return map[int]bool{}, map[int]bool{}
	}
	w.block(0, len(tokens), true, 0)
	return allowed, standalone
}
func (w *wildcardSourceWalker) kind(i int) int { return w.tokens[i].kind }
func (w *wildcardSourceWalker) word(i int, s string) bool {
	return w.kind(i) == KQLLexerIDENTIFIER && strings.EqualFold(w.text[w.tokens[i].start:w.tokens[i].end], s)
}
func (w *wildcardSourceWalker) next(i int) int {
	w.budget.step()
	if w.pair[i] > i {
		return w.pair[i] + 1
	}
	return i + 1
}
func (w *wildcardSourceWalker) depth(d int) {
	w.budget.step()
	if d > 64 {
		w.budget.reject("wildcard source nesting")
	}
}
func (w *wildcardSourceWalker) split(lo, hi, kind int) [][2]int {
	var out [][2]int
	for i := lo; i < hi; {
		if w.kind(i) == kind {
			out = appendTemporary(out, w.budget, [2]int{lo, i})
			lo = i + 1
		}
		i = w.next(i)
	}
	return appendTemporary(out, w.budget, [2]int{lo, hi})
}
func (w *wildcardSourceWalker) block(lo, hi int, tail bool, d int) {
	w.depth(d)
	for _, r := range w.split(lo, hi, KQLLexerSEMICOLON) {
		a, b := r[0], r[1]
		if a >= b {
			continue
		}
		if w.word(a, "let") {
			eq := a + 1
			for eq < b && w.kind(eq) != KQLLexerASSIGN {
				eq = w.next(eq)
			}
			if eq < b {
				w.unknown(eq+1, b, d+1)
			}
			continue
		}
		if w.word(a, "set") || w.word(a, "declare") {
			w.unknown(a+1, b, d+1)
			continue
		}
		if tail {
			w.query(a, b, d+1)
		} else {
			w.unknown(a, b, d+1)
		}
	}
}
func (w *wildcardSourceWalker) query(lo, hi, d int) {
	w.depth(d)
	if lo >= hi {
		return
	}
	parts := w.split(lo, hi, KQLLexerPIPE)
	w.source(parts[0][0], parts[0][1], d+1)
	for _, r := range parts[1:] {
		w.stage(r[0], r[1], d+1)
	}
}
func (w *wildcardSourceWalker) source(lo, hi, d int) {
	w.depth(d)
	if lo >= hi {
		return
	}
	if w.kind(lo) == KQLLexerLPAREN && w.pair[lo] == hi-1 {
		w.query(lo+1, hi-1, d+1)
		return
	}
	if w.word(lo, "union") {
		w.union(lo, hi, d+1)
		return
	}
	if stars, ok := w.selector(lo, hi); ok {
		for _, i := range stars {
			w.allowed[w.tokens[i].start] = true
		}
		return
	}
	// A complete function source is opaque; its arguments remain scalar unless
	// they themselves contain a tabular witness.
	if lo+1 < hi && w.kind(lo) == KQLLexerIDENTIFIER && w.kind(lo+1) == KQLLexerLPAREN && w.pair[lo+1] == hi-1 {
		if w.word(lo, "materialize") {
			w.query(lo+2, hi-1, d+1)
		} else {
			w.unknown(lo+2, hi-1, d+1)
		}
		return
	}
	w.unknown(lo, hi, d+1)
}
func (w *wildcardSourceWalker) union(lo, hi, d int) {
	w.depth(d)
	lo++
	// Production has removed union options; direct helper calls still require
	// a recognized, complete header before granting any operand role.
	var valid bool
	lo, valid = w.header(lo, hi, true)
	if !valid {
		return
	}
	legs := w.split(lo, hi, KQLLexerCOMMA)
	for _, r := range legs {
		if r[0] >= r[1] || (r[1] != r[0]+1 || w.kind(r[0]) != KQLLexerSTAR) && !w.sourceShape(r[0], r[1]) {
			return
		}
	}
	for _, r := range legs {
		if r[1] == r[0]+1 && w.kind(r[0]) == KQLLexerSTAR {
			w.standalone[w.tokens[r[0]].start] = true
			continue
		}
		w.source(r[0], r[1], d+1)
	}
}
func (w *wildcardSourceWalker) sourceShape(lo, hi int) bool {
	if lo >= hi {
		return false
	}
	if w.kind(lo) == KQLLexerLPAREN && w.pair[lo] == hi-1 {
		inside := w.split(lo+1, hi-1, KQLLexerPIPE)
		return len(inside) > 1 || (lo+1 < hi-1 && w.word(lo+1, "union")) || w.sourceShape(lo+1, hi-1)
	}
	if _, ok := w.selector(lo, hi); ok {
		return true
	}
	// Parenthesized indexed sources such as (T)[0] are complete opaque legs.
	if w.kind(lo) == KQLLexerLPAREN && w.pair[lo] > lo && w.pair[lo]+2 == hi && w.kind(hi-1) == KQLLexerQUOTED_IDENTIFIER {
		return true
	}
	if w.kind(lo) == KQLLexerLPAREN && w.pair[lo] > lo && w.pair[lo]+3 == hi && w.kind(hi-2) == KQLLexerDOT && strings.HasPrefix(w.text[w.tokens[hi-1].start:w.tokens[hi-1].end], "_idx") {
		return true
	}
	return lo+1 < hi && w.kind(lo) == KQLLexerIDENTIFIER && w.kind(lo+1) == KQLLexerLPAREN && w.pair[lo+1] == hi-1
}

// header accepts only known operator options with a single atomic value.
func (w *wildcardSourceWalker) header(lo, hi int, union bool) (int, bool) {
	for lo < hi {
		eq := lo + 1
		known := w.word(lo, "kind") || (union && (w.word(lo, "withsource") || w.word(lo, "with_source") || w.word(lo, "isfuzzy")))
		if w.word(lo, "hint") && lo+3 < hi && w.kind(lo+1) == KQLLexerDOT && w.kind(lo+2) == KQLLexerIDENTIFIER {
			known = true
			eq = lo + 3
		}
		if eq >= hi || w.kind(eq) != KQLLexerASSIGN {
			return lo, true
		}
		if !known || eq+1 >= hi {
			return lo, false
		}
		kind := w.kind(eq + 1)
		if kind != KQLLexerIDENTIFIER && kind != KQLLexerINT_NUMBER && kind != KQLLexerSTRING_LITERAL {
			return lo, false
		}
		lo = eq + 2
	}
	return lo, true
}
func (w *wildcardSourceWalker) stage(lo, hi, d int) {
	w.depth(d)
	if lo >= hi {
		return
	}
	if w.word(lo, "union") {
		w.union(lo, hi, d+1)
		return
	}
	if w.word(lo, "join") || w.word(lo, "lookup") {
		start, valid := w.header(lo+1, hi, false)
		if !valid {
			return
		}
		end := start
		for end < hi && !w.word(end, "on") {
			end = w.next(end)
		}
		w.source(start, end, d+1)
		if end < hi {
			w.unknown(end+1, hi, d+1)
		}
		return
	}
	w.unknown(lo, hi, d+1)
}
func (w *wildcardSourceWalker) unknown(lo, hi, d int) {
	w.depth(d)
	if lo >= hi {
		return
	}
	if w.word(lo, "let") {
		w.block(lo, hi, false, d+1)
		return
	}
	if w.word(lo, "union") || len(w.split(lo, hi, KQLLexerPIPE)) > 1 {
		w.query(lo, hi, d+1)
		return
	}
	for i := lo; i < hi; {
		end := w.pair[i]
		if end > i {
			if w.kind(i) == KQLLexerLBRACE {
				w.block(i+1, end, false, d+1)
			} else if w.kind(i) == KQLLexerLPAREN {
				if i > lo && w.word(i-1, "materialize") {
					w.query(i+1, end, d+1)
				} else {
					w.unknown(i+1, end, d+1)
				}
			}
		}
		i = w.next(i)
	}
}

// selector recognizes only a complete dotted selector whose wildcard terminal
// is a contiguous identifier/star run. String and bracket contents are atomic.
func (w *wildcardSourceWalker) selector(lo, hi int) ([]int, bool) {
	i := lo
	for i < hi {
		if i+2 < hi && w.kind(i+1) == KQLLexerLPAREN && w.pair[i+1] == i+3 && i+4 < hi && (w.kind(i+2) == KQLLexerSTRING_LITERAL || w.kind(i+2) == KQLLexerVERBATIM_STRING) && w.kind(i+4) == KQLLexerDOT && (w.word(i, "cluster") || w.word(i, "database") || w.word(i, "workspace") || w.word(i, "app")) {
			i += 5
			continue
		}
		if w.kind(i) == KQLLexerQUOTED_IDENTIFIER {
			i++
		} else if w.kind(i) == KQLLexerLBRACKET && w.pair[i] > i {
			i = w.pair[i] + 1
		} else {
			start := i
			var stars []int
			hasName := false
			for i < hi {
				if i > start && w.tokens[i].start != w.tokens[i-1].end {
					break
				}
				if w.kind(i) == KQLLexerSTAR {
					stars = appendTemporary(stars, w.budget, i)
					i++
					continue
				}
				name := w.text[w.tokens[i].start:w.tokens[i].end]
				valid := w.kind(i) == KQLLexerIDENTIFIER && name != ""
				for _, r := range name {
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
				hasName = true
				i++
			}
			if i == start || !hasName {
				return nil, false
			}
			if i == hi {
				return stars, true
			}
		}
		if i == hi {
			return nil, true
		}
		if w.kind(i) != KQLLexerDOT {
			return nil, false
		}
		i++
	}
	return nil, false
}

// normalizeTableWildcards applies both edit classes against one immutable
// source, so recorder offsets never depend on an earlier wildcard edit.
func normalizeTableWildcards(text string, mode wildcardMode, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	if !strings.Contains(text, "*") {
		return text
	}
	if budget == nil {
		var cancel context.CancelFunc
		budget, cancel = newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
	}
	attached, standalone := tableWildcardPermissions(text, budget)
	var positions []int
	for i := range attached {
		if recorder != nil && recorder.Source.Text == text && projectionSelectorOwnsOffset(recorder.Source, i, budget) {
			continue
		}
		if mode&wildcardAttached != 0 && wildcardLegacyCandidate(text, i) {
			positions = appendTemporary(positions, budget, i)
		}
	}
	for i := range standalone {
		if mode&wildcardStandalone != 0 {
			positions = appendTemporary(positions, budget, i)
		}
	}
	if len(positions) == 0 {
		return text
	}
	sort.Ints(positions)
	for n, i := range positions {
		if i < 0 || i >= len(text) || text[i] != '*' || (n > 0 && positions[n-1] == i) {
			return text
		}
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, i := range positions {
		if i < last || i >= len(text) || text[i] != '*' {
			return text
		}
		replacement := ""
		if standalone[i] && mode&wildcardStandalone != 0 {
			replacement = "AllTables"
		}
		b.WriteString(text[last:i])
		b.WriteString(replacement)
		if recorder != nil {
			recorder.Replace(i, i+1, replacement, "normalizeUnionParameters")
		}
		last = i + 1
	}
	b.WriteString(text[last:])
	result := finishKQLRecorded(text, b.String(), recorder)
	if recorder != nil {
		recorder.Edits = nil
	}
	return result
}

func wildcardLegacyCandidate(text string, i int) bool {
	if i > 0 && isIdentChar(text[i-1]) && (i+1 >= len(text) || strings.ContainsRune(" \t\n,|)", rune(text[i+1]))) {
		return true
	}
	return i+1 < len(text) && isIdentChar(text[i+1]) && (i == 0 || strings.ContainsRune(" \t\n,", rune(text[i-1])))
}
