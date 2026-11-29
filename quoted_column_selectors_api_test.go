package kql_test

import (
	"testing"

	"github.com/antlr4-go/antlr/v4"

	kql "github.com/craftedsignal/kql-parser"
)

// The generated parser is exported. Quoted reorder items must keep the direct
// accessor and child shape that existed before list selectors gained quoting.
func TestQuotedSelectorPreservesReorderGetter(t *testing.T) {
	lexer := kql.NewKQLLexer(antlr.NewInputStream(`T | project-reorder ['A B'] desc`))
	parser := kql.NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	tree := parser.Query()
	found := 0
	var walk func(antlr.Tree)
	walk = func(node antlr.Tree) {
		if item, ok := node.(kql.IProjectReorderItemContext); ok {
			found++
			if item.QUOTED_IDENTIFIER() == nil || item.QUOTED_IDENTIFIER().GetText() != `['A B']` || item.IdentifierOrWildcard() != nil {
				t.Fatalf("quoted reorder getter/tree changed: %s", item.GetText())
			}
		}
		for _, child := range node.GetChildren() {
			walk(child)
		}
	}
	walk(tree)
	if found != 1 {
		t.Fatalf("quoted reorder item count=%d", found)
	}
}
