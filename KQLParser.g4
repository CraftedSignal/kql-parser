parser grammar KQLParser;

options { tokenVocab=KQLLexer; }

@structmembers {
entityGroupExpressionDepth int
dynamicCallDepth int
searchPredicateDepth int
authoredDatatableSource bool
nativeSyntaxExpressions bool
}

@members {
func (p *KQLParser) validateDatatableRows(ctx *DatatableContext) {
    if data := ctx.QUOTED_IDENTIFIER(); data != nil { validateDatatableRowsToken(p, data.GetSymbol()) }
}

func (p *KQLParser) validateQuotedLetBinding(ctx interface{ QUOTED_IDENTIFIER() antlr.TerminalNode }) {
    validateQuotedLetBinding(p, ctx.QUOTED_IDENTIFIER())
}

func (p *KQLParser) validateDynamicSource(ctx interface { GetStart() antlr.Token; GetStop() antlr.Token }, expectedToken int) {
	start, stop := ctx.GetStart(), ctx.GetStop()
	if start == nil || stop == nil || start.GetTokenType() != expectedToken || start.GetInputStream() == nil { return }
    stream := p.GetTokenStream()
    var budget *parseBudget
    if charged, ok := stream.(*budgetTokenStream); ok { budget = charged.budget }
	span := stop.GetStop() - start.GetStart() + 1
	if span <= 0 { return }
	if budget != nil { budget.reserveWork(span * 4) }
	raw := start.GetInputStream().GetTextFromInterval(antlr.NewInterval(start.GetStart(), stop.GetStop()))
	if !validKustoDynamicLiteralSourceCharged(raw, budget) {
		p.NotifyErrorListeners("invalid dynamic literal", start, nil)
    }
}

func (p *KQLParser) validateDynamicLiteral(ctx interface {
    GetStart() antlr.Token
    GetStop() antlr.Token
    DYNAMIC_LITERAL() antlr.TerminalNode
}) {
    if ctx.DYNAMIC_LITERAL() != nil { p.validateDynamicSource(ctx, KQLParserDYNAMIC_LITERAL) }
}

func (p *KQLParser) validateDynamicCall(ctx interface { GetStart() antlr.Token; GetStop() antlr.Token }) {
	p.validateDynamicSource(ctx, KQLParserTYPE_DYNAMIC)
}

func (p *KQLParser) validateNativeExternalData(ctx *ExternalDataContext) {
    if !p.nativeSyntaxExpressions { return }
    if ctx == nil || ctx.LBRACKET() == nil || ctx.RBRACKET() == nil {
        p.NotifyErrorListeners("invalid externaldata URI list interval", p.GetTokenStream().LT(1), nil)
        return
    }
    if nativeSyntaxIntervalHasBlockComment(p.GetTokenStream(), ctx.LBRACKET().GetSymbol(), ctx.RBRACKET().GetSymbol()) {
        p.NotifyErrorListeners("block comment inside externaldata URI list", ctx.LBRACKET().GetSymbol(), nil)
    }
}

func (p *KQLParser) validateNativeCompoundString(ctx *NativeCompoundStringLiteralContext) {
    if nativeSyntaxIntervalHasBlockComment(p.GetTokenStream(), ctx.GetStart(), ctx.GetStop()) {
        p.NotifyErrorListeners("block comment inside compound string", ctx.GetStart(), nil)
    }
}

func (p *KQLParser) validateEntityGroupMember(ctx *EntityGroupMemberContext) {
    stream := p.GetTokenStream()
    start, stop := ctx.GetStart().GetTokenIndex(), ctx.GetStop().GetTokenIndex()
    previous := antlr.Token(nil)
    var budget *parseBudget
    if charged, ok := stream.(*budgetTokenStream); ok { budget = charged.budget }
    for index := start; index <= stop; index++ {
        token := stream.Get(index)
        if token.GetChannel() != antlr.TokenDefaultChannel { continue }
        if token.GetTokenType() == KQLParserQUOTED_IDENTIFIER {
            if malformed, _ := malformedIndexToken(token, previous, false, budget); malformed {
                p.NotifyErrorListeners("invalid entity_group member index", token, nil)
                return
            }
        }
        previous = token
    }
}

// Only contextual branch bodies inherit their input rowset. Ordinary sources
// and scalar parentheses must continue to require a tabular source.
func (p *KQLParser) implicitInputAhead() bool {
    ctx := p.GetParserRuleContext()
    if ctx == nil { return false }
    switch ctx.GetParent().(type) {
    case *ForkBranchContext, *FacetOperatorContext, *MvApplyOperatorContext:
        return isKQLImplicitInputOperatorText(p.GetTokenStream().LT(1).GetText())
    }
    return false
}

// Contextual operators remain identifier tokens outside operator positions.
// Check the fixed width before materializing the token's text.
func (p *KQLParser) contextualOperatorAhead(name string) bool {
    token := p.GetTokenStream().LT(1)
    return token != nil && token.GetTokenType() == KQLParserIDENTIFIER &&
        token.GetStop()-token.GetStart()+1 == len(name) && token.GetText() == name
}

// Native union hints admit only the two documented decimal-valued names in this lane.
func (p *KQLParser) nativeUnionHintNameAhead() bool {
    const (
        concurrencyName = "concurrency"
        spreadName      = "spread"
    )
    if !p.nativeSyntaxExpressions {
        return false
    }
    token := p.GetTokenStream().LT(1)
    if token == nil || token.GetTokenType() != KQLParserIDENTIFIER {
        return false
    }
    switch token.GetStop() - token.GetStart() + 1 {
    case len(spreadName), len(concurrencyName):
    default:
        return false
    }
    switch token.GetText() {
    case concurrencyName, spreadName:
        return true
    default:
        return false
    }
}

// This fixed-width check does not materialize arbitrary authored option text.
// KQL keywords and the documented kind value are case-sensitive.
func (p *KQLParser) makeSeriesNonemptyAhead() bool {
    token := p.GetTokenStream().LT(1)
    return token != nil && token.GetStop()-token.GetStart()+1 == len("nonempty") && token.GetText() == "nonempty"
}

// A bare kind=value followed by ON is an incomplete parameter, not an
// aggregation alias. Actual aliases such as kind=count() remain available.
func (p *KQLParser) makeSeriesMissingAggregationAhead() bool {
    stream := p.GetTokenStream()
    return stream.LA(1) == KQLParserKIND && stream.LA(2) == KQLParserASSIGN && stream.LA(4) == KQLParserON
}

func (p *KQLParser) queryParameterDefaultConstructorAhead() bool {
    name, open := p.GetTokenStream().LT(1), p.GetTokenStream().LT(2)
    if name == nil || open == nil || open.GetTokenType() != KQLParserLPAREN || name.GetStop()+1 != open.GetStart() { return false }
	switch name.GetText() {
	case "bool", "date", "datetime", "decimal", "double", "guid", "int", "long", "real", "time", "timespan":
        return true
    }
    return false
}

func (p *KQLParser) queryParameterDefaultDynamicConstructorAhead() bool {
	name, open := p.GetTokenStream().LT(1), p.GetTokenStream().LT(2)
	if name == nil || name.GetTokenType() != KQLParserTYPE_DYNAMIC || open == nil || open.GetTokenType() != KQLParserLPAREN {
		return false
	}
	sign := p.GetTokenStream().LT(3)
	if sign != nil && sign.GetTokenType() == KQLParserMINUS {
		value := p.GetTokenStream().LT(4)
		return value != nil && queryParameterDefaultSignedNumeric(value.GetTokenType(), value.GetText())
	}
	return true
}

func (p *KQLParser) queryParameterDefaultDynamicNegativeNumberAhead() bool {
	sign, value := p.GetTokenStream().LT(1), p.GetTokenStream().LT(2)
	if sign == nil || value == nil || sign.GetTokenType() != KQLParserMINUS {
		return false
	}
	return queryParameterDefaultSignedNumeric(value.GetTokenType(), value.GetText())
}

// Kusto parses query-parameter signs only when they touch their literal.
func (p *KQLParser) queryParameterDefaultSignAdjacent() bool {
	sign, value := p.GetTokenStream().LT(1), p.GetTokenStream().LT(2)
	return sign != nil && value != nil &&
		(sign.GetTokenType() == KQLParserPLUS || sign.GetTokenType() == KQLParserMINUS) &&
		sign.GetStop()+1 == value.GetStart() && queryParameterDefaultSignedLiteral(value.GetTokenType(), value.GetText())
}

func queryParameterDefaultSignedLiteral(tokenType int, text string) bool {
	if queryParameterDefaultSignedNumeric(tokenType, text) {
		return true
	}
	return tokenType == KQLParserTIMESPAN_SHORT && text != "" && text[0] >= '0' && text[0] <= '9'
}

func queryParameterDefaultSignedNumeric(tokenType int, text string) bool {
	if text == "" || text[0] < '0' || text[0] > '9' {
		return false
	}
	switch tokenType {
	case KQLParserINT_NUMBER, KQLParserLONG_NUMBER, KQLParserREAL_NUMBER,
		KQLParserDECIMAL_NUMBER, KQLParserHEX_NUMBER:
		return true
	default:
		return false
	}
}

// Kusto's constructor-default parser doesn't allow its opaque body to span lines.
func (p *KQLParser) queryParameterDefaultConstructorTokenAllowed() bool {
	previous, current := p.GetTokenStream().LT(-1), p.GetTokenStream().LT(1)
	if previous == nil || current == nil || previous.GetLine() != current.GetLine() {
		return false
	}
	switch current.GetTokenType() {
	case KQLParserSTRING_LITERAL, KQLParserVERBATIM_STRING, KQLParserMULTILINE_STRING:
		text := current.GetText()
		if charged, ok := p.GetTokenStream().(*budgetTokenStream); ok {
			charged.budget.reserveWork(len(text))
		}
		for i := 0; i < len(text); i++ {
			if text[i] == ')' {
				return false
			}
		}
	}
	return true
}

func (p *KQLParser) queryParameterDefaultConstructorCloseOnSameLine() bool {
	previous, current := p.GetTokenStream().LT(-1), p.GetTokenStream().LT(1)
	return previous != nil && current != nil && previous.GetLine() == current.GetLine()
}

func (p *KQLParser) queryParametersDeclarationAhead() bool {
    name, open := p.GetTokenStream().LT(1), p.GetTokenStream().LT(2)
    if name == nil || open == nil || open.GetTokenType() != KQLParserLPAREN {
        return false
    }
    return name.GetText() == "query_parameters"
}

func (p *KQLParser) scanOutputAhead() bool {
    token := p.GetTokenStream().LT(1)
    if token == nil || token.GetStop()-token.GetStart()+1 > 4 { return false }
    switch token.GetText() { case "all", "last", "none": return true }
    return false
}


}

