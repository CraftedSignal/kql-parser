package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type constructorHeaderPhase uint8

const (
	constructorHeaderNone constructorHeaderPhase = iota
	constructorHeaderName
	constructorHeaderSchema
	constructorHeaderData
)

// State belongs to one original-source preflight. It retains source positions,
// never a transcript or a normalized declaration proof.
type constructorTokenState struct {
	lexer                                 *KQLLexer
	phase                                 constructorHeaderPhase
	schemaStart, schemaDepth, schemaClose int
	keyword, open, close                  antlr.Token
}

func (s *constructorTokenState) next(l *budgetLexer, token antlr.Token) antlr.Token {
	l.budget.step()
	if token.GetChannel() != antlr.TokenDefaultChannel {
		return token
	}
	kind := token.GetTokenType()
	switch s.phase {
	case constructorHeaderName:
		if kind == KQLLexerLPAREN {
			s.open = token
			s.schemaStart = token.GetStop() + 1
			s.schemaDepth = len(l.delimiters) + 1
			s.phase = constructorHeaderSchema
			return token
		}
	case constructorHeaderSchema:
		if kind != KQLLexerRPAREN || len(l.delimiters) != s.schemaDepth {
			return token
		}
		s.close = token
		s.schemaClose = token.GetStart()
		s.phase = constructorHeaderData
		return token
	case constructorHeaderData:
		s.phase = constructorHeaderNone
		if kind == KQLLexerQUOTED_IDENTIFIER && s.schemaComplete(l) {
			return s.extend(l, token)
		}
	}
	s.phase = constructorHeaderNone
	if kind == KQLLexerDATATABLE {
		s.keyword = token
		s.phase = constructorHeaderName
	}
	return token
}

func (s *constructorTokenState) schemaComplete(l *budgetLexer) bool {
	input := s.lexer.GetInputStream()
	text := constructorInputText(input, s.schemaStart, s.schemaClose, l.budget)
	listener := &errorListener{budget: l.budget}
	// Default preflight cannot recursively enable source-token production.
	stream := preflight(text, l.budget, false, listener)
	_, close, complete := parseConstructorSchema(&budgetTokenStream{CommonTokenStream: stream, budget: l.budget}, l.budget)
	return len(listener.errors) == 0 && complete && close.GetStart() == s.schemaClose-s.schemaStart && stream.LA(2) == antlr.TokenEOF
}

func (s *constructorTokenState) extend(l *budgetLexer, token antlr.Token) antlr.Token {
	input := s.lexer.GetInputStream()
	if token.GetTokenIndex() != -1 || token.GetInputStream() != input || token.GetChannel() != antlr.TokenDefaultChannel || token.GetStart() <= s.schemaClose {
		sourceAbort(invalidDatatableExtent)
	}
	gap := constructorInputText(input, s.schemaClose+1, token.GetStart()-1, l.budget)
	end, valid := letHeaderTrivia(gap, 0, l.budget)
	if !valid || end != len(gap) {
		sourceAbort(invalidDatatableExtent)
	}
	text, authentic := datatableDataTokenText(token, l.budget)
	if !authentic || input.Index() != token.GetStop()+1 {
		sourceAbort(invalidDatatableExtent)
	}
	l.budget.reserveWork(len(l.delimiters))
	scratch := append([]int(nil), l.delimiters...)
	allowed := true
	observe := func(kind int) {
		if allowed {
			scratch, allowed = advanceKQLDelimiter(scratch, kind, l.budget)
		}
	}
	endRune, byteStart, byteEnd := originalDatatableDataExtentPositions(token, text, l.budget, observe)
	if endRune == token.GetStop()+1 {
		s.record(l, token, byteStart, byteEnd)
		return token
	}
	if endRune < input.Index() || !allowed {
		if !allowed {
			l.budget.reject("nesting depth")
		}
		sourceAbort(invalidDatatableExtent)
	}
	// Consume through the simulator, preserving its line/column and budget hooks.
	for input.Index() < endRune {
		s.lexer.GetInterpreter().Consume(input)
	}
	l.budget.check()
	emitted := s.lexer.GetTokenFactory().Create(s.lexer.GetTokenSourceCharStreamPair(), KQLLexerQUOTED_IDENTIFIER, "", token.GetChannel(), token.GetStart(), endRune-1, token.GetLine(), token.GetColumn())
	s.record(l, emitted, byteStart, byteEnd)
	return emitted
}

func constructorInputText(input antlr.CharStream, start, stop int, budget *parseBudget) string {
	return constructorTextRead(input, start, stop, budget, func() string { return input.GetText(start, stop) })
}

