package kql

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

type kqlPartitionPredicateCandidate struct {
	body               string
	supported          bool
	contextIncomplete  bool
	letContextSource   string
	letContext         []LetStatement
	unresolvedLetNames []string
	sourceSpan         AuthoredSourceSpan
	bodySpan           AuthoredSourceSpan
}

// authoredPartitionPredicateCandidates finds only balanced, direct-root,
// parenthesized implicit-source partition bodies. Without lexical let context,
// only the existing supported local-filter shape is retained. With context,
// unsupported bodies survive as authored, explicitly incomplete metadata. Nested
// source owners and alternate partition forms are not attributed to the root.
func authoredPartitionPredicateCandidates(query string, tokens []antlr.Token, budget *parseBudget) []kqlPartitionPredicateCandidate {
	hasPartition := false
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() == KQLLexerPARTITION {
			hasPartition = true
			break
		}
	}
	if !hasPartition {
		return nil
	}
	rootByte, contextIncomplete, letContext := partitionLeadingContextEnd(query, tokens, budget)
	rootRune := utf8.RuneCountInString(query[:rootByte])
	contextSource := query[:rootByte]
	if len(letContext) == 0 && !contextIncomplete {
		contextSource = ""
	}
	allowBuiltinStringCalls := !partitionLetShadowsStringBuiltins(tokens, budget)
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
			candidate, closeIndex, ok := partitionPredicateCandidateAt(query, tokens, i, byteOffsets, allowBuiltinStringCalls, len(letContext) != 0 || contextIncomplete, budget)
			if ok {
				candidate.contextIncomplete = contextIncomplete
				candidate.letContextSource = contextSource
				candidate.letContext = letContext
				candidate.unresolvedLetNames = partitionPossibleLetNames(query[candidate.bodySpan.StartByte:candidate.bodySpan.EndByte], letContext, budget)
			}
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

// partitionLetShadowsStringBuiltins conservatively disables the narrow
// membership-call allowlist when a query binding uses one of the exact built-in
// names. The public parser doesn't resolve function bindings, so it must not
// assume whether a same-name query function takes precedence in this context.
func partitionLetShadowsStringBuiltins(tokens []antlr.Token, budget *parseBudget) bool {
	for i := 0; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel || tokens[i].GetTokenType() != KQLLexerLET {
			continue
		}
		for j := i + 1; j < len(tokens); j++ {
			budget.step()
			if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			name := tokens[j].GetText()
			if tokens[j].GetTokenType() == KQLLexerIDENTIFIER && (name == "tolower" || name == "toupper") {
				return true
			}
			if tokens[j].GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
				lowerName := strings.ToLower(name)
				if strings.Contains(lowerName, "tolower") || strings.Contains(lowerName, "toupper") {
					return true
				}
			}
			break
		}
	}
	return false
}

func partitionPredicateCandidateAt(query string, tokens []antlr.Token, partitionIndex int, byteOffsets []int, allowBuiltinStringCalls, retainUnsupported bool, budget *parseBudget) (kqlPartitionPredicateCandidate, int, bool) {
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
	supported := partitionBodyHasSupportedLocalShapeWithStringCalls(bodyTokens, allowBuiltinStringCalls, budget)
	if !supported && !retainUnsupported {
		return noCandidate, closeIndex, false
	}
	return kqlPartitionPredicateCandidate{
		body:       query[bodyStartByte:bodyEndByte],
		supported:  supported,
		sourceSpan: AuthoredSourceSpan{StartByte: stageStartByte, EndByte: stageEndByte},
		bodySpan:   AuthoredSourceSpan{StartByte: bodyStartByte, EndByte: bodyEndByte},
	}, closeIndex, true
}

func partitionBodyHasSupportedLocalShapeWithStringCalls(tokens []antlr.Token, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	firstType := -1
	hasFilter := false
	for tokenIndex, token := range tokens {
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
		case KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerUNION, KQLLexerPARTITION, KQLLexerMV_APPLY:
			return false
		case KQLLexerIN, KQLLexerNOT_IN, KQLLexerIN_CS, KQLLexerNOT_IN_CS:
			if !partitionMembershipHasLiteralList(tokens, tokenIndex, allowBuiltinStringCalls, budget) {
				return false
			}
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

func partitionMembershipHasLiteralList(tokens []antlr.Token, operatorIndex int, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	open := -1
	for i := operatorIndex + 1; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if tokens[i].GetTokenType() != KQLLexerLPAREN {
			return false
		}
		open = i
		break
	}
	if open < 0 {
		return false
	}
	depth, itemStart := 1, open+1
	for i := open + 1; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				return partitionMembershipSafeScalarItem(tokens[itemStart:i], allowBuiltinStringCalls, budget)
			}
		case KQLLexerCOMMA:
			if depth == 1 {
				if !partitionMembershipSafeScalarItem(tokens[itemStart:i], allowBuiltinStringCalls, budget) {
					return false
				}
				itemStart = i + 1
			}
		}
	}
	return false
}