// =============================================================================
// KQL (Kusto Query Language) Parser Grammar
// Production-ready parser for Microsoft Sentinel / Azure Data Explorer queries
// =============================================================================

// -----------------------------------------------------------------------------
// ENTRY POINT
// A KQL query consists of optional statements followed by a tabular expression
// -----------------------------------------------------------------------------

query
    : statement* tabularExpression? EOF
    ;

// -----------------------------------------------------------------------------
// STATEMENTS
// Let statements, set statements, etc.
// -----------------------------------------------------------------------------

statement
    : letStatement SEMICOLON?
    | setStatement SEMICOLON?
    | aliasStatement SEMICOLON?
    | declareStatement SEMICOLON?
    | patternStatement SEMICOLON?
    | restrictStatement SEMICOLON?
    ;

// Prefer the complete union RHS before expressions, where UNION is also an identifier.
letStatement
@after {p.validateQuotedLetBinding($ctx)}
    : LET (identifier | QUOTED_IDENTIFIER) ASSIGN entityGroupDeclaration
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN unionOperator (PIPE tabularOperator)*
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN LPAREN functionParameters? RPAREN
        ( LBRACE
            ( unionOperator (PIPE tabularOperator)* SEMICOLON?
            | tabularExpression
            | expression
            )
          RBRACE
        | functionBody
        )
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN expression
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN tabularExpression
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN LBRACE tabularExpression RBRACE
    | LET (identifier | QUOTED_IDENTIFIER) ASSIGN viewExpression
    ;

entityGroupDeclaration
@init {p.entityGroupExpressionDepth++; defer func() { p.entityGroupExpressionDepth-- }()}
    : IDENTIFIER ENTITY_GROUP_OPEN entityGroupMember (COMMA entityGroupMember)* RBRACKET
    ;

