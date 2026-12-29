package kql

import (
	"context"
	"errors"
	"fmt"

	"github.com/antlr4-go/antlr/v4"
)

// ErrInvalidSyntax reports that the native KQL parser could not parse the
// complete input without recovering from a syntax error.
var ErrInvalidSyntax = errors.New("invalid KQL syntax")

// ErrSyntaxResource reports that parsing or walking exceeded a native parser
// resource bound or its context was canceled or reached its deadline.
var ErrSyntaxResource = errors.New("KQL syntax resource failure")

// WalkSyntaxContext parses query with the native KQL grammar and synchronously
// walks its typed parse tree while sharing one bounded parse budget. Node and
// token values are borrowed and must not be retained or mutated after a
// callback. Callbacks may observe a prefix before an error; discard derived
// results whenever this function returns an error. This API makes no semantic,
// binding, completeness, or backend-execution claim.
func WalkSyntaxContext(ctx context.Context, query string, listener KQLParserListener) error {
	return walkSyntaxContext(ctx, query, listener, defaultParseLimits())
}

func walkSyntaxContext(ctx context.Context, query string, listener KQLParserListener, limits parseLimits) error {
	if listener == nil {
		return errors.New("KQL syntax listener must not be nil")
	}
	budget, cancel := newParseBudget(ctx, limits)
	defer cancel()

	var root IQueryContext
	if err := runSyntaxParse(query, budget, &root); err != nil {
		return err
	}
	if root == nil {
		return ErrInvalidSyntax
	}
	return (&syntaxWalkListener{KQLParserListener: listener, budget: budget}).walk(root)
}

// runSyntaxParse owns native parser recovery. Listener callbacks run outside
// this recovery boundary so a caller panic always remains caller-owned.
func runSyntaxParse(query string, budget *parseBudget, root *IQueryContext) (err error) {
	defer func() {
		if value := recover(); value != nil {
			if abort, ok := value.(budgetAbort); ok {
				err = classifySyntaxBudgetError(abort.err)
				return
			}
			err = parseFailure(value)
		}
	}()
	rejectInvalidUTF8(query, budget)
	*root = parseKQLQueryMode(query, budget, true)
	return nil
}

type syntaxWalkListener struct {
	KQLParserListener
	budget *parseBudget
}

func (l *syntaxWalkListener) walk(root IQueryContext) (err error) {
	defer func() {
		if value := recover(); value != nil {
			if abort, ok := value.(budgetAbort); ok {
				err = classifySyntaxBudgetError(abort.err)
				return
			}
			panic(value)
		}
	}()
	l.budget.check()
	antlr.ParseTreeWalkerDefault.Walk(l, root)
	l.budget.check()
	return nil
}

func classifySyntaxBudgetError(cause error) error {
	if errors.Is(cause, errInvalidUTF8) {
		return fmt.Errorf("%w: %w", ErrInvalidSyntax, cause)
	}
	return fmt.Errorf("%w: %w", ErrSyntaxResource, cause)
}

func (l *syntaxWalkListener) EnterEveryRule(ctx antlr.ParserRuleContext) {
	l.budget.step()
	l.KQLParserListener.EnterEveryRule(ctx)
	l.budget.check()
}

func (l *syntaxWalkListener) ExitEveryRule(ctx antlr.ParserRuleContext) {
	l.budget.step()
	l.KQLParserListener.ExitEveryRule(ctx)
	l.budget.check()
}

func (l *syntaxWalkListener) VisitTerminal(node antlr.TerminalNode) {
	l.budget.step()
	l.KQLParserListener.VisitTerminal(node)
	l.budget.check()
}

func (l *syntaxWalkListener) VisitErrorNode(node antlr.ErrorNode) {
	l.budget.step()
	l.KQLParserListener.VisitErrorNode(node)
	l.budget.check()
}

var _ KQLParserListener = (*syntaxWalkListener)(nil)