func partitionMembershipSafeScalarItem(tokens []antlr.Token, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	var visible []antlr.Token
	budget.reserveWork(len(tokens))
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel {
			visible = append(visible, token)
		}
	}
	return partitionMembershipSafeScalarTokens(visible, allowBuiltinStringCalls, budget)
}

func partitionMembershipSafeScalarTokens(tokens []antlr.Token, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	budget.step()
	if len(tokens) == 0 {
		return false
	}
	if len(tokens) == 1 && partitionMembershipLiteralToken(tokens[0].GetTokenType()) {
		return true
	}
	if (tokens[0].GetTokenType() == KQLLexerMINUS || tokens[0].GetTokenType() == KQLLexerPLUS) &&
		len(tokens) == 2 && partitionMembershipNumericToken(tokens[1].GetTokenType()) {
		return true
	}
	if tokens[0].GetTokenType() == KQLLexerLPAREN && tokens[len(tokens)-1].GetTokenType() == KQLLexerRPAREN &&
		partitionMembershipOuterParens(tokens, budget) {
		return partitionMembershipSafeScalarTokens(tokens[1:len(tokens)-1], allowBuiltinStringCalls, budget)
	}
	if allowBuiltinStringCalls && len(tokens) >= 4 && tokens[0].GetTokenType() == KQLLexerIDENTIFIER && tokens[1].GetTokenType() == KQLLexerLPAREN &&
		tokens[len(tokens)-1].GetTokenType() == KQLLexerRPAREN &&
		(tokens[0].GetText() == "tolower" || tokens[0].GetText() == "toupper") &&
		partitionMembershipOuterCallParens(tokens, budget) {
		return partitionMembershipSafeStringScalarTokens(tokens[2:len(tokens)-1], allowBuiltinStringCalls, budget)
	}
	return false
}

func partitionMembershipSafeStringScalarTokens(tokens []antlr.Token, allowBuiltinStringCalls bool, budget *parseBudget) bool {
	for len(tokens) >= 2 && tokens[0].GetTokenType() == KQLLexerLPAREN && tokens[len(tokens)-1].GetTokenType() == KQLLexerRPAREN &&
		partitionMembershipOuterParens(tokens, budget) {
		budget.step()
		tokens = tokens[1 : len(tokens)-1]
	}
	if len(tokens) == 1 {
		budget.step()
		return tokens[0].GetTokenType() == KQLLexerSTRING_LITERAL || tokens[0].GetTokenType() == KQLLexerVERBATIM_STRING || tokens[0].GetTokenType() == KQLLexerMULTILINE_STRING
	}
	if !allowBuiltinStringCalls || len(tokens) < 4 || tokens[0].GetTokenType() != KQLLexerIDENTIFIER || tokens[1].GetTokenType() != KQLLexerLPAREN ||
		tokens[len(tokens)-1].GetTokenType() != KQLLexerRPAREN || (tokens[0].GetText() != "tolower" && tokens[0].GetText() != "toupper") ||
		!partitionMembershipOuterCallParens(tokens, budget) {
		return false
	}
	return partitionMembershipSafeStringScalarTokens(tokens[2:len(tokens)-1], allowBuiltinStringCalls, budget)
}

func partitionMembershipOuterParens(tokens []antlr.Token, budget *parseBudget) bool {
	depth := 0
	for i, token := range tokens {
		budget.step()
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 && i != len(tokens)-1 {
				return false
			}
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

func partitionMembershipOuterCallParens(tokens []antlr.Token, budget *parseBudget) bool {
	if len(tokens) < 3 || tokens[1].GetTokenType() != KQLLexerLPAREN {
		return false
	}
	depth := 0
	for i := 1; i < len(tokens); i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				return i == len(tokens)-1
			}
		}
	}
	return false
}