entityGroupMember
@after {p.validateEntityGroupMember($ctx)}
    : QUOTED_IDENTIFIER
    | expression
    ;

// Function-local declarations require terminators; the final expression may be
// scalar, tabular, or absent. Keep the existing simple tabular alternative above
// for consumers of LetStatementContext.TabularExpression.
functionBody
    : CLIENT_PARAMETER // The lexer coalesces an unspaced single-name body, e.g. {t}.
    | LBRACE functionBodyLet* (unionOperator (PIPE tabularOperator)* | tabularExpression | expression)? SEMICOLON? RBRACE
    ;

// Keep union-first prediction consistent with top-level let declarations.
functionBodyLet
@after {p.validateQuotedLetBinding($ctx)}
    : LET (identifier | QUOTED_IDENTIFIER) ASSIGN (entityGroupDeclaration | unionOperator (PIPE tabularOperator)* | LPAREN functionParameters? RPAREN functionBody | viewExpression | tabularExpression | expression) SEMICOLON
    ;

setStatement
    : SET identifier ((ASSIGN | EQ) expression)?
    ;

aliasStatement
    : ALIAS identifier ASSIGN expression
    ;

declareStatement
    : DECLARE PATTERN identifier ASSIGN patternDefinition
    | DECLARE {p.queryParametersDeclarationAhead()}? identifier LPAREN queryParameterDeclaration (COMMA queryParameterDeclaration)* RPAREN
    | DECLARE identifier COLON typeSpecifier
    ;

queryParameterDeclaration
    : queryParameterName COLON typeSpecifier (ASSIGN queryParameterDefault)?
    ;

queryParameterName
    : identifier
    | QUOTED_IDENTIFIER
    ;

// Kusto's query-parameter parser accepts a wider set of typed constructor
// bodies than ordinary scalar literals. The constructor body is balanced only
// at its outer parentheses: Parse accepts opaque punctuation and collection
// delimiters, while nested calls such as int(foo(1)) are rejected. This rule
// records that syntax without evaluating it or asserting type compatibility.
queryParameterDefault
    : ({p.queryParameterDefaultSignAdjacent()}? (PLUS | MINUS))? literal
    | {p.queryParameterDefaultDynamicConstructorAhead()}? TYPE_DYNAMIC LPAREN ({p.queryParameterDefaultDynamicNegativeNumberAhead()}? MINUS)? literal RPAREN
    | {p.queryParameterDefaultConstructorAhead()}? typeSpecifier LPAREN queryParameterDefaultConstructorBody {p.queryParameterDefaultConstructorCloseOnSameLine()}? RPAREN
    | TYPEOF LPAREN typeSpecifier RPAREN
    | identifier
    ;

queryParameterDefaultConstructorBody
    : ({p.queryParameterDefaultConstructorTokenAllowed()}? ~(LPAREN | RPAREN))*
    ;

patternStatement
    : PATTERN identifier patternDefinition
    ;

restrictStatement
    : RESTRICT ACCESS TO LPAREN identifierList RPAREN
    ;

// Preserve the simple tabular accessor while allowing the full function body.
viewExpression
    : VIEW LPAREN RPAREN LBRACE unionOperator (PIPE tabularOperator)* SEMICOLON? RBRACE
    | VIEW LPAREN RPAREN LBRACE tabularExpression RBRACE
    | VIEW LPAREN RPAREN functionBody
    ;

patternDefinition
    : LPAREN patternParam (COMMA patternParam)* RPAREN
    ;

patternParam
    : identifier (COLON typeSpecifier)?
    ;

// -----------------------------------------------------------------------------
// TABULAR EXPRESSION
// The core query structure: table | operator | operator ...
// -----------------------------------------------------------------------------

tabularExpression
    : {p.implicitInputAhead()}? implicitInputOperators
    | {!p.implicitInputAhead()}? tabularSource (PIPE tabularOperator)*
    ;

tabularSource
    : searchOperator
    | {p.nativeSyntaxExpressions || p.searchPredicateDepth > 0}? unionOperator
    | {!p.nativeSyntaxExpressions || p.GetTokenStream().LA(1) != KQLParserUNION}?
      (tableName | functionCall | LPAREN tabularExpression RPAREN) ({p.GetTokenStream().LA(1) == KQLParserDOT}? postfixOperator)*
    | RANGE identifier FROM expression TO expression STEP expression
    | PRINT printArgList
    | datatable
    | externalData
    | materializeExpression
    ;

tableName
    : qualifiedTableName
    | databaseTableName
    | identifier
    | QUOTED_IDENTIFIER
    ;

// A table in another scope: workspace("w").T, app("a").T, database("d").T,
// cluster("c").database("d").T
qualifiedTableName
    : tableScope (DOT tableScope)* DOT (identifier | QUOTED_IDENTIFIER | WITH_SOURCE)
    ;

tableScope
    : identifier LPAREN (STRING_LITERAL | VERBATIM_STRING) RPAREN
    ;

databaseTableName
    : (identifier | QUOTED_IDENTIFIER) DOT (identifier | QUOTED_IDENTIFIER) DOT (identifier | QUOTED_IDENTIFIER)   // cluster.database.table
    | (identifier | QUOTED_IDENTIFIER) DOT (identifier | QUOTED_IDENTIFIER)                                      // database.table
    ;

materializeExpression
    : MATERIALIZE LPAREN tabularExpression RPAREN
    ;

// -----------------------------------------------------------------------------
// TABULAR OPERATORS
// All KQL operators that transform tabular data
// -----------------------------------------------------------------------------

tabularOperator
    : whereOperator
    | searchOperator
    | projectOperator
    | projectAwayOperator
    | projectKeepOperator
    | projectRenameOperator
    | projectReorderOperator
    | extendOperator
    | summarizeOperator
    | sortOperator
    | topOperator
    | topHittersOperator
    | topNestedOperator
    | takeOperator
    | distinctOperator
    | reduceOperator
    | countOperator
    | joinOperator
    | unionOperator
    | lookupOperator
    | parseOperator
    | parseKvOperator
    | mvExpandOperator
    | mvApplyOperator
    | evaluateOperator
    | facetOperator
    | forkOperator
    | partitionOperator
    | scanOperator
    | serializeOperator
    | sampleOperator
    | sampleDistinctOperator
    | makeSeriesOperator
    | findOperator
    | getschemaOperator
    | renderOperator
    | consumeOperator
    | invokeOperator
    | asOperator
    | graphOperator
    ;

