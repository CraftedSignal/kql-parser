package kql

import "github.com/antlr4-go/antlr/v4"

// A successfully parsed parenthesized pipeline proves which keyword tokens are
// syntax even when an outer postfix makes the whole source opaque. Failed
// fragments and capped optional probes supply no evidence: their tokens remain
// possible references, preserving uncertainty without inferring dependencies.
// Identifier terminals never become syntax here.
func opaqueLetSyntaxTokens(tokens []antlr.Token, candidates map[int]bool, budget *parseBudget) (syntax map[int]bool) {
	// Proof is optional and reuses authored tokens. Reserve normal extraction's
	// work allowance; exhausting this smaller proof allowance leaves roles unknown.
	budget.check()
	workRoom := budget.limits.maxWork/2 - budget.work
	if workRoom <= 0 {
		return nil
	}
	limits := budget.limits
	limits.maxWork = min(100000, workRoom/4)
	if limits.maxWork == 0 {
		return nil
	}
	probe := &parseBudget{ctx: budget.ctx, limits: limits}
	defer func() {
		value := recover()
		budget.reserveWork(probe.work)
		budget.reserveMetadata(probe.metadataItems, probe.metadataBytes)
		budget.check()
		if value != nil {
			if abort, ok := value.(budgetAbort); ok && abort.err.Error() == "parser limit exceeded: work budget" {
				syntax = nil
				return
			}
			panic(value)
		}
	}()
	return opaqueLetSyntaxTokensProbe(tokens, candidates, probe)
}

// Token streams assign local indices while filling. Wrappers keep those writes
// local while retaining the authored tokens' source offsets and spellings.
type opaqueLetProbeToken struct {
	antlr.Token
	index int
}

func (t *opaqueLetProbeToken) GetTokenIndex() int      { return t.index }
func (t *opaqueLetProbeToken) SetTokenIndex(index int) { t.index = index }

type opaqueLetProbeLexer struct {
	antlr.Lexer
	tokens []antlr.Token
	eof    antlr.Token
	at     int
	budget *parseBudget
}

func (l *opaqueLetProbeLexer) NextToken() antlr.Token {
	l.budget.step()
	token := l.eof
	if l.at < len(l.tokens) {
		token = l.tokens[l.at]
		l.at++
	}
	l.budget.reserveWork(1)
	return &opaqueLetProbeToken{Token: token, index: -1}
}

func parseOpaqueLetTokens(tokens []antlr.Token, eof antlr.Token, scalar bool, budget *parseBudget) antlr.Tree {
	budget.reserveWork(len(tokens) + 1)
	lexer := &opaqueLetProbeLexer{Lexer: NewKQLLexer(antlr.NewInputStream("")), tokens: tokens, eof: eof, budget: budget}
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	errors := &errorListener{budget: budget}
	parser.AddErrorListener(errors)
	var tree antlr.Tree
	if scalar {
		tree = parser.Expression()
	} else {
		tree = parser.Query()
	}
	if len(errors.errors) > 0 || stream.LA(1) != antlr.TokenEOF {
		return nil
	}
	return tree
}

func opaqueLetSyntaxTokensProbe(tokens []antlr.Token, candidates map[int]bool, budget *parseBudget) map[int]bool {
	syntax := make(map[int]bool)
	collect := func(tree antlr.Tree) {
		var visit func(antlr.Tree, antlr.Tree)
		visit = func(tree, parent antlr.Tree) {
			budget.step()
			if terminal, ok := tree.(antlr.TerminalNode); ok {
				if terminal.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
					return
				}
				switch parent.(type) {
				case *IdentifierContext, *LiteralContext, *BooleanLiteralContext:
					return
				}
				budget.reserveWork(1)
				syntax[terminal.GetSymbol().GetStart()] = true
				return
			}
			for _, child := range tree.GetChildren() {
				visit(child, tree)
			}
		}
		visit(tree, nil)
	}
	eof := tokens[len(tokens)-1]
	var opens [][2]int
	var scopes [][2]int
	pipeCount := 0
	for at, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			opens = appendTemporary(opens, budget, [2]int{at, pipeCount})
		case KQLLexerPIPE:
			pipeCount++
		case KQLLexerRPAREN:
			if len(opens) == 0 {
				continue
			}
			entry := opens[len(opens)-1]
			opens = opens[:len(opens)-1]
			if pipeCount != entry[1] {
				scopes = appendTemporary(scopes, budget, [2]int{entry[0], at})
			}
		}
	}
	attempted := make(map[int]bool)
	// Inner scopes are recorded first. A collision is proved in its smallest
	// containing pipeline, then never retried in overlapping ancestors.
	for _, scope := range scopes {
		budget.step()
		open, at := scope[0], scope[1]
		needed := false
		for candidate := range candidates {
			budget.step()
			if candidate > open && candidate < at && !attempted[candidate] {
				budget.reserveWork(1)
				attempted[candidate] = true
				needed = true
			}
		}
		if needed {
			if tree := parseOpaqueLetTokens(tokens[open+1:at], eof, false, budget); tree != nil {
				collect(tree)
			}
		}
	}
	for candidate := range candidates {
		budget.step()
		if !attempted[candidate] {
			if tree := parseOpaqueLetTokens(tokens, eof, true, budget); tree != nil {
				collect(tree)
			} else {
				// A whole function-shaped RHS is not a scalar expression. A
				// complete parse of its original body proves body roles only;
				// neither the formal header nor failed fragments supply proof.
				var visible []antlr.Token
				for _, token := range tokens {
					budget.step()
					if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
						visible = appendTemporary(visible, budget, token)
					}
				}
				_, close, bodyClose, shaped := tabularFunctionShape(visible, budget)
				if shaped && bodyClose == len(visible)-1 && close+1 < bodyClose && visible[close+1].GetTokenType() == KQLLexerLBRACE {
					if tree := parseOpaqueLetTokens(visible[close+2:bodyClose], eof, false, budget); tree != nil {
						collect(tree)
					}
				}
			}
			break
		}
	}

	return syntax
}
