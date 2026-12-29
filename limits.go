package kql

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// Limits are copied into each call and shared by its recursive subqueries.
// They bound accepted input and cooperative work, not ANTLR's peak memory or
// wall-clock time between token-stream callbacks.
type parseLimits struct {
	maxInputBytes    int
	maxNestingDepth  int
	maxTokens        int
	maxWork          int
	maxOutputItems   int
	maxMetadataItems int
	maxMetadataBytes int
}

func defaultParseLimits() parseLimits {
	return parseLimits{128 << 10, 16, 4096, 1000000, 4096, 4096, 1 << 20}
}

type parseBudget struct {
	includeLetDeclarations       bool
	ctx                          context.Context
	limits                       parseLimits
	work, tokens, output         int
	metadataItems, metadataBytes int
}

type budgetAbort struct{ err error }

var errInvalidUTF8 = errors.New("query is not valid UTF-8")

func newParseBudget(ctx context.Context, limits parseLimits) (*parseBudget, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, MaxParseTime)
	return &parseBudget{ctx: ctx, limits: limits}, cancel
}

func parseFailure(value any) error {
	if abort, ok := value.(budgetAbort); ok {
		return abort.err
	}
	return fmt.Errorf("parser panic: %v", value)
}

func (b *parseBudget) reject(reason string) {
	panic(budgetAbort{fmt.Errorf("parser limit exceeded: %s", reason)})
}

func (b *parseBudget) check() {
	if b == nil {
		return
	}
	if err := b.ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("parser timeout: %w", err)
		}
		panic(budgetAbort{err})
	}
}

func (b *parseBudget) step() { b.reserveWork(1) }

// Reserve cooperative work before the operation. Temporary backing owners charge
// the full new capacity, including replacements, without refunds. This bounds
// cumulative guarded slot allocation and copying using the existing shared work
// allowance; retained output and metadata remain charged by their own owners.
func (b *parseBudget) reserveWork(units int) {
	if b == nil {
		return
	}
	b.check()
	if units < 0 || units > b.limits.maxWork-b.work {
		b.reject("work budget")
	}
	b.work += units
}

func (b *parseBudget) input(query string) {
	if b == nil {
		return
	}
	b.check()
	if len(query) > b.limits.maxInputBytes {
		b.reject("input bytes")
	}
}

func rejectInvalidUTF8(query string, budget *parseBudget) {
	budget.input(query)
	if !utf8.ValidString(query) {
		panic(budgetAbort{errInvalidUTF8})
	}
}

func (b *parseBudget) reserveOutput(items int) {
	if b == nil {
		return
	}
	b.check()
	if items > b.limits.maxOutputItems-b.output {
		b.reject("output items")
	}
	b.output += items
}

// Reserve the entire new backing array before allocation, including spare
// capacity. Fall back to exact capacity when geometric growth would not fit.
func appendTemporary[T any](values []T, budget *parseBudget, additions ...T) []T {
	if len(additions) > cap(values)-len(values) {
		maxInt := int(^uint(0) >> 1)
		if len(additions) > maxInt-len(values) {
			budget.reject("work budget")
		}
		required := len(values) + len(additions)
		capacity := required
		if cap(values) <= maxInt/2 {
			capacity = max(required, 2*cap(values))
		}
		if budget != nil && capacity > budget.limits.maxWork-budget.work {
			capacity = required
		}
		budget.reserveWork(capacity)
		grown := make([]T, len(values), capacity)
		copy(grown, values)
		values = grown
	}
	return append(values, additions...)
}

// Additive provenance has one request-shared allowance, independent of the
// legacy operand/condition output units. Both dimensions are reserved before
// growth, including every owned recursive and semantic copy.
func (b *parseBudget) reserveMetadata(items, textBytes int) {
	if b == nil {
		return
	}
	b.check()
	if items < 0 || items > b.limits.maxMetadataItems-b.metadataItems {
		b.reject("metadata items")
	}
	if textBytes < 0 || textBytes > b.limits.maxMetadataBytes-b.metadataBytes {
		b.reject("metadata bytes")
	}
	b.metadataItems += items
	b.metadataBytes += textBytes
}

