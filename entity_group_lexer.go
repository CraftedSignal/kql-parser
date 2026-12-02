package kql

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// statefulKQLLexer keeps the lexical context on the lexer instance. The ANTLR
// runtime's Virt hook is already used for virtual Emit calls; embedding the
// generated lexer preserves that behavior while avoiding package-global state.
type statefulKQLLexer struct {
	*KQLLexer
	entityGroupPrefix  uint8
	entityGroupPending bool
}

func (l *KQLLexer) stateful() *statefulKQLLexer {
	if state, ok := l.Virt.(*statefulKQLLexer); ok {
		return state
	}
	state := &statefulKQLLexer{KQLLexer: l}
	l.Virt = state
	return state
}

func (l *KQLLexer) NextToken() antlr.Token {
	state := l.stateful()
	if state.entityGroupPending {
		state.entityGroupPending = false
		if entityGroupOpeningFollows(l.GetInputStream()) {
			l.SetMode(KQLLexerENTITY_GROUP_CONTEXT)
		}
	}
	token := l.BaseLexer.NextToken()
	state.observeEntityGroupPrefix(token)
	return token
}

func (l *KQLLexer) Reset() {
	state := l.stateful()
	state.entityGroupPrefix = 0
	state.entityGroupPending = false
	l.BaseLexer.Reset()
}

func (l *KQLLexer) SetInputStream(input antlr.CharStream) {
	state := l.stateful()
	state.entityGroupPrefix = 0
	state.entityGroupPending = false
	l.BaseLexer.SetInputStream(input)
}

func (state *statefulKQLLexer) observeEntityGroupPrefix(token antlr.Token) {
	if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
		return
	}
	kind := token.GetTokenType()
	switch state.entityGroupPrefix {
	case 0:
		if kind == KQLLexerLET {
			state.entityGroupPrefix = 1
		}
	case 1:
		switch {
		case entityGroupBindingIdentifier(kind):
			state.entityGroupPrefix = 2
		case kind == KQLLexerLET:
			state.entityGroupPrefix = 1
		default:
			state.entityGroupPrefix = 0
		}
	case 2:
		switch kind {
		case KQLLexerASSIGN:
			state.entityGroupPrefix = 3
		case KQLLexerLET:
			state.entityGroupPrefix = 1
		default:
			state.entityGroupPrefix = 0
		}
	case 3:
		state.entityGroupPrefix = 0
		state.entityGroupPending = kind == KQLLexerIDENTIFIER && token.GetText() == "entity_group"
	}
}

func entityGroupBindingIdentifier(kind int) bool {
	switch kind {
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER, KQLLexerINT_NUMBER,
		KQLLexerWHERE, KQLLexerPROJECT, KQLLexerEXTEND, KQLLexerSUMMARIZE,
		KQLLexerSORT, KQLLexerTOP, KQLLexerTAKE, KQLLexerJOIN, KQLLexerUNION,
		KQLLexerLOOKUP, KQLLexerCOUNT, KQLLexerDISTINCT, KQLLexerSEARCH,
		KQLLexerPARSE, KQLLexerEVALUATE, KQLLexerRENDER, KQLLexerLET,
		KQLLexerSET, KQLLexerAS, KQLLexerBY, KQLLexerON, KQLLexerWITH,
		KQLLexerOF, KQLLexerDEFAULT, KQLLexerSTEP, KQLLexerRANGE,
		KQLLexerTRUE, KQLLexerFALSE, KQLLexerTYPE_STRING, KQLLexerTYPE_INT,
		KQLLexerTYPE_LONG, KQLLexerTYPE_BOOL, KQLLexerTYPE_DATETIME,
		KQLLexerTYPE_TIMESPAN, KQLLexerTYPE_DYNAMIC, KQLLexerTYPE_REAL,
		KQLLexerTYPE_DOUBLE, KQLLexerTYPE_DECIMAL, KQLLexerTYPE_GUID,
		KQLLexerKIND, KQLLexerFROM, KQLLexerTO, KQLLexerINNER, KQLLexerOUTER,
		KQLLexerLEFT, KQLLexerRIGHT:
		return true
	default:
		return false
	}
}