// All constructor text reads share allocation/copy accounting. A private ASCII
// source view needs only constant-time checks; native copies remain reserved.
func constructorTextRead(input antlr.CharStream, start, stop int, budget *parseBudget, read func() string) string {
	budget.step()
	if input == nil || start < 0 || stop < start-1 || stop >= input.Size() {
		sourceAbort(invalidDatatableExtent)
	}
	width := stop - start + 1
	if width > budget.limits.maxInputBytes {
		budget.reject("input bytes")
	}
	view := false
	if owned, ok := input.(*budgetCharStream); ok {
		_, view = owned.textView(start, stop)
	}
	if !view {
		budget.reserveWork(width)
	}
	text := read()
	budget.input(text)
	return text
}

// Extents are sealed on the original input after Fill. They prove only the
// structural constructor boundary; selectors retain their own header policy.
type constructorExtentProof struct {
	keyword, open, close, data                  antlr.Token
	runes                                       [4]kqlByteSpan
	offset, openAt, closeAt, dataStart, dataEnd int
}

func (s *constructorTokenState) record(l *budgetLexer, data antlr.Token, start, end int) {
	input, ok := data.GetInputStream().(*budgetCharStream)
	if !ok || input.budget != l.budget || start < 0 || end > len(input.original) {
		sourceAbort(invalidDatatableExtent)
	}
	tokens := [4]antlr.Token{s.keyword, s.open, s.close, data}
	p := constructorExtentProof{keyword: s.keyword, open: s.open, close: s.close, data: data, dataStart: start, dataEnd: end}
	var bytes [3]int
	for i, t := range tokens {
		l.budget.step()
		if t == nil || t.GetInputStream() != input {
			sourceAbort(invalidDatatableExtent)
		}
		p.runes[i] = kqlByteSpan{Start: t.GetStart(), End: t.GetStop() + 1}
		if i < 3 {
			bytes[i], _ = kqlRuneSpanToBytes(input.original, t.GetStart(), t.GetStart(), l.budget)
		}
	}
	p.offset, p.openAt, p.closeAt = bytes[0], bytes[1], bytes[2]
	input.constructorExtents = appendTemporary(input.constructorExtents, l.budget, p)
}

type constructorExtentOwner struct {
	input  *budgetCharStream
	stream *antlr.CommonTokenStream
	budget *parseBudget
}

func authoredConstructorProofs(stream *antlr.CommonTokenStream, budget *parseBudget) *constructorExtentOwner {
	budget.step()
	lexer, ok := stream.GetTokenSource().(*budgetLexer)
	if !ok || lexer.budget != budget || lexer.constructorTokens == nil {
		return nil
	}
	input, ok := lexer.GetInputStream().(*budgetCharStream)
	if !ok || input.budget != budget || input.authoredStream != stream {
		return nil
	}
	return &constructorExtentOwner{input: input, stream: stream, budget: budget}
}

func (o *constructorExtentOwner) end(offset, open, close, start int, external bool) (int, bool) {
	o.budget.step()
	if external || o.input == nil || o.input.budget != o.budget || o.input.authoredStream != o.stream {
		return 0, false
	}
	tokens := o.stream.GetAllTokens()
	for _, p := range o.input.constructorExtents {
		o.budget.step()
		if p.offset != offset || p.openAt != open || p.closeAt != close || p.dataStart != start {
			continue
		}
		if offset < 0 || open <= offset || close <= open || start <= close || p.dataEnd <= start || p.dataEnd > len(o.input.original) {
			continue
		}
		if o.input.original[offset:open] != "datatable" && !strings.HasPrefix(o.input.original[offset:open], "datatable") {
			continue
		}
		ts := [4]antlr.Token{p.keyword, p.open, p.close, p.data}
		valid := true
		previous := -1
		kinds := [4]int{KQLLexerDATATABLE, KQLLexerLPAREN, KQLLexerRPAREN, KQLLexerQUOTED_IDENTIFIER}
		for i, t := range ts {
			o.budget.step()
			if t == nil {
				valid = false
				break
			}
			index := t.GetTokenIndex()
			if index <= previous || index >= len(tokens) || tokens[index] != t || t.GetInputStream() != o.input || t.GetTokenType() != kinds[i] || t.GetStart() != p.runes[i].Start || t.GetStop()+1 != p.runes[i].End {
				valid = false
				break
			}
			previous = index
			if i < 3 {
				at, _ := kqlRuneSpanToBytes(o.input.original, t.GetStart(), t.GetStart(), o.budget)
				if at != [3]int{offset, open, close}[i] {
					valid = false
					break
				}
			}
		}
		if !valid {
			continue
		}
		data := constructorInputText(o.input, p.runes[3].Start, p.runes[3].End-1, o.budget)
		if len(data) != p.dataEnd-start || len(data) < 2 || data[0] != '[' || data[len(data)-1] != ']' {
			continue
		}
		// The token input and rune extent authenticate the byte start without a row
		// rescan; this prefix conversion never traverses its data payload.
		at, _ := kqlRuneSpanToBytes(o.input.original, p.runes[3].Start, p.runes[3].Start, o.budget)
		if at != start {
			continue
		}
		return p.dataEnd, true
	}
	return 0, false
}