// Sum string lengths using bounded subtraction so even a collection of large
// strings cannot wrap before the atomic two-dimensional reservation.
func (b *parseBudget) reserveMetadataStrings(items int, values ...string) {
	if b == nil {
		return
	}
	b.check()
	textBytes := 0
	for _, value := range values {
		if len(value) > b.limits.maxMetadataBytes-textBytes {
			b.reject("metadata bytes")
		}
		textBytes += len(value)
	}
	b.reserveMetadata(items, textBytes)
}

func (b *parseBudget) outputSize(items int) {
	if b != nil && items > b.limits.maxOutputItems {
		b.reject("output items")
	}
	b.check()
}

// Stop before token-buffer growth. Complete preflight precedes parser.Query,
// so excessive nesting never reaches adaptive prediction. The real lexer
// keeps literal, identifier, regex and comment delimiters out of this count.
type budgetLexer struct {
	source                        string
	complete, hasQuotedIdentifier bool
	antlr.Lexer
	budget            *parseBudget
	charge            bool
	selectorInventory *kqlSelectorPreflight
	constructorTokens *constructorTokenState
	tokens            int
	delimiters        []int
	syntaxIndex       bool
	syntaxCursor      *syntaxTokenCursor
}

func (l *budgetLexer) GetInputStream() antlr.CharStream {
	if l.syntaxIndex && l.syntaxCursor != nil {
		return l.syntaxCursor.source.fullInput
	}
	if l.Lexer == nil {
		return nil
	}
	return l.Lexer.GetInputStream()
}

func (l *budgetLexer) NextToken() antlr.Token {
	l.budget.step()
	token := l.nextSyntaxIndexToken()
	if l.syntaxIndex {
		if l.syntaxCursor.sourcePair == nil {
			l.syntaxCursor.sourcePair = token.GetSource()
		}
	}
	kind := token.GetTokenType()
	if l.syntaxIndex {
		l.syntaxCursor.roles.observePublished(token, l.budget)
	} else if l.selectorInventory != nil {
		l.selectorInventory.observe(token, l.budget)
	}
	if kind == antlr.TokenEOF {
		l.complete = true
		return token
	}
	l.checkTokenCapacity()
	if kind == KQLLexerQUOTED_IDENTIFIER {
		l.hasQuotedIdentifier = true
	}
	l.tokens++
	if l.charge {
		if l.budget.tokens >= l.budget.limits.maxTokens {
			l.budget.reject("token count")
		}
		l.budget.tokens++
	}

	var allowed bool
	l.delimiters, allowed = advanceKQLDelimiter(l.delimiters, kind, l.budget)
	if !allowed {
		l.budget.reject("nesting depth")
	}

	return token
}

func (l *budgetLexer) checkTokenCapacity() {
	if l.tokens >= l.budget.limits.maxTokens || l.charge && l.budget.tokens >= l.budget.limits.maxTokens {
		l.budget.reject("token count")
	}
}

// The lexer and newly extended source tokens share one resource delimiter owner.
// A false result leaves a bounded stack and does not classify row syntax.
func advanceKQLDelimiter(stack []int, kind int, budget *parseBudget) ([]int, bool) {
	switch kind {
	case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
		if len(stack) >= budget.limits.maxNestingDepth {
			return stack, false
		}
		stack = appendTemporary(stack, budget, kind)
	case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
		open := KQLLexerLPAREN
		if kind == KQLLexerRBRACKET {
			open = KQLLexerLBRACKET
		}
		if kind == KQLLexerRBRACE {
			open = KQLLexerLBRACE
		}
		if len(stack) > 0 && stack[len(stack)-1] == open {
			stack = stack[:len(stack)-1]
		}
	}
	return stack, true
}

type budgetCharStream struct {
	constructorExtents []constructorExtentProof
	authoredStream     *antlr.CommonTokenStream
	original           string
	sourceOwned        bool
	asciiView          bool
	antlr.CharStream
	budget *parseBudget
}

// Authored extraction has already rejected invalid UTF8. Equal byte/rune sizes
// then prove ASCII, allowing immutable slices without changing native bounds.
func (s *budgetCharStream) textView(start, stop int) (string, bool) {
	if !s.asciiView {
		return "", false
	}
	s.budget.check()
	size := s.Size()
	if stop >= size {
		stop = size - 1
	}
	if start >= size {
		return "", true
	}
	// Delegate invalid intervals to retain the native slice/panic behavior.
	if start < 0 || stop < start-1 {
		return "", false
	}
	return s.original[start : stop+1], true
}
func (s *budgetCharStream) GetText(start, stop int) string {
	if text, ok := s.textView(start, stop); ok {
		return text
	}
	return s.CharStream.GetText(start, stop)
}
func (s *budgetCharStream) GetTextFromInterval(interval antlr.Interval) string {
	if text, ok := s.textView(interval.Start, interval.Stop); ok {
		return text
	}
	return s.CharStream.GetTextFromInterval(interval)
}