// entityGroupOpeningFollows looks through only lexer trivia after the exact
// `let name = entity_group` token sequence. Each LA call passes through the
// same budgetCharStream used by preflight, so long comments remain budgeted.
func entityGroupOpeningFollows(input antlr.CharStream) bool {
	for offset := 1; ; {
		value := input.LA(offset)
		switch value {
		case ' ', '\t', '\r', '\n', '\f':
			offset++
		case '/':
			next := input.LA(offset + 1)
			if next == '/' {
				offset += 2
				for value = input.LA(offset); value != antlr.TokenEOF && value != '\r' && value != '\n'; value = input.LA(offset) {
					offset++
				}
			} else if next == '*' {
				offset += 2
				for {
					value = input.LA(offset)
					if value == antlr.TokenEOF {
						return false
					}
					if value == '*' && input.LA(offset+1) == '/' {
						offset += 2
						break
					}
					offset++
				}
			} else {
				return false
			}
		case '[':
			return true
		default:
			return false
		}
	}
}

// validEntityGroupDeclarations checks only declarations that the contextual
// lexer identified. It reuses their original tokens and spans, so this check
// does not invent a second lexical interpretation of the authored source.
func validEntityGroupDeclarations(tokens []antlr.Token, budget *parseBudget) bool {
	for at, token := range tokens {
		budget.step()
		if token.GetTokenType() != KQLLexerENTITY_GROUP_OPEN {
			continue
		}
		nameAt := at - 1
		for nameAt >= 0 && tokens[nameAt].GetChannel() != antlr.TokenDefaultChannel {
			budget.step()
			nameAt--
		}
		if nameAt < 0 || tokens[nameAt].GetTokenType() != KQLLexerIDENTIFIER || tokens[nameAt].GetText() != "entity_group" {
			return false
		}
		depth := 0
		closeAt := -1
		for i := at; i < len(tokens); i++ {
			budget.step()
			current := tokens[i]
			if current.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch current.GetTokenType() {
			case KQLLexerENTITY_GROUP_OPEN, KQLLexerLBRACKET:
				depth++
			case KQLLexerRBRACKET:
				depth--
				if depth == 0 {
					closeAt = i
				}
			}
			if closeAt >= 0 || current.GetTokenType() == antlr.TokenEOF {
				break
			}
		}
		if closeAt < 0 {
			return false
		}
		after := closeAt + 1
		for after < len(tokens) && tokens[after].GetChannel() != antlr.TokenDefaultChannel {
			budget.step()
			after++
		}
		if after < len(tokens) {
			next := tokens[after].GetTokenType()
			if next != KQLLexerSEMICOLON && next != KQLLexerRBRACE && next != antlr.TokenEOF {
				return false
			}
		}
		declaration := append([]antlr.Token(nil), tokens[nameAt:closeAt+1]...)
		declaration = append(declaration, tokens[len(tokens)-1])
		budget.reserveWork(len(declaration))
		if parseEntityGroupTokens(declaration, budget) == nil {
			return false
		}
	}
	return true
}

func parseEntityGroupTokens(tokens []antlr.Token, budget *parseBudget) antlr.Tree {
	lexer := &opaqueLetProbeLexer{Lexer: NewKQLLexer(antlr.NewInputStream("")), tokens: tokens[:len(tokens)-1], eof: tokens[len(tokens)-1], budget: budget}
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	errors := &errorListener{budget: budget}
	parser.AddErrorListener(errors)
	tree := parser.EntityGroupDeclaration()
	if len(errors.errors) != 0 || stream.LA(1) != antlr.TokenEOF {
		return nil
	}
	return tree
}

// validKustoDynamicLiteral checks the JSON-like constant structure inside
// Kusto's single-token dynamic(...) literal, including typed scalar extensions.
func validKustoDynamicLiteral(raw string, budget *parseBudget) bool {
	if budget != nil {
		budget.reserveWork(len(raw))
	}
	return validKustoDynamicLiteralSourceCharged(raw, budget)
}

func validKustoDynamicLiteralSourceCharged(raw string, budget *parseBudget) bool {
	const name = "dynamic"
	if len(raw) < len(name)+2 || raw[:len(name)] != name || raw[len(raw)-1] != ')' {
		return false
	}
	parser := kustoDynamicLiteralParser{source: raw[len(name) : len(raw)-1], budget: budget}
	parser.skipSpace()
	if parser.pos >= len(parser.source) || parser.source[parser.pos] != '(' {
		return false
	}
	parser.pos++
	if !parser.value() {
		return false
	}
	parser.skipSpace()
	return parser.pos == len(parser.source)
}

