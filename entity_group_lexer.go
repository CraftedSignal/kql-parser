package kql

import "github.com/antlr4-go/antlr/v4"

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
		if entityGroupBindingIdentifier(kind) {
			state.entityGroupPrefix = 2
		} else if kind == KQLLexerLET {
			state.entityGroupPrefix = 1
		} else {
			state.entityGroupPrefix = 0
		}
	case 2:
		if kind == KQLLexerASSIGN {
			state.entityGroupPrefix = 3
		} else if kind == KQLLexerLET {
			state.entityGroupPrefix = 1
		} else {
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