func (s *budgetCharStream) LA(i int) int { s.budget.step(); return s.CharStream.LA(i) }
func (s *budgetCharStream) Consume()     { s.budget.step(); s.CharStream.Consume() }

type budgetTokenStream struct {
	*antlr.CommonTokenStream
	budget *parseBudget
}

func (s *budgetTokenStream) LA(i int) int         { s.budget.step(); return s.CommonTokenStream.LA(i) }
func (s *budgetTokenStream) LT(i int) antlr.Token { s.budget.step(); return s.CommonTokenStream.LT(i) }
func (s *budgetTokenStream) Consume()             { s.budget.step(); s.CommonTokenStream.Consume() }
func (s *budgetTokenStream) Get(i int) antlr.Token {
	s.budget.step()
	return s.CommonTokenStream.Get(i)
}

func preflight(query string, b *parseBudget, charge bool, listener *errorListener, inventories ...*kqlSelectorPreflight) *antlr.CommonTokenStream {
	return preflightMode(query, b, charge, listener, false, inventories...)
}
func preflightAuthoredSource(query string, b *parseBudget, charge bool, listener *errorListener, inventories ...*kqlSelectorPreflight) *antlr.CommonTokenStream {
	return preflightMode(query, b, charge, listener, true, inventories...)
}
func preflightMode(query string, b *parseBudget, charge bool, listener *errorListener, authored bool, inventories ...*kqlSelectorPreflight) *antlr.CommonTokenStream {
	return preflightConfigured(query, b, charge, listener, authored, false, inventories...)
}
func preflightConfigured(query string, b *parseBudget, charge bool, listener *errorListener, authored, syntaxIndex bool, inventories ...*kqlSelectorPreflight) *antlr.CommonTokenStream {
	b.input(query)
	var input antlr.CharStream
	var lexer *KQLLexer
	var syntaxSource *nativeSyntaxSource
	if syntaxIndex {
		syntaxSource = newNativeSyntaxSource(query, b)
		input = syntaxSource.fullInput
		lexer = NewKQLLexer(input)
	} else {
		budgeted := &budgetCharStream{CharStream: antlr.NewInputStream(query), budget: b, original: query, sourceOwned: true}
		budgeted.asciiView = authored && len(query) == budgeted.Size()
		input = budgeted
		lexer = NewKQLLexer(input)
	}
	lexer.RemoveErrorListeners()
	if listener != nil {
		lexer.AddErrorListener(listener)
	}
	limited := &budgetLexer{Lexer: lexer, budget: b, charge: charge, source: query, syntaxIndex: syntaxIndex}
	if syntaxIndex {
		limited.syntaxCursor = newSyntaxTokenCursor(syntaxSource, lexer, listener)
	}
	if authored {
		limited.constructorTokens = &constructorTokenState{lexer: lexer}
	}
	if !syntaxIndex && len(inventories) > 0 {
		limited.selectorInventory = inventories[0]
	}
	stream := antlr.NewCommonTokenStream(limited, antlr.TokenDefaultChannel)
	stream.Fill()
	if authored && !syntaxIndex {
		input.(*budgetCharStream).authoredStream = stream
	}
	stream.Seek(0)
	b.check()
	return stream
}

func (e *conditionExtractor) appendCondition(condition Condition) {
	e.budget.reserveOutput(1 + len(condition.Alternatives) + operandOutputCost(condition.RHS, e.budget))
	e.conditions = append(e.conditions, condition)
}

func (e *conditionExtractor) checkOutput() {
	e.budget.outputSize(len(e.conditions))
}

func (e *conditionExtractor) EnterEveryRule(_ antlr.ParserRuleContext) {
	e.budget.step()
	e.checkOutput()
}

// Internal syntax helpers accept an optional budget so direct parser-tree
// fixtures remain usable. Production calls always carry the request budget.
func suppliedBudget(budgets []*parseBudget) *parseBudget {
	if len(budgets) == 0 {
		return nil
	}
	return budgets[0]
}