type kustoDynamicLiteralParser struct {
	source string
	pos    int
	budget *parseBudget
	depth  int
}

func (p *kustoDynamicLiteralParser) step() {
	if p.budget != nil {
		p.budget.step()
	}
}

func (p *kustoDynamicLiteralParser) skipSpace() {
	for p.pos < len(p.source) {
		if p.source[p.pos] == '/' && p.pos+1 < len(p.source) {
			if p.source[p.pos+1] == '/' {
				p.pos += 2
				for p.pos < len(p.source) && p.source[p.pos] != '\r' && p.source[p.pos] != '\n' {
					p.step()
					p.pos++
				}
				continue
			}
			if p.source[p.pos+1] == '*' {
				p.pos += 2
				for p.pos+1 < len(p.source) && (p.source[p.pos] != '*' || p.source[p.pos+1] != '/') {
					p.step()
					p.pos++
				}
				if p.pos+1 >= len(p.source) {
					return
				}
				p.pos += 2
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(p.source[p.pos:])
		if !strings.ContainsRune(" \t\r\n\f\v", r) && !isKustoUnicodeSpace(r) {
			break
		}
		p.step()
		p.pos += size
	}
}

func (p *kustoDynamicLiteralParser) value() bool {
	if p.depth >= 128 {
		return false
	}
	p.depth++
	defer func() { p.depth-- }()
	p.skipSpace()
	if p.pos >= len(p.source) {
		return false
	}
	p.step()
	switch p.source[p.pos] {
	case '[', '{':
		return p.container(p.source[p.pos])
	case 39, '"', '`':
		return p.stringValue()
	case '@':
		return p.stringValue()
	case 'h', 'H':
		if p.pos+1 < len(p.source) && (p.source[p.pos+1] == 39 || p.source[p.pos+1] == '"' || p.source[p.pos+1] == '@') {
			return p.stringValue()
		}
	}
	start := p.pos
	for p.pos < len(p.source) && !strings.ContainsRune(" \t\r\n\f,[]{}):(", rune(p.source[p.pos])) {
		p.step()
		p.pos++
	}
	if p.pos == start {
		return false
	}
	atom := p.source[start:p.pos]
	if atom == "-" {
		p.skipSpace()
		numberStart := p.pos
		for p.pos < len(p.source) && !strings.ContainsRune(" \t\r\n\f\v,[]{}):(", rune(p.source[p.pos])) {
			p.step()
			p.pos++
		}
		atom = "-" + p.source[numberStart:p.pos]
	}
	if strings.EqualFold(atom, "true") || strings.EqualFold(atom, "false") || atom == "null" || kustoDynamicNumber.MatchString(atom) {
		return true
	}
	if p.pos < len(p.source) && p.source[p.pos] == '(' && strings.EqualFold(atom, "dynamic") {
		p.pos++
		if !p.value() {
			return false
		}
		p.skipSpace()
		if p.pos >= len(p.source) || p.source[p.pos] != ')' {
			return false
		}
		p.pos++
		return true
	}
	if p.pos < len(p.source) && p.source[p.pos] == '(' && dynamicScalarType(atom) {
		return p.typedScalar()
	}
	return false
}

func dynamicScalarType(name string) bool {
	switch name {
	case "bool", "datetime", "decimal", "double", "guid", "long", "real", "timespan":
		return true
	default:
		return false
	}
}

var kustoDynamicNumber = regexp.MustCompile(`^(?:-?(?:0[xX][0-9a-fA-F]+|[0-9]+(?:\.[0-9]*)?(?:[eE][+-]?[0-9]+)?|[0-9]+[eE][+-]?[0-9]+)|[0-9]+(?:\.[0-9]*)?m)$`)

func isKustoUnicodeSpace(r rune) bool {
	return r == '\u00a0' || r == '\u1680' || r >= '\u2000' && r <= '\u200a' || r == '\u202f' || r == '\u205f' || r == '\u3000'
}

func (p *kustoDynamicLiteralParser) stringValue() bool {
	end := dynamicStringEnd(p.source, p.pos)
	if end < 0 {
		return false
	}
	p.pos = end
	// Kusto permits adjacent string literals as a single string value.
	for p.pos < len(p.source) {
		p.skipSpace()
		if !isDynamicStringStart(p.source, p.pos) {
			break
		}
		end = dynamicStringEnd(p.source, p.pos)
		if end < 0 {
			return false
		}
		p.pos = end
	}
	return true
}

func isDynamicStringStart(source string, pos int) bool {
	if pos < 0 || pos >= len(source) {
		return false
	}
	switch source[pos] {
	case '\'', '"', '`', '@':
		return true
	case 'h', 'H':
		return pos+1 < len(source) && (source[pos+1] == '\'' || source[pos+1] == '"' || source[pos+1] == '@')
	default:
		return false
	}
}

func (p *kustoDynamicLiteralParser) typedScalar() bool {
	p.pos++ // opening parenthesis
	depth := 1
	for p.pos < len(p.source) {
		p.step()
		if isStringLiteralStart(p.source, p.pos) {
			end := dynamicStringEnd(p.source, p.pos)
			if end < 0 {
				return false
			}
			p.pos = end
			continue
		}
		switch p.source[p.pos] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				p.pos++
				return true
			}
		}
		p.pos++
	}
	return false
}

