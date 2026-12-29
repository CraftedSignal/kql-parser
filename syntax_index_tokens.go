package kql

import (
	"fmt"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// nativeSyntaxSource keeps the authored bytes and one rune/byte index for the
// lifetime of a syntax preflight. Continuation cursors share these buffers.
type nativeSyntaxSource struct {
	authored   string
	runes      []rune
	byteOffset []int
	budget     *parseBudget
	fullInput  *nativeSyntaxCursor
}

func newNativeSyntaxSource(authored string, budget *parseBudget) *nativeSyntaxSource {
	budget.reserveWork(len(authored))
	runes := []rune(authored)
	budget.reserveWork(len(runes) + 1)
	byteOffset := make([]int, len(runes)+1)
	byteAt := 0
	for i, r := range runes {
		budget.step()
		byteOffset[i] = byteAt
		byteAt += utf8.RuneLen(r)
	}
	byteOffset[len(runes)] = len(authored)
	budget.reserveWork(1)
	source := &nativeSyntaxSource{authored: authored, runes: runes, byteOffset: byteOffset, budget: budget}
	source.fullInput = source.view(0)
	return source
}

func (s *nativeSyntaxSource) view(start int) *nativeSyntaxCursor {
	s.budget.reserveWork(1)
	if start < 0 {
		start = 0
	}
	if start > len(s.runes) {
		start = len(s.runes)
	}
	return &nativeSyntaxCursor{source: s, start: start}
}

func (s *nativeSyntaxSource) slice(start, stop int) string {
	if start < 0 || stop < start || start > len(s.runes) {
		return ""
	}
	if stop > len(s.runes) {
		stop = len(s.runes)
	}
	s.budget.step()
	return s.authored[s.byteOffset[start]:s.byteOffset[stop]]
}

// nativeSyntaxCursor is an independent ANTLR character cursor over a suffix
// of the same immutable source. Its local indices satisfy the lexer runtime;
// published tokens are mapped back to source indices by syntaxTokenCursor.
type nativeSyntaxCursor struct {
	source *nativeSyntaxSource
	start  int
	index  int
}

func (c *nativeSyntaxCursor) Consume() {
	c.source.budget.step()
	if c.index >= c.Size() {
		panic("cannot consume EOF")
	}
	c.index++
}

func (c *nativeSyntaxCursor) LA(i int) int {
	c.source.budget.step()
	if i == 0 {
		return 0
	}
	at := c.index + i - 1
	if i < 0 {
		at = c.index + i
	}
	if at < 0 || at >= c.Size() {
		return antlr.TokenEOF
	}
	return int(c.source.runes[c.start+at])
}

func (c *nativeSyntaxCursor) Mark() int   { c.source.budget.step(); return -1 }
func (c *nativeSyntaxCursor) Release(int) { c.source.budget.step() }
func (c *nativeSyntaxCursor) Index() int  { return c.index }
func (c *nativeSyntaxCursor) Seek(index int) {
	c.source.budget.step()
	if index < 0 {
		index = 0
	}
	if index > c.Size() {
		index = c.Size()
	}
	c.index = index
}
func (c *nativeSyntaxCursor) Size() int             { return len(c.source.runes) - c.start }
func (c *nativeSyntaxCursor) GetSourceName() string { return "KQL authored source" }

func (c *nativeSyntaxCursor) GetText(start, stop int) string {
	size := c.Size()
	if start < 0 || stop < start || start >= size {
		return ""
	}
	if stop >= size {
		stop = size - 1
	}
	return c.source.slice(c.start+start, c.start+stop+1)
}
func (c *nativeSyntaxCursor) GetTextFromTokens(start, stop antlr.Token) string {
	return c.GetText(start.GetStart(), stop.GetStop())
}
func (c *nativeSyntaxCursor) GetTextFromInterval(interval antlr.Interval) string {
	return c.GetText(interval.Start, interval.Stop)
}

type syntaxTokenCursor struct {
	source       *nativeSyntaxSource
	lexer        *KQLLexer
	baseRune     int
	baseLine     int
	baseColumn   int
	roles        *selectorTokenRoles
	listener     antlr.ErrorListener
	sourcePair   *antlr.TokenSourceCharStreamPair
	continuation bool
}

func (l *budgetLexer) nextSyntaxIndexToken() antlr.Token {
	if l.syntaxIndex {
		return l.syntaxCursor.next(l)
	}
	token := l.Lexer.NextToken()
	if l.constructorTokens != nil {
		token = l.constructorTokens.next(l, token)
	}
	return token
}

func newSyntaxTokenCursor(source *nativeSyntaxSource, lexer *KQLLexer, listener antlr.ErrorListener) *syntaxTokenCursor {
	source.budget.reserveWork(2)
	return &syntaxTokenCursor{
		source: source, lexer: lexer, baseLine: 1,
		roles: &selectorTokenRoles{}, listener: listener,
	}
}

func (c *syntaxTokenCursor) next(owner *budgetLexer) antlr.Token {
	c.source.budget.check()
	part := c.lexer.NextToken()
	mapped := c.mapToken(owner, part)
	if part.GetTokenType() != KQLLexerQUOTED_IDENTIFIER ||
		(!c.roles.isPostfixCandidate(part) && !c.roles.isExternalDataBracketCandidate(part)) || !c.canReplaceLexer() {
		return mapped
	}
	text := mapped.GetText()
	if len(text) < 2 || text[0] != '[' {
		return mapped
	}
	if len(owner.delimiters) >= owner.budget.limits.maxNestingDepth {
		owner.budget.reject("nesting depth")
	}
	owner.checkTokenCapacity()
	owner.budget.check()
	mapped.kind = KQLLexerLBRACKET
	mapped.stop = mapped.start
	mapped.text = "["
	c.retireAndContinue(owner, mapped.GetStart()+1, mapped.GetLine(), mapped.GetColumn()+1)
	return mapped
}

func (c *syntaxTokenCursor) canReplaceLexer() bool {
	state := c.lexer.stateful()
	return state.entityGroupPrefix == 0 && !state.entityGroupPending
}

func (c *syntaxTokenCursor) retireAndContinue(owner *budgetLexer, start, line, column int) {
	c.source.budget.check()
	input := c.source.view(start)
	c.source.budget.reserveWork(4)
	lexer := NewKQLLexer(input)
	lexer.RemoveErrorListeners()
	if c.listener != nil {
		lexer.AddErrorListener(&mappedSyntaxErrorListener{next: c.listener, baseLine: line, baseColumn: column})
	}
	c.lexer = lexer
	c.baseRune = start
	c.baseLine = line
	c.baseColumn = column
	c.continuation = true
	owner.Lexer = lexer
}

func (c *syntaxTokenCursor) mapToken(owner *budgetLexer, token antlr.Token) *syntaxIndexedToken {
	if c.sourcePair == nil {
		c.sourcePair = token.GetSource()
	}
	c.source.budget.reserveWork(1)
	start, stop := token.GetStart(), token.GetStop()
	line, column := token.GetLine(), token.GetColumn()
	if c.continuation {
		start += c.baseRune
		stop += c.baseRune
		line += c.baseLine - 1
		if token.GetLine() == 1 {
			column += c.baseColumn
		}
	}
	text := token.GetText()
	if token.GetTokenType() != antlr.TokenEOF {
		text = c.source.slice(start, stop+1)
	}
	return &syntaxIndexedToken{
		owner: owner, channel: token.GetChannel(), tokenIndex: token.GetTokenIndex(), kind: token.GetTokenType(),
		start: start, stop: stop, line: line, col: column, text: text,
	}
}

type mappedSyntaxErrorListener struct {
	antlr.DefaultErrorListener
	next       antlr.ErrorListener
	baseLine   int
	baseColumn int
}

func (l *mappedSyntaxErrorListener) SyntaxError(recognizer antlr.Recognizer, offendingSymbol interface{}, line, column int, msg string, e antlr.RecognitionException) {
	if line > 1 {
		line += l.baseLine - 1
	} else {
		line = l.baseLine
		column += l.baseColumn
	}
	l.next.SyntaxError(recognizer, offendingSymbol, line, column, msg, e)
}

// syntaxIndexedToken borrows a native lexer token and exposes original-source
// rune coordinates, exact authored text, and the outer budget publisher.
type syntaxIndexedToken struct {
	owner       *budgetLexer
	start, stop int
	line, col   int
	text        string
	kind        int
	channel     int
	tokenIndex  int
}

func (t *syntaxIndexedToken) GetTokenType() int {
	if t.kind != 0 {
		return t.kind
	}
	return t.kind
}
func (t *syntaxIndexedToken) GetStart() int           { return t.start }
func (t *syntaxIndexedToken) GetStop() int            { return t.stop }
func (t *syntaxIndexedToken) GetLine() int            { return t.line }
func (t *syntaxIndexedToken) GetColumn() int          { return t.col }
func (t *syntaxIndexedToken) GetText() string         { return t.text }
func (t *syntaxIndexedToken) SetText(text string)     { t.text = text }
func (t *syntaxIndexedToken) GetChannel() int         { return t.channel }
func (t *syntaxIndexedToken) GetTokenIndex() int      { return t.tokenIndex }
func (t *syntaxIndexedToken) SetTokenIndex(index int) { t.tokenIndex = index }
func (t *syntaxIndexedToken) GetInputStream() antlr.CharStream {
	return t.owner.syntaxCursor.source.fullInput
}
func (t *syntaxIndexedToken) GetTokenSource() antlr.TokenSource { return t.owner }
func (t *syntaxIndexedToken) GetSource() *antlr.TokenSourceCharStreamPair {
	return t.owner.syntaxCursor.sourcePair
}
func (t *syntaxIndexedToken) String() string {
	return fmt.Sprintf("[@%d,%d:%d=%q,<%d>,channel=%d,%d:%d]", t.tokenIndex, t.start, t.stop, t.text, t.GetTokenType(), t.channel, t.line, t.col)
}

var _ antlr.CharStream = (*nativeSyntaxCursor)(nil)
var _ antlr.Token = (*syntaxIndexedToken)(nil)
var _ antlr.ErrorListener = (*mappedSyntaxErrorListener)(nil)