func partitionMembershipLiteralToken(tokenType int) bool {
	switch tokenType {
	case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING,
		KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER,
		KQLLexerHEX_NUMBER, KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL, KQLLexerDATETIME_LITERAL,
		KQLLexerTIMESPAN_LITERAL, KQLLexerGUID_LITERAL, KQLLexerDYNAMIC_LITERAL:
		return true
	default:
		return false
	}
}

func partitionMembershipNumericToken(tokenType int) bool {
	switch tokenType {
	case KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER, KQLLexerHEX_NUMBER:
		return true
	default:
		return false
	}
}

func extractPartitionPredicateScopes(candidates []kqlPartitionPredicateCandidate, source *kqlMappedSource, stageIDs map[int]string, budget *parseBudget, declarationNames map[string]bool) []PartitionPredicateScope {
	if len(candidates) == 0 || source == nil || len(stageIDs) == 0 {
		return nil
	}
	// Identity comes from the immutable authored occurrence, not stage text:
	// an identical nested partition can precede the selected root's partition.
	owners := make(map[int]kqlSourceOccurrence, len(stageIDs))
	for _, occurrence := range source.Occurrences {
		budget.step()
		if occurrence.Kind == "stage" && occurrence.Command == "partition" && occurrence.OwnerID == source.SelectedOwnerID && stageIDs[occurrence.ID] != "" {
			budget.reserveMetadata(1, 0)
			checkedKQLSpan(occurrence.Span, source.Original)
			commandStart := partitionScopeTriviaEnd(source.Original, occurrence.Span.Start, occurrence.Span.End, budget)
			owners[commandStart] = occurrence
		}
	}
	var scopes []PartitionPredicateScope
	sourceName := "__kql_partition_scope_source__"
	for _, candidate := range candidates {
		budget.step()
		if strings.Contains(candidate.body, sourceName) && len(candidate.letContext) == 0 {
			// If this unlikely name occurs in a body, skip that scope rather
			// than risk binding to the wrong source. Candidate bodies are
			// disjoint, so this remains a single linear scan of authored input.
			continue
		}
		owner, found := owners[candidate.sourceSpan.StartByte]
		if !found || candidate.sourceSpan.EndByte > owner.Span.End || candidate.bodySpan.StartByte < candidate.sourceSpan.StartByte || candidate.bodySpan.EndByte >= candidate.sourceSpan.EndByte || partitionScopeTriviaEnd(source.Original, candidate.sourceSpan.EndByte, owner.Span.End, budget) != owner.Span.End {
			continue
		}
		stageID := stageIDs[owner.ID]
		// Whitespace surrounding the body has no query semantics. Removing it
		// before the scoped parse avoids charging the shared parser for repeated
		// scans of potentially large padding while authored spans still point at
		// the original parent source.
		budget.reserveWork(len(candidate.body))
		body := strings.TrimSpace(candidate.body)
		if body == "" {
			continue
		}
		scope := PartitionPredicateScope{
			StageID:              stageID,
			SourceSpan:           AuthoredSourceSpan{StartByte: owner.Span.Start, EndByte: owner.Span.End},
			BodySpan:             candidate.bodySpan,
			Body:                 candidate.body,
			LetContextSource:     candidate.letContextSource,
			LetContext:           clonePartitionLetContext(candidate.letContext, budget),
			UnresolvedLetNames:   cloneDataflowStrings(candidate.unresolvedLetNames, budget),
			LetContextIncomplete: candidate.contextIncomplete,
		}
		budget.reserveMetadataStrings(0, scope.StageID, scope.Body, scope.LetContextSource)
		if candidate.contextIncomplete || !candidate.supported || len(scope.UnresolvedLetNames) != 0 || strings.Contains(candidate.body, sourceName) {
			scope.ExpressionIncomplete = true
			warning := "partition-scope: authored body retained without local predicates; lexical context or unsupported body structure requires external binding"
			budget.reserveMetadataStrings(1, warning)
			scope.Warnings = appendTemporary(scope.Warnings, budget, warning)
			budget.reserveOutput(1)
			scopes = append(scopes, scope)
			continue
		}
		childQuery := sourceName + " | " + body
		child := extractConditionsSource(kqlExtractionSource{Authored: childQuery, DeclarationNames: declarationNames}, budget)
		if child == nil {
			continue
		}
		// Warnings and errors preserve the existing conservative child contract.
		scope.ExpressionIncomplete = child.ExpressionIncomplete || len(child.Errors) != 0 || len(child.Warnings) != 0
		scope.Warnings = redactPartitionSource(child.Warnings, sourceName, budget)
		scope.Errors = redactPartitionSource(child.Errors, sourceName, budget)
		if len(child.Conditions) != 0 {
			budget.reserveOutput(len(child.Conditions))
			scope.Conditions = make([]Condition, 0, len(child.Conditions))
			for _, condition := range child.Conditions {
				budget.step()
				cloned := cloneSemanticCondition(condition, budget)
				cloned.StageID = ""
				cloned.InputScopeID = ""
				cloned.FieldBinding = nil
				clearPartitionOperandProvenance(cloned.RHS, budget)
				scope.Conditions = append(scope.Conditions, *cloned)
			}
		}
		if !scope.ExpressionIncomplete {
			scope.Expression = clonePartitionExpression(child.Expression, budget)
		}
		for _, fragment := range child.ExpressionFragments {
			budget.step()
			cloned := clonePartitionExpression(fragment, budget)
			if cloned != nil {
				budget.reserveOutput(1)
				scope.ExpressionFragments = append(scope.ExpressionFragments, cloned)
			}
		}
		if scope.ExpressionIncomplete {
			for _, search := range partitionSearchLeaves(child.Expression, budget) {
				if partitionExpressionHasSearch(scope.ExpressionFragments, search.Search, budget) {
					continue
				}
				fragment := &ConditionExpression{Operator: BooleanSearch, Search: cloneSearchPredicate(search.Search, budget)}
				if fragment.Search != nil {
					fragment.Search.StageID = ""
					fragment.Search.InputScopeID = ""
				}
				budget.reserveOutput(1)
				scope.ExpressionFragments = append(scope.ExpressionFragments, fragment)
			}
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

func clonePartitionExpression(expression *ConditionExpression, budget *parseBudget) *ConditionExpression {
	budget.step()
	if expression == nil {
		return nil
	}
	budget.reserveOutput(1)
	copy := &ConditionExpression{Operator: expression.Operator, ConditionIndex: expression.ConditionIndex}
	if expression.Scalar != nil {
		copy.Scalar = cloneScalarPredicate(expression.Scalar, budget)
		copy.Scalar.StageID = ""
		copy.Scalar.InputScopeID = ""
		if copy.Scalar.RelativeTime != nil {
			copy.Scalar.RelativeTime.FieldBinding = nil
		}
	}
	if expression.Search != nil {
		copy.Search = cloneSearchPredicate(expression.Search, budget)
		copy.Search.StageID = ""
		copy.Search.InputScopeID = ""
	}
	if len(expression.Children) != 0 {
		copy.Children = make([]*ConditionExpression, 0, len(expression.Children))
		for _, child := range expression.Children {
			budget.step()
			copy.Children = append(copy.Children, clonePartitionExpression(child, budget))
		}
	}
	return copy
}

func clearPartitionOperandProvenance(operand *Operand, budget *parseBudget) {
	budget.step()
	if operand == nil {
		return
	}
	operand.FieldBinding = nil
	for i := range operand.Items {
		budget.step()
		clearPartitionOperandProvenance(&operand.Items[i], budget)
	}
}

func partitionSearchLeaves(expression *ConditionExpression, budget *parseBudget) []*ConditionExpression {
	var leaves []*ConditionExpression
	var visit func(*ConditionExpression)
	visit = func(node *ConditionExpression) {
		budget.step()
		if node == nil {
			return
		}
		if node.Operator == BooleanSearch && node.Search != nil {
			budget.reserveOutput(1)
			leaves = append(leaves, node)
			return
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(expression)
	return leaves
}

func partitionExpressionHasSearch(expressions []*ConditionExpression, search *SearchPredicate, budget *parseBudget) bool {
	if search == nil {
		return false
	}
	var found bool
	var visit func(*ConditionExpression)
	visit = func(node *ConditionExpression) {
		budget.step()
		if node == nil || found {
			return
		}
		if node.Operator == BooleanSearch && node.Search != nil &&
			node.Search.Text == search.Text && node.Search.Kind == search.Kind && node.Search.Scope == search.Scope {
			found = true
			return
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	for _, expression := range expressions {
		visit(expression)
		if found {
			return true
		}
	}
	return false
}

// Only whitespace and complete comments can surround a partition candidate.
// This never consumes quoted text, identifiers, or a truncated block comment.
func partitionScopeTriviaEnd(text string, at, end int, budget *parseBudget) int {
	for at < end {
		budget.step()
		if isKQLSpaceByte(text[at]) {
			at++
			continue
		}
		if at+1 < end && text[at:at+2] == "//" {
			close := strings.IndexAny(text[at+2:end], "\r\n")
			next := end
			if close >= 0 {
				next = at + 2 + close
			}
			chargeCommentTrivia(budget, next-at)
			at = next
			continue
		}
		if at+1 < end && text[at:at+2] == "/*" {
			close := strings.Index(text[at+2:end], "*/")
			if close < 0 {
				return at
			}
			next := at + 2 + close + 2
			chargeCommentTrivia(budget, next-at)
			at = next
			continue
		}
		break
	}
	return at
}

// Matching is deliberately lexical, not binding resolution: a same-name column
// or local alias must not be mistaken for an outer scalar. Strings/comments are
// excluded by the lexer; quoted names are decoded using the public parser rules.
func partitionPossibleLetNames(body string, context []LetStatement, budget *parseBudget) []string {
	if len(context) == 0 {
		return nil
	}
	budget.reserveMetadata(len(context), 0)
	names := make(map[string]bool, len(context))
	for _, declaration := range context {
		budget.step()
		budget.reserveMetadataStrings(0, declaration.Name)
		names[declaration.Name] = true
	}
	errors := &errorListener{budget: budget}
	tokens := preflight(body, budget, true, errors).GetAllTokens()
	matched := make(map[string]bool)
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || !partitionPossibleNameToken(token) {
			continue
		}
		name := decodeKQLIdentifier(token.GetText(), budget)
		if names[name] {
			budget.reserveMetadataStrings(1, name)
			matched[name] = true
		}
	}
	var result []string
	for _, declaration := range context {
		budget.step()
		if matched[declaration.Name] {
			result = appendTemporary(result, budget, declaration.Name)
			delete(matched, declaration.Name)
		}
	}
	return result
}

func clonePartitionLetContext(context []LetStatement, budget *parseBudget) []LetStatement {
	if len(context) == 0 {
		return nil
	}
	budget.reserveOutput(len(context))
	result := make([]LetStatement, len(context))
	for i, declaration := range context {
		budget.step()
		budget.reserveMetadataStrings(1, declaration.Name, declaration.Expression)
		result[i] = declaration
	}
	return result
}

// Literal token text is never a name reference, even if a quoted declaration
// happens to decode to the literal spelling. Contextual keyword tokens remain
// candidates because KQL also allows them as column/function identifiers.
func partitionPossibleNameToken(token antlr.Token) bool {
	switch token.GetTokenType() {
	case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING,
		KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER,
		KQLLexerHEX_NUMBER, KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL,
		KQLLexerDATETIME_LITERAL, KQLLexerTIMESPAN_LITERAL, KQLLexerTIMESPAN_SHORT,
		KQLLexerGUID_LITERAL, KQLLexerDYNAMIC_LITERAL, antlr.TokenEOF:
		return false
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER:
		return true
	default:
		return isValidFieldName(token.GetText())
	}
}

// The lexical statement boundary is authoritative: byte whitespace helpers do
// not recognize all lexer trivia, and non-let statements can precede lets.
// Unsupported or malformed context prevents independent-body certification.
// Nested function statements stay inside
// their outer declaration, never becoming root bindings.
func partitionLeadingContextEnd(query string, tokens []antlr.Token, budget *parseBudget) (int, bool, []LetStatement) {
	var declarations []LetStatement
	incomplete, sawStatement := false, false
	seenNames := make(map[string]bool)
	var offsets []int
	nextDefault := func(index int) int {
		for index < len(tokens) && tokens[index].GetChannel() != antlr.TokenDefaultChannel {
			budget.step()
			index++
		}
		return index
	}
	byteAt := func(runeOffset int) int {
		if offsets == nil {
			offsets = newKQLRuneByteIndex(query, budget)
		}
		if runeOffset < 0 || runeOffset >= len(offsets) {
			sourceAbort("partition lexical context source span unavailable")
		}
		return offsets[runeOffset]
	}
	for i := 0; i < len(tokens); {
		budget.step()
		i = nextDefault(i)
		if i >= len(tokens) {
			break
		}
		token := tokens[i]
		isLet := token.GetTokenType() == KQLLexerLET
		switch token.GetTokenType() {
		case antlr.TokenEOF:
			if sawStatement {
				return len(query), true, declarations
			}
			return 0, false, nil
		case KQLLexerLET, KQLLexerSET, KQLLexerALIAS, KQLLexerDECLARE, KQLLexerPATTERN, KQLLexerRESTRICT:
			sawStatement = true
			if !isLet {
				incomplete = true
			}
		default:
			if !sawStatement {
				return 0, false, nil
			}
			return byteAt(token.GetStart()), incomplete, declarations
		}
		nameIndex, assignIndex := -1, -1
		if isLet {
			nameIndex = nextDefault(i + 1)
			assignIndex = nextDefault(nameIndex + 1)
			if nameIndex >= len(tokens) || assignIndex >= len(tokens) || tokens[assignIndex].GetTokenType() != KQLLexerASSIGN || (tokens[nameIndex].GetTokenType() != KQLLexerIDENTIFIER && tokens[nameIndex].GetTokenType() != KQLLexerQUOTED_IDENTIFIER) {
				incomplete = true
				assignIndex = -1
			}
		}
		parens, braces, brackets := 0, 0, 0
		ended := false
		for ; i < len(tokens); i++ {
			budget.step()
			current := tokens[i]
			if current.GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			switch current.GetTokenType() {
			case KQLLexerERROR_CHAR:
				incomplete = true
			case KQLLexerLPAREN:
				parens++
			case KQLLexerRPAREN:
				parens--
			case KQLLexerLBRACE:
				braces++
			case KQLLexerRBRACE:
				braces--
			case KQLLexerLBRACKET:
				brackets++
			case KQLLexerRBRACKET:
				brackets--
			case KQLLexerSEMICOLON:
				if parens == 0 && braces == 0 && brackets == 0 {
					ended = true
				}
			case antlr.TokenEOF:
				return len(query), true, declarations
			}
			if parens < 0 || braces < 0 || brackets < 0 {
				return len(query), true, declarations
			}
			if ended {
				if isLet && assignIndex >= 0 && assignIndex < i {
					name := decodeKQLIdentifier(tokens[nameIndex].GetText(), budget)
					if tokens[nameIndex].GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
						rawName := tokens[nameIndex].GetText()
						if _, valid := decodedColumnName(rawName, budget); !valid {
							incomplete = true
							i++
							break
						}
						if _, _, complete := readIdentityLiteral(rawName[1:len(rawName)-1], budget, true); !complete {
							incomplete = true
						}
					}
					if seenNames[name] {
						incomplete = true
					}
					budget.reserveMetadataStrings(1, name)
					seenNames[name] = true
					expression := strings.TrimSpace(normalizeNewlines(query[byteAt(tokens[assignIndex].GetStop()+1):byteAt(current.GetStart())]))
					if expression == "" {
						incomplete = true
					} else {
						budget.reserveMetadataStrings(1, name, expression)
						if !partitionLetScalarLiteralProven(expression, budget) {
							incomplete = true
						}
						declarations = appendTemporary(declarations, budget, LetStatement{Name: name, Expression: expression})
					}
				} else if isLet {
					incomplete = true
				}
				i++
				break
			}
		}
		if !ended {
			return len(query), true, declarations
		}
	}
	return len(query), true, declarations
}

// Only a single, reference-verified scalar literal form can certify an
// independent context. The native grammar and normalizer accept extensions and
// recovery forms, so neither proves Microsoft syntax. Compound expressions,
// aliases, functions and tabular RHSs remain authored, incomplete context.
func partitionLetScalarLiteralProven(expression string, budget *parseBudget) bool {
	errors := &errorListener{budget: budget}
	stream := preflight(expression, budget, true, errors)
	var literal antlr.Token
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		if literal != nil {
			return false
		}
		literal = token
	}
	if literal == nil || len(errors.errors) != 0 {
		return false
	}
	switch literal.GetTokenType() {
	case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerTRUE, KQLLexerFALSE:
		return true
	case KQLLexerMULTILINE_STRING:
		return strings.HasPrefix(literal.GetText(), "```")
	case KQLLexerINT_NUMBER:
		_, err := strconv.ParseInt(literal.GetText(), 10, 64)
		return err == nil
	case KQLLexerREAL_NUMBER:
		_, err := strconv.ParseFloat(literal.GetText(), 64)
		return err == nil
	default:
		return false
	}
}