func dynamicStringEnd(source string, start int) int {
	if start < 0 || start >= len(source) {
		return -1
	}
	if strings.HasPrefix(source[start:], "```") || strings.HasPrefix(source[start:], `"""`) {
		return stringLiteralEnd(source, start)
	}
	i := start
	if source[i] == 'h' || source[i] == 'H' {
		i++
	}
	verbatim := false
	if i < len(source) && source[i] == '@' {
		verbatim = true
		i++
	}
	if i >= len(source) || source[i] != '\'' && source[i] != '"' {
		return -1
	}
	quote := source[i]
	for at := i + 1; at < len(source); at++ {
		if verbatim && source[at] == quote && at+1 < len(source) && source[at+1] == quote {
			at++
			continue
		}
		if !verbatim && source[at] == '\\' {
			if at+1 >= len(source) || !validKustoEscape(source, at+1) {
				return -1
			}
			at = escapeEnd(source, at+1)
			continue
		}
		if source[at] == quote {
			return at + 1
		}
	}
	return -1
}

func validKustoEscape(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	switch s[i] {
	case '\\', '\'', '"', 'a', 'b', 'f', 'n', 'r', 't', 'v':
		return true
	case 'x':
		return hasHex(s, i+1, 2)
	case 'u':
		return hasHex(s, i+1, 4)
	case 'U':
		return hasHex(s, i+1, 8)
	case '0', '1', '2', '3', '4', '5', '6', '7':
		j := i
		for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
			j++
		}
		return true
	default:
		return false
	}
}
func escapeEnd(s string, i int) int {
	if s[i] == 'x' {
		return i + 2
	}
	if s[i] == 'u' {
		return i + 4
	}
	if s[i] == 'U' {
		return i + 8
	}
	if s[i] >= '0' && s[i] <= '7' {
		j := i
		for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
			j++
		}
		return j - 1
	}
	return i
}
func hasHex(s string, i, count int) bool {
	if i+count > len(s) {
		return false
	}
	for _, c := range s[i : i+count] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func (p *kustoDynamicLiteralParser) container(open byte) bool {
	close := byte(']')
	object := open == '{'
	if object {
		close = '}'
	}
	p.pos++
	p.skipSpace()
	if p.pos < len(p.source) && p.source[p.pos] == close {
		p.pos++
		return true
	}
	for {
		if object {
			keyStart := p.pos
			if !isDynamicStringStart(p.source, keyStart) || !p.stringValue() {
				return false
			}
			p.skipSpace()
			if p.pos >= len(p.source) || p.source[p.pos] != ':' {
				return false
			}
			p.pos++
		}
		if !p.value() {
			return false
		}
		p.skipSpace()
		if p.pos < len(p.source) && p.source[p.pos] == close {
			p.pos++
			return true
		}
		if p.pos >= len(p.source) || p.source[p.pos] != ',' {
			return false
		}
		p.pos++
		p.skipSpace()
		if p.pos >= len(p.source) || p.source[p.pos] == close {
			return false
		}
	}
}
