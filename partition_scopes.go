package kql

import (
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

type kqlPartitionPredicateCandidate struct {
	stageSource string
	body        string
	sourceSpan  AuthoredSourceSpan
	bodySpan    AuthoredSourceSpan
}

// authoredPartitionPredicateCandidates finds only balanced, direct-root,
// parenthesized implicit-source partition bodies whose first token is a
// supported tabular transformation and which contain where/search. Nested
// query sources and alternate partition forms fail closed.
func authoredPartitionPredicateCandidates(query string, tokens []antlr.Token, budget *parseBudget) []kqlPartitionPredicateCandidate {
	rootByte := skipLetStatements(query)
	rootRune := utf8.RuneCountInString(query[:rootByte])
	var byteOffsets []int
	var candidates []kqlPartitionPredicateCandidate
	parenDepth, braceDepth := 0, 0
	for i := 0; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		if token.GetStart() < rootRune {
			continue
		}
		if parenDepth == 0 && braceDepth == 0 && token.GetTokenType() == KQLLexerPARTITION {
			// Most queries have no partition operator. Delay the O(input-bytes)
			// rune map until a candidate is actually encountered so ordinary
			// large queries retain their existing shared-work budget.
			if byteOffsets == nil {
				byteOffsets = newKQLRuneByteIndex(query, budget)
			}
			candidate, closeIndex, ok := partitionPredicateCandidateAt(query, tokens, i, byteOffsets, budget)
			if closeIndex >= i {
				i = closeIndex
			}
			if ok {
				budget.reserveOutput(1)
				candidates = append(candidates, candidate)
			}
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			parenDepth++
		case KQLLexerRPAREN:
			parenDepth--
			if parenDepth < 0 {
				parenDepth = 0
			}
		case KQLLexerLBRACE:
			braceDepth++
		case KQLLexerRBRACE:
			braceDepth--
			if braceDepth < 0 {
				braceDepth = 0
			}
		}
	}
	return candidates
}

func partitionPredicateCandidateAt(query string, tokens []antlr.Token, partitionIndex int, byteOffsets []int, budget *parseBudget) (kqlPartitionPredicateCandidate, int, bool) {
	noCandidate := kqlPartitionPredicateCandidate{}
	byIndex := -1
	for i := partitionIndex + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerBY:
			byIndex = i
		case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE, antlr.TokenEOF:
			return noCandidate, i, false
		}
		if byIndex >= 0 {
			break
		}
	}
	if byIndex < 0 {
		return noCandidate, -1, false
	}
	openIndex := -1
	for i := byIndex + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			openIndex = i
		case KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE, antlr.TokenEOF:
			return noCandidate, i, false
		}
		if openIndex >= 0 {
			break
		}
	}
	if openIndex < 0 {
		return noCandidate, -1, false
	}
	depth, closeIndex := 1, -1
	for i := openIndex + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				closeIndex = i
			}
		case antlr.TokenEOF:
			return noCandidate, -1, false
		}
		if closeIndex >= 0 {
			break
		}
	}
	if closeIndex < 0 {
		return noCandidate, -1, false
	}
	bodyStartRune := tokens[openIndex].GetStop() + 1
	bodyEndRune := tokens[closeIndex].GetStart()
	stageStartRune := tokens[partitionIndex].GetStart()
	stageEndRune := tokens[closeIndex].GetStop() + 1
	if bodyStartRune < 0 || bodyEndRune < bodyStartRune || stageStartRune < 0 || stageEndRune < stageStartRune || stageEndRune >= len(byteOffsets) {
		return noCandidate, closeIndex, false
	}
	bodyStartByte, bodyEndByte := byteOffsets[bodyStartRune], byteOffsets[bodyEndRune]
	stageStartByte, stageEndByte := byteOffsets[stageStartRune], byteOffsets[stageEndRune]
	if bodyStartByte < 0 || bodyEndByte > len(query) || stageStartByte < 0 || stageEndByte > len(query) {
		return noCandidate, closeIndex, false
	}
	bodyTokens := tokens[openIndex+1 : closeIndex]
	if !partitionBodyHasSupportedLocalShape(bodyTokens, budget) {
		return noCandidate, closeIndex, false
	}
	return kqlPartitionPredicateCandidate{
		stageSource: query[stageStartByte:stageEndByte],
		body:        query[bodyStartByte:bodyEndByte],
		sourceSpan:  AuthoredSourceSpan{StartByte: stageStartByte, EndByte: stageEndByte},
		bodySpan:    AuthoredSourceSpan{StartByte: bodyStartByte, EndByte: bodyEndByte},
	}, closeIndex, true
}