// -----------------------------------------------------------------------------
// WHERE OPERATOR
// Filters rows based on predicate
// -----------------------------------------------------------------------------

whereOperator
    : WHERE expression
    | {p.contextualOperatorAhead("filter")}? IDENTIFIER expression
    ;

// -----------------------------------------------------------------------------
// SEARCH OPERATOR
// Full-text search across columns
// -----------------------------------------------------------------------------

searchOperator
    : SEARCH searchKind? (IN LPAREN searchTableSource (COMMA searchTableSource)* RPAREN)? searchPredicate
    ;

// Opaque search predicates have search-local column terms and adjacent strings.
// Ordinary where/expression rules deliberately do not accept column:term syntax.
searchPredicate
@init { p.searchPredicateDepth++; defer func() { p.searchPredicateDepth-- }() }
    : searchOrExpression ;
searchOrExpression : searchAndExpression (OR searchAndExpression)* ;
searchAndExpression : searchNotExpression (AND searchNotExpression)* ;
searchNotExpression : NOT searchNotExpression | searchAtom ;
searchAtom
    : LPAREN searchPredicate RPAREN
    | (identifier | QUOTED_IDENTIFIER) COLON searchStringTerm
    | searchStringTerm
    | comparisonExpression
    ;
searchStringTerm : (STRING_LITERAL | VERBATIM_STRING | MULTILINE_STRING)+ ;

// These remain unresolved source fragments. Literal qualifier names/ordering
// and contiguous wildcard components are checked by the shared search validator.
searchTableSource : (searchQualifier DOT)* searchTableComponent (DOT searchTableComponent)* ;
searchQualifier : identifier LPAREN searchStringTerm RPAREN ;
searchTableComponent : identifier (STAR identifier?)* | STAR (identifier STAR?)* | QUOTED_IDENTIFIER ;

searchKind
    : KIND ASSIGN identifier
    ;

tableList
    : tableName (COMMA tableName)*
    ;

// -----------------------------------------------------------------------------
// PROJECT OPERATORS
// Column selection and transformation
// -----------------------------------------------------------------------------

projectOperator
    : PROJECT projectItemList
    ;

projectAwayOperator
    : PROJECT_AWAY identifierOrWildcardList
    ;

projectKeepOperator
    : PROJECT_KEEP identifierOrWildcardList
    ;

projectRenameOperator
    : PROJECT_RENAME renameList
    ;

projectReorderOperator
    : PROJECT_REORDER (projectReorderItem (COMMA projectReorderItem)*)?
    ;

projectReorderItem
    : (identifierOrWildcard | QUOTED_IDENTIFIER) projectReorderDirection?
    ;

projectReorderDirection
    : ASC
    | DESC
    | IDENTIFIER MINUS (ASC | DESC)
    ;

projectItemList
    : projectItem (COMMA projectItem)*
    ;

columnName
    : identifier | QUOTED_IDENTIFIER
    ;

projectItem
    : expression (AS columnName)?
    | columnName ASSIGN expression
    ;

identifierOrWildcardList
    : (identifierOrWildcard | QUOTED_IDENTIFIER) (COMMA (identifierOrWildcard | QUOTED_IDENTIFIER))*
    ;

identifierOrWildcard
    : identifier
    | STAR
    | identifier STAR        // prefix*
    | STAR identifier        // *suffix
    | identifier STAR identifier  // contains pattern
    ;

renameList
    : renameItem (COMMA renameItem)*
    ;

renameItem
    : columnName ASSIGN columnName
    ;

// -----------------------------------------------------------------------------
// EXTEND OPERATOR
// Add computed columns
// -----------------------------------------------------------------------------

extendOperator
    : EXTEND extendItemList
    ;

extendItemList
    : extendItem (COMMA extendItem)*
    ;

extendItem
    : columnName ASSIGN expression
    | expression (AS columnName)?
    ;

// -----------------------------------------------------------------------------
// SUMMARIZE OPERATOR
// Aggregation
// -----------------------------------------------------------------------------

summarizeOperator
    : SUMMARIZE summarizeHints? aggregationList (BY groupByList)?
    ;

summarizeHints
    : HINT_DOT identifier ASSIGN expression
    | MATERIALIZED_BOOL_HINT
    ;

aggregationList
    : aggregationItem (COMMA aggregationItem)*
    ;

aggregationNameList
    : LPAREN columnName (COMMA columnName)* RPAREN
    ;

aggregationItem
    : aggregationNameList ASSIGN aggregationFunction
    | columnName ASSIGN aggregationFunction
    | aggregationFunction (AS columnName)?
    ;

aggregationFunction
    : functionCall
    | expression
    ;

groupByList
    : groupByItem (COMMA groupByItem)*
    ;

groupByItem
    : expression (AS columnName)?
    | columnName ASSIGN expression
    ;

// -----------------------------------------------------------------------------
// SORT OPERATOR
// Order rows
// -----------------------------------------------------------------------------

sortOperator
    : (SORT | ORDER) BY sortList
    ;

sortList
    : sortItem (COMMA sortItem)*
    ;

sortItem
    : expression sortDirection? nullsPosition?
    ;

sortDirection
    : ASC
    | DESC
    ;

nullsPosition
    : NULLS FIRST
    | NULLS LAST
    ;

// -----------------------------------------------------------------------------
// TOP OPERATOR
// Top N rows
// -----------------------------------------------------------------------------

topOperator
    : TOP expression BY sortList
    ;

topHittersOperator
    : TOP_HITTERS expression OF expression (BY expression)?
    ;

topNestedOperator
    : TOP_NESTED topNestedClause (COMMA topNestedClause)*
    ;

topNestedClause
    : (OF identifier)? expression BY expression (ASC | DESC)? (WITH OTHERS ASSIGN expression)?
    ;


// -----------------------------------------------------------------------------
// TAKE / LIMIT OPERATOR
// Limit number of rows
// -----------------------------------------------------------------------------

takeOperator
    : (TAKE | LIMIT) expression
    ;

