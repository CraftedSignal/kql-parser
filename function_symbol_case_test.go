package kql

import (
	"strings"
	"testing"
)

// KQL identifiers and function names are case-sensitive. Microsoft permits six
// Boolean literal spellings; other mixed cases remain identifiers. Quoted
// identifiers retain their field role even when their spelling is a literal.
// https://github.com/microsoft/Kusto-Query-Language/blob/master/src/Kusto.Language/Parser/TokenParser.cs
// https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestFunctionPredicatesPreserveCaseSensitiveSymbols(t *testing.T) {
	for _, function := range []string{"isnull", "isnotnull", "isempty", "isnotempty"} {
		call := function + "(Column)"
		predicates := []string{strings.ToUpper(function) + "(Column)", strings.ToUpper(function[:1]) + function[1:] + "(Column)"}
		for _, field := range []string{"tRuE", "fAlSe", "TrUe", "FaLsE", "(tRuE)", "(['FALSE'])", "['TRUE']"} {
			for _, operator := range []string{"==", "!="} {
				predicates = append(predicates, call+" "+operator+" "+field, field+" "+operator+" "+call)
			}
		}
		for _, predicate := range predicates {
			for _, form := range []struct {
				input      string
				negated    bool
				conditions int
			}{{predicate, false, 0}, {"not(" + predicate + ")", true, 0}, {predicate + " or Marker == 1", false, 1}} {
				query := "T | where " + form.input
				for api, r := range namedPredicateParseAPIs(query) {
					leaves := scalarLeaves(r.Expression)
					if len(r.Errors) != 0 || len(r.Conditions) != form.conditions || len(leaves) != 1 || leaves[0].Text != predicate || leaves[0].Negated != form.negated {
						t.Errorf("%s rewrote symbol %s: conditions=%+v leaves=%+v errors=%v", api, query, r.Conditions, leaves, r.Errors)
					}
					if form.conditions == 1 && (r.Conditions[0].Field != "Marker" || r.Expression.Operator != BooleanOr) {
						t.Errorf("%s sibling ownership: %+v", api, r)
					}
				}
				for api, r := range namedPredicateSemanticAPIs(query) {
					leaf := r.Expression
					if form.conditions == 1 && leaf != nil && len(leaf.Children) == 2 {
						leaf = leaf.Children[0]
					}
					if len(r.Errors) != 0 || len(r.Conditions) != form.conditions || leaf == nil || leaf.Scalar == nil || leaf.Scalar.Text != predicate || leaf.Scalar.Negated != form.negated {
						t.Errorf("%s rewrote symbol %s: conditions=%+v expression=%+v errors=%v", api, query, r.Conditions, r.Expression, r.Errors)
					}
				}
			}
		}
	}
}

func TestFunctionPredicateSupportedBooleanSpellings(t *testing.T) {
	for _, function := range []string{"isnull", "isnotnull", "isempty", "isnotempty"} {
		for _, value := range []string{"true", "True", "TRUE", "false", "False", "FALSE"} {
			for _, operator := range []string{"==", "!="} {
				for _, reverse := range []bool{false, true} {
					left, right := function+"(Column)", "("+value+")"
					if reverse {
						left, right = right, left
					}
					query := "T | where " + left + " " + operator + " " + right
					negated := (strings.EqualFold(value, "false")) != (operator == "!=")
					for api, r := range namedPredicateParseAPIs(query) {
						if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != function || r.Conditions[0].Negated != negated {
							t.Errorf("%s lowercase %s: %+v", api, query, r)
						}
					}
					for api, r := range namedPredicateSemanticAPIs(query) {
						if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != function || r.Conditions[0].Negated != negated {
							t.Errorf("%s lowercase %s: %+v", api, query, r)
						}
					}
				}
			}
		}
	}
}
