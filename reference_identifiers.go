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

// A column declaration accepts more keyword names than a scalar reference.
// This set is checked in each declaration context against Kusto's parser.
func isReservedColumnDeclaration(name string) bool {
	switch name {
	case "project", "union", "asc", "desc", "true", "false", "string", "int", "long",
		"datetime", "timespan", "dynamic", "real", "double", "decimal", "kind":
		return true
	default:
		return false
	}
}

func reservedDeclarationColumn(column IColumnNameContext) bool {
	return column != nil && column.Identifier() != nil && isReservedColumnDeclaration(column.Identifier().GetText())
}

// A let header is removed during normalization, including headers inside let
// function bodies. Check authored tokens at statement boundaries before that
// information is lost. Comments and strings cannot introduce token boundaries.
func reservedLetDeclaration(tokens []antlr.Token, budget *parseBudget) bool {
	previous := antlr.TokenEOF
	var candidate antlr.Token
	pending := 0
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		switch pending {
		case 1:
			candidate = token
			pending = 2
		case 2:
			if kind == KQLLexerASSIGN && candidate.GetTokenType() != KQLLexerQUOTED_IDENTIFIER &&
				(isReservedScalarReference(candidate.GetText()) || isReservedColumnDeclaration(candidate.GetText())) {
				return true
			}
			pending = 0
		}
		if kind == KQLLexerLET && (previous == antlr.TokenEOF || previous == KQLLexerSEMICOLON || previous == KQLLexerLBRACE) {
			pending = 1
		}
		previous = kind
	}
	return false
}

func isBooleanKeyword(name string) bool { return name == "true" || name == "false" }

// Only apply source-name rules to contexts represented in the reference
// matrix. Other tableName users have their own contextual grammar.
func isCheckedTableSource(node *TableNameContext) bool {
	switch node.GetParent().(type) {
	case *TabularSourceContext, *UnionTableContext, *JoinOperatorContext, *LookupOperatorContext:
		return true
	default:
		return false
	}
}

// A bracket rewrite may map several normalized path components to the same
// original span. Lex the complete authored path once to recover which exact
// component was quoted; checking each rewritten token's span is ambiguous.
func sourceComponentQuotes(authored string, count int, budget *parseBudget) ([3]bool, bool) {
	var quoted [3]bool
	if count < 2 || count > len(quoted) {
		return quoted, false
	}
	errors := &errorListener{budget: budget}
	stream := preflight(authored, budget, false, errors)
	if len(errors.errors) != 0 {
		return quoted, false
	}
	wantName, index := true, 0
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if kind == antlr.TokenEOF {
			break
		}
		if wantName {
			if kind == KQLLexerDOT || index >= count {
				return quoted, false
			}
			quoted[index] = kind == KQLLexerQUOTED_IDENTIFIER
			index++
		} else if kind != KQLLexerDOT {
			return quoted, false
		}
		wantName = !wantName
	}
	return quoted, index == count && !wantName
}

// A later bracket rewrite can include the preceding postfix operator in the
// same mapped span. If the span begins at a dot, inspect the next authored
// token rather than assuming its trailing bracket belongs to this operator.
func authoredPostfixQuoted(authored string, budget *parseBudget) (bool, bool) {
	text := strings.TrimSpace(authored)
	if !strings.HasPrefix(text, ".") && !strings.HasPrefix(text, "?.") {
		return strings.HasSuffix(text, "]"), true
	}
	listener := &errorListener{budget: budget}
	stream := preflight(text, budget, false, listener)
	if len(listener.errors) != 0 {
		return false, false
	}
	seen := 0
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if token.GetTokenType() == antlr.TokenEOF {
			break
		}
		if seen == 0 {
			if token.GetTokenType() != KQLLexerDOT && token.GetTokenType() != KQLLexerQUESTIONDOT {
				return false, false
			}
			seen++
			continue
		}
		return token.GetTokenType() == KQLLexerQUOTED_IDENTIFIER, true
	}
	return false, false
}