// -----------------------------------------------------------------------------
// DISTINCT OPERATOR
// Remove duplicate rows
// -----------------------------------------------------------------------------

distinctOperator
    : DISTINCT distinctColumns?
    ;

distinctColumns
    : identifierOrWildcardList
    | STAR
    | distinctItemList
    ;

distinctItemList
    : distinctItem (COMMA distinctItem)*
    ;

distinctItem
    : expression
    | columnName ASSIGN expression
    ;

// -----------------------------------------------------------------------------
// COUNT OPERATOR
// Count rows
// -----------------------------------------------------------------------------

countOperator
    : COUNT
    ;

// -----------------------------------------------------------------------------
// JOIN OPERATOR
// Combine tables
// -----------------------------------------------------------------------------

joinOperator
    : JOIN joinKind? joinHints? LPAREN tabularExpression RPAREN ON joinCondition
    | JOIN joinKind? joinHints? tableName ON joinCondition
    ;

joinKind
    : KIND ASSIGN joinFlavor
    ;

joinFlavor
    : INNER
    | OUTER
    | LEFT
    | RIGHT
    | FULL
    | LEFTSEMI
    | RIGHTSEMI
    | LEFTANTI
    | RIGHTANTI
    | LEFTOUTER
    | RIGHTOUTER
    | FULLOUTER
    | INNERUNIQUE
    | ANTI
    | SEMI
    ;

joinHints
    : joinHint+
    ;

joinHint
    : HINT_DOT identifier ASSIGN expression
    | MATERIALIZED_BOOL_HINT
    ;

joinCondition
    : joinAttribute ((COMMA | AND) joinAttribute)*
    | expression
    ;

joinAttribute
    : (identifier | QUOTED_IDENTIFIER)
    | DOLLAR LEFT DOT (identifier | QUOTED_IDENTIFIER) EQ DOLLAR RIGHT DOT (identifier | QUOTED_IDENTIFIER)
    | LPAREN joinAttribute (AND joinAttribute)* RPAREN
    ;


// -----------------------------------------------------------------------------
// UNION OPERATOR
// Combine multiple tables
// -----------------------------------------------------------------------------

unionOperator
    : UNION unionParameters? unionTables
    ;

unionParameters
    : unionParameter+
    ;

unionParameter
    : KIND ASSIGN identifier
    | WITH_SOURCE ASSIGN identifier
    | IS_FUZZY ASSIGN booleanLiteral
    | {p.nativeSyntaxExpressions}? HINT_DOT {p.nativeUnionHintNameAhead()}? IDENTIFIER ASSIGN INT_NUMBER
    ;


unionTables
    : unionTable (COMMA unionTable)*
    ;

unionTable
    : {p.searchPredicateDepth > 0}? searchTableSource
    | LPAREN tabularExpression RPAREN
    | (tableName
       | {p.nativeSyntaxExpressions && p.GetTokenStream().LA(1) == KQLParserIDENTIFIER && p.GetTokenStream().LA(2) == KQLParserLPAREN}? functionCall)
      ({p.GetTokenStream().LA(1) == KQLParserDOT}? postfixOperator)*
    | WITH_SOURCE
    ;

// -----------------------------------------------------------------------------
// LOOKUP OPERATOR
// Enrich data from dimension table
// -----------------------------------------------------------------------------

lookupOperator
    : LOOKUP lookupKind? LPAREN tabularExpression RPAREN ON lookupCondition
    | LOOKUP lookupKind? tableName ON lookupCondition
    ;

lookupKind
    : KIND ASSIGN identifier
    ;

lookupCondition
    : joinCondition
    ;

// -----------------------------------------------------------------------------
// PARSE OPERATOR
// Extract data from strings
// -----------------------------------------------------------------------------

parseOperator
    : PARSE parseKind? expression WITH? parsePattern
    | PARSE_WHERE parseKind? expression WITH? parsePattern
    ;

parseKind
    : KIND ASSIGN identifier
    ;

parsePattern
    : parsePatternItem+
    ;

parsePatternItem
    : STRING_LITERAL
    | VERBATIM_STRING
    | STAR
    | identifier COLON typeSpecifier?
    ;

parseKvOperator
    : PARSE_KV expression AS LPAREN kvPairList RPAREN parseKvParameters?
    ;

kvPairList
    : kvPair (COMMA kvPair)*
    ;

kvPair
    : (identifier | QUOTED_IDENTIFIER) COLON typeSpecifier
    ;

parseKvParameters
    : WITH LPAREN (parseKvParam (COMMA parseKvParam)*)? RPAREN
    ;

parseKvParam
    : identifier ASSIGN expression
    ;

// -----------------------------------------------------------------------------
// MV-EXPAND OPERATOR
// Expand multi-value columns
// -----------------------------------------------------------------------------

mvExpandOperator
    : (MV_EXPAND | {p.contextualOperatorAhead("mvexpand")}? IDENTIFIER) mvExpandKind? mvExpandParams? mvExpandItemList limitClause?
    ;

mvExpandKind
    : KIND ASSIGN identifier
    ;

mvExpandParams
    : BAG_EXPANSION ASSIGN identifier
    | WITH_ITEMINDEX ASSIGN (identifier | QUOTED_IDENTIFIER)
    ;


mvExpandItemList
    : mvExpandItem (COMMA mvExpandItem)*
    ;

mvExpandItem
    : expression (TO TYPEOF LPAREN typeSpecifier RPAREN)?
    | (identifier | QUOTED_IDENTIFIER) ASSIGN expression (TO TYPEOF LPAREN typeSpecifier RPAREN)?
    ;

limitClause
    : LIMIT expression
    ;

// -----------------------------------------------------------------------------
// MV-APPLY OPERATOR
// Apply subquery to each multi-value element
// -----------------------------------------------------------------------------

mvApplyOperator
    : (MV_APPLY | {p.contextualOperatorAhead("mvapply")}? IDENTIFIER) mvApplyItemList mvApplyOnClause? LPAREN tabularExpression RPAREN
    ;

mvApplyItemList
    : mvApplyItem (COMMA mvApplyItem)*
    ;

mvApplyItem
    : expression (TO TYPEOF LPAREN typeSpecifier RPAREN)? (AS identifier)?
    | identifier ASSIGN expression (TO TYPEOF LPAREN typeSpecifier RPAREN)?
    ;

