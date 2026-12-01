package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// Kusto reserves these words in ordinary scalar name references. Name
// declarations have different rules. Reference cases and the pinned Microsoft
// language-service version live in testdata/kusto_reference_syntax.json.
func isReservedScalarReference(name string) bool {
	switch name {
	case "where", "project", "union", "search", "set", "as", "by", "of", "print",
		"asc", "desc", "string", "int", "long", "datetime", "timespan", "dynamic",
		"real", "double", "decimal", "to":
		return true
	default:
		return false
	}
}

func reservedScalarReferenceDiagnostic(tree antlr.Tree, source *kqlMappedSource, budget *parseBudget) string {
	var owners *kqlSourceOwners
	var walk func(antlr.Tree) string
	walk = func(tree antlr.Tree) string {
		if tree == nil {
			return ""
		}
		budget.step()
		switch node := tree.(type) {
		case *PrimaryExpressionContext:
			if identifier := node.Identifier(); identifier != nil && isReservedScalarReference(identifier.GetText()) {
				return "reserved keyword reference requires quoting"
			}
		case *PostfixOperatorContext:
			if identifier := node.Identifier(); identifier != nil && isReservedScalarReference(identifier.GetText()) {
				// Bracket access is normalized to a dot access. Recover its authored
				// spelling before deciding whether the member was quoted.
				if owners == nil {
					owners = &kqlSourceOwners{source: source, runeBytes: newKQLRuneByteIndex(source.Text, budget)}
					owners.pieceOffsets = make([]int, len(source.Pieces)+1)
					for i, piece := range source.Pieces {
						budget.step()
						owners.pieceOffsets[i+1] = owners.pieceOffsets[i] + len(piece.Text)
					}
				}
				authored, ok := owners.authoredContext(node, budget)
				if !ok {
					return "unable to verify keyword reference spelling"
				}
				if !strings.HasSuffix(strings.TrimSpace(authored), "]") {
					return "reserved keyword reference requires quoting"
				}
			}
		}
		for _, child := range tree.GetChildren() {
			if diagnostic := walk(child); diagnostic != "" {
				return diagnostic
			}
		}
		return ""
	}
	return walk(tree)
}