func reservedIdentifierDiagnostic(tree antlr.Tree, source *kqlMappedSource, budget *parseBudget) string {
	var owners *kqlSourceOwners
	authoredSource := func(ctx antlr.ParserRuleContext) (string, bool) {
		if owners == nil {
			owners = &kqlSourceOwners{source: source, runeBytes: newKQLRuneByteIndex(source.Text, budget)}
			owners.pieceOffsets = make([]int, len(source.Pieces)+1)
			for i, piece := range source.Pieces {
				budget.step()
				owners.pieceOffsets[i+1] = owners.pieceOffsets[i] + len(piece.Text)
			}
		}
		return owners.authoredContext(ctx, budget)
	}
	authoredQuoted := func(ctx antlr.ParserRuleContext) (bool, bool) {
		authored, ok := authoredSource(ctx)
		return strings.HasSuffix(strings.TrimSpace(authored), "]"), ok
	}
	var walk func(antlr.Tree) string
	walk = func(tree antlr.Tree) string {
		if tree == nil {
			return ""
		}
		budget.step()
		switch node := tree.(type) {
		case *TableNameContext:
			if isCheckedTableSource(node) && node.Identifier() != nil {
				name := node.Identifier().GetText()
				_, bare := node.GetParent().(*TabularSourceContext)
				_, union := node.GetParent().(*UnionTableContext)
				if (isReservedScalarReference(name) && (!bare || name != "project")) || (union && isBooleanKeyword(name)) {
					return "reserved keyword table name requires quoting"
				}
			}
		case *QualifiedTableNameContext:
			parent, ok := node.GetParent().(*TableNameContext)
			if ok && isCheckedTableSource(parent) && node.Identifier() != nil {
				name := node.Identifier().GetText()
				if isReservedScalarReference(name) || isBooleanKeyword(name) {
					quoted, ok := authoredQuoted(node.Identifier())
					if !ok {
						return "unable to verify table name spelling"
					}
					if !quoted {
						return "reserved keyword table name requires quoting"
					}
				}
			}
		case *DatabaseTableNameContext:
			parent, ok := node.GetParent().(*TableNameContext)
			if ok && isCheckedTableSource(parent) {
				// Identifier getters exclude quoted terminals, so retain the
				// position of each component when applying contextual rules.
				var identifiers [3]IIdentifierContext
				count := 0
				for _, child := range node.GetChildren() {
					budget.step()
					switch part := child.(type) {
					case IIdentifierContext:
						if count >= len(identifiers) {
							return "unable to verify table name spelling"
						}
						identifiers[count] = part
						count++
					case antlr.TerminalNode:
						if part.GetSymbol().GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
							if count >= len(identifiers) {
								return "unable to verify table name spelling"
							}
							count++
						}
					}
				}
				var quoted [3]bool
				resolved := false
				for i, identifier := range identifiers[:count] {
					budget.step()
					if identifier == nil {
						continue
					}
					name := identifier.GetText()
					if isReservedScalarReference(name) || (i > 0 && isBooleanKeyword(name)) {
						if !resolved {
							authored, found := authoredSource(node)
							if !found {
								return "unable to verify table name spelling"
							}
							var valid bool
							quoted, valid = sourceComponentQuotes(authored, count, budget)
							if !valid {
								return "unable to verify table name spelling"
							}
							resolved = true
						}
						if !quoted[i] {
							return "reserved keyword table name requires quoting"
						}
					}
				}
			}
		case *ColumnNameContext:
			reserved := reservedDeclarationColumn(node)
			if reserved {
				switch parent := node.GetParent().(type) {
				case *ProjectItemContext:
					reserved = parent.ASSIGN() != nil
				case *ExtendItemContext:
					reserved = parent.ASSIGN() != nil
				case *GroupByItemContext:
					reserved = parent.ASSIGN() != nil
				case *AggregationItemContext:
					reserved = parent.ASSIGN() != nil
				case *AggregationNameListContext:
					reserved = true
				case *RenameItemContext:
					reserved = parent.ColumnName(0) == node
				default:
					reserved = false
				}
				if reserved {
					return "reserved keyword declaration requires quoting"
				}
			}
		case *PrintArgContext:
			if node.Identifier() != nil && node.ASSIGN() != nil && isReservedColumnDeclaration(node.Identifier().GetText()) {
				return "reserved keyword declaration requires quoting"
			}
		case *MakeSeriesItemContext:
			if node.Identifier() != nil && node.ASSIGN(0) != nil && isReservedColumnDeclaration(node.Identifier().GetText()) {
				return "reserved keyword declaration requires quoting"
			}
		case *PrimaryExpressionContext:
			if identifier := node.Identifier(); identifier != nil && isReservedScalarReference(identifier.GetText()) {
				return "reserved keyword reference requires quoting"
			}
		case *PostfixOperatorContext:
			if identifier := node.PropertyMemberName(); identifier != nil && isReservedScalarReference(identifier.GetText()) {
				// Bracket access is normalized to a dot access. Recover its authored
				// spelling before deciding whether the member was quoted.
				authored, ok := authoredSource(node)
				if !ok {
					return "unable to verify keyword reference spelling"
				}
				quoted, ok := authoredPostfixQuoted(authored, budget)
				if !ok {
					return "unable to verify keyword reference spelling"
				}
				if !quoted {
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