mvApplyOnClause
    : ON identifierList?
    ;

// -----------------------------------------------------------------------------
// EVALUATE OPERATOR
// Call plugin functions
// -----------------------------------------------------------------------------

evaluateOperator
    : EVALUATE evaluateHints? functionCall
    ;

evaluateHints
    : HINT_DOT identifier ASSIGN expression
    | MATERIALIZED_BOOL_HINT
    ;

// -----------------------------------------------------------------------------
// FACET OPERATOR
// Group and summarize by multiple columns
// -----------------------------------------------------------------------------

facetOperator
    : FACET BY identifierList (WITH LPAREN tabularExpression RPAREN)?
    ;

// -----------------------------------------------------------------------------
// FORK OPERATOR
// Split query into multiple branches
// -----------------------------------------------------------------------------

forkOperator
    : FORK forkBranch+
    ;

forkBranch
    : LPAREN tabularExpression RPAREN
    ;

// -----------------------------------------------------------------------------
// PARTITION OPERATOR
// Parallel processing by partition key
// -----------------------------------------------------------------------------

partitionOperator
    : PARTITION partitionHints? BY expression LPAREN tabularExpression RPAREN
    ;

partitionHints
    : HINT_DOT identifier ASSIGN expression
    | MATERIALIZED_BOOL_HINT
    ;

// -----------------------------------------------------------------------------
// SCAN OPERATOR
// Stateful row-by-row processing
// -----------------------------------------------------------------------------

scanOperator
    : SCAN scanParams? scanDeclare? WITH LPAREN scanStepList RPAREN
    ;

scanParams
    : WITH_MATCH_ID ASSIGN identifier
    ;


scanDeclare
    : DECLARE LPAREN scanDeclareItem (COMMA scanDeclareItem)* RPAREN
    ;

scanDeclareItem
    : identifier COLON typeSpecifier (ASSIGN expression)?
    ;

scanStepList
    : scanStep (COMMA? scanStep)*
    ;

scanStep
    : STEP identifier (OUTPUT ASSIGN {p.scanOutputAhead()}? (identifier | LAST))? COLON expression
      (SEMICOLON | ARROW (scanStepAssignments SEMICOLON | LBRACE scanAction+ RBRACE))
    ;


scanAction
    : identifier ASSIGN expression SEMICOLON?
    ;

// -----------------------------------------------------------------------------
// SERIALIZE OPERATOR
// Mark for ordered processing
// -----------------------------------------------------------------------------

serializeOperator
    : SERIALIZE extendItemList?
    ;

// -----------------------------------------------------------------------------
// SAMPLE OPERATORS
// Random sampling
// -----------------------------------------------------------------------------

sampleOperator
    : SAMPLE expression
    ;

sampleDistinctOperator
    : SAMPLE_DISTINCT expression OF (identifier | QUOTED_IDENTIFIER)
    ;

// -----------------------------------------------------------------------------
// MAKE-SERIES OPERATOR
// Create time series
// -----------------------------------------------------------------------------

makeSeriesOperator
    : MAKE_SERIES makeSeriesParams? makeSeriesItemList makeSeriesOnClause
    ;

makeSeriesItemList
    : makeSeriesItem (COMMA makeSeriesItem)*
    ;

makeSeriesItem
    : {!p.makeSeriesMissingAggregationAhead()}? ((identifier | QUOTED_IDENTIFIER) ASSIGN)? aggregationFunction (DEFAULT ASSIGN expression)?
    ;

makeSeriesOnClause
    : ON expression (FROM expression)? (TO expression)? STEP expression (BY groupByList)?
    ;

makeSeriesParams
    : KIND ASSIGN {p.makeSeriesNonemptyAhead()}? identifier
    ;

// -----------------------------------------------------------------------------
// FIND OPERATOR
// Search across multiple tables
// -----------------------------------------------------------------------------

findOperator
    : FIND findParams? (IN LPAREN tableList RPAREN)? WHERE expression (PROJECT projectItemList)?
    ;

findParams
    : WITH_SOURCE ASSIGN identifier
    | DATA_SCOPE ASSIGN identifier
    ;


// -----------------------------------------------------------------------------
// GETSCHEMA OPERATOR
// Return schema information
// -----------------------------------------------------------------------------

getschemaOperator
    : GETSCHEMA
    ;

// -----------------------------------------------------------------------------
// RENDER OPERATOR
// Visualization hint
// -----------------------------------------------------------------------------

renderOperator
    : RENDER identifier renderProperties?
    ;

renderProperties
    : WITH LPAREN renderProperty (COMMA renderProperty)* RPAREN
    ;

renderProperty
    : identifier ASSIGN expression
    ;

// -----------------------------------------------------------------------------
// CONSUME OPERATOR
// Force execution without returning results
// -----------------------------------------------------------------------------

consumeOperator
    : CONSUME (DECODEBLOCKS ASSIGN booleanLiteral)?
    ;


// -----------------------------------------------------------------------------
// INVOKE OPERATOR
// Call stored function with current table
// -----------------------------------------------------------------------------

invokeOperator
    : INVOKE functionCall
    ;

// -----------------------------------------------------------------------------
// AS OPERATOR
// Name the result for subsequent use
// -----------------------------------------------------------------------------

asOperator
    : AS asMaterializedHint? (identifier | QUOTED_IDENTIFIER)
    ;

// This parameter accepts boolean tokens, including lowercase contiguous
// bool(...) lexical literals. Their contents are opaque in Kusto.
asMaterializedHint
    : HINT_DOT {p.GetTokenStream().LT(1).GetText() == "materialized"}? IDENTIFIER ASSIGN
      booleanLiteral
    | MATERIALIZED_BOOL_HINT
    ;

// -----------------------------------------------------------------------------
// GRAPH OPERATORS
// Graph query support
// -----------------------------------------------------------------------------

graphOperator
    : makeGraphOperator
    | graphMatchOperator
    | graphShortestPathsOperator
    | graphToTableOperator
    ;

makeGraphOperator
    : MAKE_GRAPH identifier ARROW identifier WITH tableName ON identifier
    ;

graphMatchOperator
    : GRAPH_MATCH graphPattern (PROJECT projectItemList)? (WHERE expression)?
    ;

graphPattern
    : graphPatternElement+
    ;

graphPatternElement
    : LPAREN identifier (COLON identifier)? RPAREN graphEdge?
    ;