func partitionBodyHasSupportedLocalShape(tokens []antlr.Token, budget *parseBudget) bool {
	firstType := -1
	hasFilter := false
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		tokenType := token.GetTokenType()
		if tokenType == antlr.TokenEOF {
			continue
		}
		if firstType < 0 {
			firstType = tokenType
		}
		switch tokenType {
		case KQLLexerWHERE, KQLLexerSEARCH:
			hasFilter = true
		case KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerUNION, KQLLexerPARTITION, KQLLexerIN, KQLLexerIN_CS, KQLLexerMV_APPLY, KQLLexerLBRACE, KQLLexerRBRACE:
			return false
		}
	}
	if !hasFilter {
		return false
	}
	switch firstType {
	case KQLLexerWHERE, KQLLexerSEARCH, KQLLexerTAKE, KQLLexerLIMIT, KQLLexerSAMPLE, KQLLexerSAMPLE_DISTINCT,
		KQLLexerDISTINCT, KQLLexerCOUNT, KQLLexerPROJECT, KQLLexerPROJECT_AWAY, KQLLexerPROJECT_KEEP,
		KQLLexerPROJECT_RENAME, KQLLexerPROJECT_REORDER, KQLLexerEXTEND, KQLLexerPARSE, KQLLexerPARSE_WHERE,
		KQLLexerPARSE_KV, KQLLexerSORT, KQLLexerORDER, KQLLexerTOP, KQLLexerTOP_NESTED, KQLLexerTOP_HITTERS,
		KQLLexerSUMMARIZE, KQLLexerMAKE_SERIES, KQLLexerMV_EXPAND, KQLLexerSERIALIZE:
		return true
	default:
		return false
	}
}

func extractPartitionPredicateScopes(query string, candidates []kqlPartitionPredicateCandidate, dataflow *QueryDataflow, budget *parseBudget) []PartitionPredicateScope {
	if len(candidates) == 0 || dataflow == nil {
		return nil
	}
	matched := make(map[int]bool)
	var scopes []PartitionPredicateScope
	sourceName := "__kql_partition_scope_source__"
	budget.reserveWork(len(query))
	if strings.Contains(query, sourceName) {
		// If this unlikely name is authored, skip scoped extraction rather
		// than risk binding to the wrong source.
		return nil
	}
	for _, candidate := range candidates {
		budget.step()
		stageIndex := -1
		for i := range dataflow.Stages {
			budget.step()
			if !matched[i] && dataflow.Stages[i].Command == "partition" && dataflow.Stages[i].Source == candidate.stageSource {
				stageIndex = i
				matched[i] = true
				break
			}
		}
		if stageIndex < 0 {
			continue
		}
		childQuery := sourceName + " | " + candidate.body
		child := extractConditionsSource(kqlExtractionSource{Authored: childQuery}, budget)
		if child == nil {
			continue
		}
		scope := PartitionPredicateScope{
			StageID:    dataflow.Stages[stageIndex].ID,
			SourceSpan: candidate.sourceSpan,
			BodySpan:   candidate.bodySpan,
			// Child warnings can indicate that a stage or predicate operator was
			// only partially represented (for example, search output). Do not
			// claim a complete local Boolean expression in that case.
			ExpressionIncomplete: child.ExpressionIncomplete || len(child.Errors) != 0 || len(child.Warnings) != 0,
			Warnings:             redactPartitionSource(child.Warnings, sourceName, budget),
			Errors:               redactPartitionSource(child.Errors, sourceName, budget),
		}
		if len(child.Conditions) != 0 {
			budget.reserveOutput(len(child.Conditions))
			scope.Conditions = make([]Condition, 0, len(child.Conditions))
			for _, condition := range child.Conditions {
				budget.step()
				cloned := cloneSemanticCondition(condition, budget)
				cloned.StageID = ""
				cloned.InputScopeID = ""
				cloned.FieldBinding = nil
				scope.Conditions = append(scope.Conditions, *cloned)
			}
		}
		if !scope.ExpressionIncomplete {
			scope.Expression = child.Expression
			scope.ExpressionFragments = child.ExpressionFragments
		} else if len(child.ExpressionFragments) != 0 {
			scope.ExpressionFragments = child.ExpressionFragments
		}
		if len(child.Pipelines) != 0 {
			budget.reserveOutput(len(child.Pipelines))
			scope.Pipelines = append([]Pipeline(nil), child.Pipelines...)
			for i := range scope.Pipelines {
				budget.step()
				scope.Pipelines[i].Source = ""
			}
		}
		if len(scope.Conditions) == 0 && scope.Expression == nil {
			scope.ExpressionIncomplete = true
			scope.Warnings = appendTemporary(scope.Warnings, budget, "partition-scope: row-filter operators could not be represented as local predicates")
		}
		if scope.ExpressionIncomplete && len(scope.Warnings) == 0 {
			scope.Warnings = appendTemporary(scope.Warnings, budget, "partition-scope: local predicates are only partially represented")
		}
		budget.reserveMetadataStrings(0, scope.StageID)
		budget.reserveOutput(1)
		scopes = append(scopes, scope)
	}
	return scopes
}

func redactPartitionSource(values []string, sourceName string, budget *parseBudget) []string {
	if len(values) == 0 {
		return nil
	}
	budget.reserveOutput(len(values))
	result := make([]string, len(values))
	for i, value := range values {
		budget.step()
		result[i] = strings.ReplaceAll(value, sourceName, "partition input")
		budget.reserveMetadataStrings(0, result[i])
	}
	return result
}
