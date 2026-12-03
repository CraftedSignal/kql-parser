package kql

import (
	"errors"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

type syntaxDiagnostic struct {
	line, column int
	predicate    bool
}

// A recovered predicate is useful for inventory, but cannot establish Boolean
// truth. Only errors clearly inside a later non-filter stage are independent
// of the earlier predicate; missing or unrecognized locations fail closed.
func syntaxErrorsAffectPredicate(tokens []antlr.Token, lexer, parser *errorListener, budget *parseBudget) bool {
	for _, listener := range []*errorListener{lexer, parser} {
		if len(listener.errors) != len(listener.diagnostics) {
			return true
		}
		for _, diagnostic := range listener.diagnostics {
			budget.step()
			if diagnostic.predicate || diagnostic.line < 1 || diagnostic.column < 0 {
				return true
			}
			stage := ""
			seenPredicate := false
			awaitingOperator := false
			type scopeState struct {
				stage                           string
				seenPredicate, awaitingOperator bool
				closing                         string
			}
			var scopes []scopeState
			for _, token := range tokens {
				budget.step()
				if token.GetLine() > diagnostic.line || token.GetLine() == diagnostic.line && token.GetColumn() >= diagnostic.column {
					// Recovery can stop before authored downstream stages. Only
					// a final-stage diagnostic can leave an earlier predicate
					// authoritative without proving those stages were parsed.
					if token.GetChannel() == antlr.TokenDefaultChannel && token.GetText() == "|" {
						return true
					}
					continue
				}
				if token.GetChannel() != antlr.TokenDefaultChannel {
					continue
				}
				switch token.GetText() {
				case "(", "[", "{":
					closing := map[string]string{"(": ")", "[": "]", "{": "}"}[token.GetText()]
					scopes = append(scopes, scopeState{stage, seenPredicate, awaitingOperator, closing})
					stage, seenPredicate, awaitingOperator = "", false, false
					continue
				case ")", "]", "}":
					if len(scopes) == 0 || scopes[len(scopes)-1].closing != token.GetText() {
						return true
					}
					previous := scopes[len(scopes)-1]
					scopes = scopes[:len(scopes)-1]
					stage, seenPredicate, awaitingOperator = previous.stage, previous.seenPredicate, previous.awaitingOperator
					continue
				}
				if awaitingOperator {
					stage = strings.ToLower(token.GetText())
					if stage == "where" || stage == "filter" || stage == "search" {
						seenPredicate = true
					}
					awaitingOperator = false
				}
				if token.GetText() == "|" {
					awaitingOperator = true
					stage = ""
				}
			}
			for _, scope := range scopes {
				if scope.stage == "where" || scope.stage == "filter" || scope.stage == "search" {
					return true
				}
			}
			if !seenPredicate {
				return true
			}
			switch stage {
			case "project", "project-away", "project-keep", "project-rename", "project-reorder", "extend", "summarize", "sort", "order", "take", "limit", "top", "distinct", "count", "render":
				// These operators do not own a filter predicate. Nested subquery
				// filters reset stage at their own pipe, and are conservatively caught.
			default:
				return true
			}
		}
	}
	return false
}

// predicateSyntaxError retains diagnostic text across the bounded parse abort.
type predicateSyntaxError struct{ error }

func isPredicateSyntaxError(err error) bool {
	var target predicateSyntaxError
	return errors.As(err, &target)
}