graphEdge
    : MINUS LBRACKET identifier? (COLON identifier)? RBRACKET ARROW graphPatternElement
    | LT MINUS LBRACKET identifier? (COLON identifier)? RBRACKET MINUS graphPatternElement
    ;

graphShortestPathsOperator
    : GRAPH_SHORTEST_PATHS graphPattern (PROJECT projectItemList)?
    ;

graphToTableOperator
    : GRAPH_TO_TABLE graphToTableParams
    ;

graphToTableParams
    : (NODES | EDGES) (AS identifier)?
    ;


// -----------------------------------------------------------------------------
// DATATABLE
// Inline table definition
// -----------------------------------------------------------------------------

datatable
@after {p.validateDatatableRows($ctx)}
    : DATATABLE LPAREN datatableSchema RPAREN (LBRACKET datatableRows RBRACKET | QUOTED_IDENTIFIER)
    ;


datatableSchema
    : datatableColumn (COMMA datatableColumn)*
    ;

datatableColumn
    : (identifier | QUOTED_IDENTIFIER) COLON typeSpecifier
    ;

datatableRows
    : (literal (COMMA literal)*)?
    ;

// -----------------------------------------------------------------------------
// EXTERNAL DATA
// Query external data sources
// -----------------------------------------------------------------------------

externalData
@after {p.validateNativeExternalData($ctx)}
    : EXTERNALDATA LPAREN datatableSchema RPAREN LBRACKET (externalDataUri (COMMA externalDataUri)* COMMA?)? RBRACKET externalDataOptions?
    ;

externalDataUri
    : STRING_LITERAL
    | VERBATIM_STRING
    | MULTILINE_STRING
    | expression (PIPE tabularOperator)*
    | tabularExpression
    ;

externalDataOptions
    : WITH LPAREN externalDataOption (COMMA externalDataOption)* RPAREN
    ;

externalDataOption
    : identifier ASSIGN expression
    ;

// -----------------------------------------------------------------------------
// PRINT
// Output literal values
// -----------------------------------------------------------------------------

printArgList
    : printArg (COMMA printArg)*
    ;

printArg
    : (identifier | QUOTED_IDENTIFIER) ASSIGN expression
    | expression
    ;

// -----------------------------------------------------------------------------
// EXPRESSIONS
// Full expression support with proper precedence
// -----------------------------------------------------------------------------

expression
    : orExpression
    ;

orExpression
    : andExpression (OR andExpression)*
    ;

andExpression
    : notExpression (AND notExpression)*
    ;

notExpression
    : NOT notExpression
    | comparisonExpression
    ;

comparisonExpression
    : additiveExpression comparisonOperator additiveExpression
    | additiveExpression BETWEEN LPAREN additiveExpression DOTDOT additiveExpression RPAREN
    | additiveExpression NOT_BETWEEN LPAREN additiveExpression DOTDOT additiveExpression RPAREN
    | additiveExpression IN LPAREN expressionList RPAREN
    | additiveExpression IN tableName
    | additiveExpression NOT_IN LPAREN expressionList RPAREN
    | additiveExpression IN_CS LPAREN expressionList RPAREN
    | additiveExpression NOT_IN_CS LPAREN expressionList RPAREN
    | additiveExpression HAS_ANY LPAREN expressionList RPAREN
    | additiveExpression HAS_ALL LPAREN expressionList RPAREN
    | additiveExpression stringOperator additiveExpression
    | additiveExpression
    ;

comparisonOperator
    : EQ
    | NEQ
    | LT
    | GT
    | LTE
    | GTE
    | EQTILDE
    | NEQTILDE
    ;

stringOperator
    : CONTAINS
    | NOT_CONTAINS
    | CONTAINS_CS
    | NOT_CONTAINS_CS
    | HAS
    | NOT_HAS
    | HAS_CS
    | NOT_HAS_CS
    | HASPREFIX
    | NOT_HASPREFIX
    | HASPREFIX_CS
    | NOT_HASPREFIX_CS
    | HASSUFFIX
    | NOT_HASSUFFIX
    | HASSUFFIX_CS
    | NOT_HASSUFFIX_CS
    | STARTSWITH
    | NOT_STARTSWITH
    | STARTSWITH_CS
    | NOT_STARTSWITH_CS
    | ENDSWITH
    | NOT_ENDSWITH
    | ENDSWITH_CS
    | NOT_ENDSWITH_CS
    | MATCHES_REGEX
    | MATCHES
    ;

additiveExpression
    : multiplicativeExpression ((PLUS | MINUS) multiplicativeExpression)*
    ;

multiplicativeExpression
    : unaryExpression ((STAR | SLASH | PERCENT) unaryExpression)*
    ;

unaryExpression
    : MINUS unaryExpression
    | PLUS unaryExpression
    | postfixExpression
    ;

postfixExpression
    : primaryExpression postfixOperator*
    ;

postfixOperator
    : DOT propertyMemberName
    | DOT functionCall
    | LBRACKET expression RBRACKET
    | {p.entityGroupExpressionDepth > 0}? QUOTED_IDENTIFIER
    | QUESTIONDOT propertyMemberName
    ;

propertyMemberName
    : identifier | LIMIT | GETSCHEMA | ORDER | FACET | FORK | PARTITION | SCAN | SERIALIZE
    | CONSUME | ALIAS | DECLARE | PATTERN | RESTRICT | ACCESS | NULLS | TYPEOF
    | PACK | VIEW | OUTPUT | NODES | EDGES | NULL
    ;

primaryExpression
    : literal
    | {p.nativeSyntaxExpressions}? nativeCompoundStringLiteral
    | identifier
    | QUOTED_IDENTIFIER
    | CLIENT_PARAMETER
    | functionCall
    | LPAREN expression RPAREN
    | LPAREN tabularExpression RPAREN
    | caseExpression
    | iffExpression
    | toScalarExpression
    | arrayExpression
    | objectExpression
    | STAR                          // For count(*) etc
    ;

// -----------------------------------------------------------------------------
// FUNCTION CALLS
// -----------------------------------------------------------------------------

functionCall
@after {p.validateDynamicCall($ctx)}
    : (identifier | QUOTED_IDENTIFIER) LPAREN argumentList? RPAREN
    | TYPE_DYNAMIC LPAREN dynamicCallContent RPAREN
    | builtinFunction
    ;

// Dynamic scalar constructors accept opaque nested constructor material. The
// validator checks the complete original source slice after this balanced parse.
dynamicCallContent
@init {p.dynamicCallDepth++; defer func() { p.dynamicCallDepth-- }()}
    : ({p.dynamicCallDepth < 128}? LPAREN dynamicCallContent RPAREN | ~(LPAREN | RPAREN))*
    ;

builtinFunction
    : TYPEOF LPAREN typeSpecifier RPAREN
    | PACK LPAREN argumentList RPAREN
    | PACK_ALL LPAREN argumentList? RPAREN
    | BAG_PACK LPAREN argumentList RPAREN
    | MAKE_SET LPAREN argumentList RPAREN
    | MAKE_LIST LPAREN argumentList RPAREN
    ;

argumentList
    : argument (COMMA argument)*
    ;

argument
    : expression
    | (identifier | QUOTED_IDENTIFIER) ASSIGN expression
    | STAR
    ;

// -----------------------------------------------------------------------------
// SPECIAL EXPRESSIONS
// -----------------------------------------------------------------------------

caseExpression
    : CASE LPAREN caseBranch (COMMA caseBranch)* (COMMA expression)? RPAREN
    ;


caseBranch
    : expression COMMA expression
    ;

iffExpression
    : IFF LPAREN expression COMMA expression COMMA expression RPAREN
    | IIF LPAREN expression COMMA expression COMMA expression RPAREN
    ;


toScalarExpression
    : TOSCALAR LPAREN (tabularExpression | expression) RPAREN
    ;


arrayExpression
    : PACK_ARRAY LPAREN expressionList? RPAREN
    | LBRACKET expressionList? RBRACKET
    ;


objectExpression
    : LBRACE objectPropertyList? RBRACE
    ;

objectPropertyList
    : objectProperty (COMMA objectProperty)*
    ;

objectProperty
    : expression COLON expression
    | identifier COLON expression
    | STRING_LITERAL COLON expression
    ;

// -----------------------------------------------------------------------------
// FUNCTION PARAMETERS (for let statements)
// -----------------------------------------------------------------------------

functionParameters
    : functionParameter (COMMA functionParameter)*
    ;

functionParameter
    : (identifier | QUOTED_IDENTIFIER) COLON (typeSpecifier (ASSIGN expression)? | tabularParameterType)
    ;

tabularParameterType
    : LPAREN (STAR | (identifier | QUOTED_IDENTIFIER) COLON typeSpecifier (COMMA (identifier | QUOTED_IDENTIFIER) COLON typeSpecifier)*) RPAREN
    ;

// -----------------------------------------------------------------------------
// TYPE SPECIFIERS
// -----------------------------------------------------------------------------

typeSpecifier
    : TYPE_BOOL
    | TYPE_DATETIME
    | TYPE_DECIMAL
    | TYPE_DOUBLE
    | TYPE_DYNAMIC
    | TYPE_GUID
    | TYPE_INT
    | TYPE_LONG
    | TYPE_REAL
    | TYPE_STRING
    | TYPE_TIMESPAN
    | identifier          // For custom types
    ;

// -----------------------------------------------------------------------------
// LITERALS
// -----------------------------------------------------------------------------

literal
@after {p.validateDynamicLiteral($ctx)}
    : STRING_LITERAL
    | VERBATIM_STRING
    | MULTILINE_STRING
    | INT_NUMBER
    | LONG_NUMBER
    | REAL_NUMBER
    | DECIMAL_NUMBER
    | HEX_NUMBER
    | booleanLiteral
    | NULL
    | DATETIME_LITERAL
    | TIMESPAN_LITERAL
    | TIMESPAN_SHORT
    | GUID_LITERAL
    | DYNAMIC_LITERAL
    ;

booleanLiteral
    : TRUE
    | FALSE
    ;

// -----------------------------------------------------------------------------
// IDENTIFIER HELPERS
// -----------------------------------------------------------------------------

identifier
    : IDENTIFIER
    | INT_NUMBER    // Allow numeric identifiers (e.g., Sysmon-style field names)
    // Allow keywords as identifiers in certain contexts
    | WHERE | PROJECT | EXTEND | SUMMARIZE | SORT | TOP | TAKE | JOIN
    | UNION | LOOKUP | COUNT | DISTINCT | SEARCH | PARSE | EVALUATE
    | RENDER | LET | SET | AS | BY | ON | WITH | OF | DEFAULT | STEP
    | RANGE | PRINT | ASC | DESC | INNER | OUTER | LEFT | RIGHT
    | TRUE | FALSE | TYPE_STRING | TYPE_INT | TYPE_LONG | TYPE_BOOL
    | TYPE_DATETIME | TYPE_TIMESPAN | TYPE_DYNAMIC | TYPE_REAL | TYPE_DOUBLE
    | TYPE_DECIMAL | TYPE_GUID | KIND | FROM | TO
    ;

identifierList
    : identifier (COMMA identifier)*
    ;

expressionList
    : expression (COMMA expression)*
    ;

// Appended to preserve existing public rule indexes and the legacy ScanAction
// accessors. Modern assignments own no terminator; their step owns it.
scanStepAssignments
    : identifier ASSIGN expression (COMMA identifier ASSIGN expression)*
    ;

// An operator pipeline is a distinct alternative, never a fabricated table.
implicitInputOperators
    : tabularOperator (PIPE tabularOperator)*
    ;

// Reduction consumes a scalar expression, never a row-filter predicate. Its
// output is deliberately handled by the existing opaque dataflow fallback.
// Reuse the scalar named-option syntax without validating option domains.
reduceOperator
    : {p.contextualOperatorAhead("reduce")}? IDENTIFIER (KIND ASSIGN identifier)? BY expression
      (WITH externalDataOption (COMMA externalDataOption)*)?
    ;

// Appended at the grammar end to preserve every established rule index.
// Native syntax owns each authored token without presenting the run as one
// literal to semantic consumers.
nativeCompoundStringLiteral
@after {p.validateNativeCompoundString($ctx)}
    : (STRING_LITERAL | VERBATIM_STRING | MULTILINE_STRING)
      (STRING_LITERAL | VERBATIM_STRING | MULTILINE_STRING)+
    ;
