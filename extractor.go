package kql

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// MaxParseTime caps cooperative parsing checks. ANTLR may continue inside a
// prediction between checks; this is not a hard wall-clock or memory bound.
var MaxParseTime = 5 * time.Second

const (
	portablePredicateExtractionNote   = "parser-native portable predicate extraction emitted conditions"
	portableKeywordExtractionNote     = "parser-native keyword extraction emitted _keyword_ condition"
	partitionExpressionIncompleteNote = "boolean-expression: partition body has scoped filters or could not be classified, so no complete expression can be published"
)

// Condition represents a field condition extracted from a KQL query
type Condition struct {
	StageID        string           `json:"stage_id,omitempty"`
	InputScopeID   string           `json:"input_scope_id,omitempty"`
	FieldBinding   *FieldBindingRef `json:"field_binding,omitempty"`
	Field          string           `json:"field"`
	Operator       string           `json:"operator"`
	Value          string           `json:"value"`
	RHS            *Operand         `json:"rhs,omitempty"`             // Authored right operand; nil for legacy or unary conditions
	ValueReference string           `json:"value_reference,omitempty"` // Variable or symbol referenced by the value expression
	Negated        bool             `json:"negated"`
	PipeStage      int              `json:"pipe_stage"`
	LogicalOp      string           `json:"logical_op"`             // "AND" or "OR" connecting to previous condition
	Alternatives   []string         `json:"alternatives,omitempty"` // For OR conditions on same field
	IsComputed     bool             `json:"is_computed,omitempty"`  // True if field was created by extend/project
	SourceField    string           `json:"source_field,omitempty"` // Original field before transformation (for computed fields)
	Pipeline       int              `json:"pipeline"`               // Index in ParseResult.Pipelines of the pipeline the condition filters
}

// ParseResult contains all conditions extracted from the query
type ParseResult struct {
	BindingGraph *QueryBindingGraph   `json:"binding_graph,omitempty"`
	Dataflow     *QueryDataflow       `json:"dataflow,omitempty"`
	Warnings     []string             `json:"warnings,omitempty"`
	Conditions   []Condition          `json:"conditions"`
	Expression   *ConditionExpression `json:"expression,omitempty"`
	// ExpressionFragments retains filter-local Boolean trees when the parser
	// cannot publish one complete Expression. No connective is implied between
	// fragments; use ExpressionIncomplete to detect this state.
	ExpressionFragments []*ConditionExpression `json:"expression_fragments,omitempty"`
	// ExpressionIncomplete is true when the parser cannot publish one Boolean
	// expression without inventing relationships, such as filters scoped to
	// separate union inputs.
	ExpressionIncomplete bool `json:"expression_incomplete,omitempty"`
	// PartitionPredicateScopes retains predicates extracted from directly
	// parenthesized implicit-source partition bodies. These predicates are
	// local to their parent partition stage and never join the root expression.
	PartitionPredicateScopes []PartitionPredicateScope `json:"partition_predicate_scopes,omitempty"`
	// MvApplyPredicateScopes keeps expanded-subtable filters separate from root predicates.
	MvApplyPredicateScopes []MvApplyPredicateScope `json:"mv_apply_predicate_scopes,omitempty"`
	DataSources            []string                `json:"data_sources,omitempty"`         // Bounded authored physical-source inventory; ordinary let RHSs are included even if unused or shadowed. Not runtime-resolved.
	DataSourcePatterns     []string                `json:"data_source_patterns,omitempty"` // Authored wildcard source selectors; not resolved physical tables
	LetDeclarations        []LetDeclaration        `json:"let_declarations,omitempty"`
	LetStatements          []LetStatement          `json:"let_statements,omitempty"`       // KQL let variable definitions
	ComputedFields         map[string]string       `json:"computed_fields,omitempty"`      // Map of computed field name -> source field (from extend)
	ComputedExpressions    map[string]string       `json:"computed_expressions,omitempty"` // Map of computed field name -> source expression
	GroupByFields          []string                `json:"group_by_fields,omitempty"`      // Fields from summarize BY clauses
	GroupByExpressions     []string                `json:"group_by_expressions,omitempty"` // Unaliased summarize BY expressions that are not plain columns, e.g. bin(TimeGenerated,1h)
	Aggregations           []Aggregation           `json:"aggregations,omitempty"`         // Aggregations computed by summarize, in query order
	Pipelines              []Pipeline              `json:"pipelines,omitempty"`            // Tabular pipelines of the query, in query order
	Commands               []string                `json:"commands,omitempty"`             // List of commands used in the query (summarize, extend, etc.)
	ProjectedFields        []string                `json:"projected_fields,omitempty"`     // Fields selected by project operators
	Joins                  []JoinInfo              `json:"joins,omitempty"`
	Errors                 []string                `json:"errors,omitempty"`
}

// AuthoredSourceSpan is a half-open UTF-8 byte range in the original query.
type AuthoredSourceSpan struct {
	StartByte int `json:"start_byte"`
	EndByte   int `json:"end_byte"`
}

// PartitionPredicateScope retains local filters or authored incomplete context
// for one direct-root parenthesized implicit-source partition body. Conditions
// and pipelines use local numbering and contain no parent dataflow IDs or
// parser-only sources.
type PartitionPredicateScope struct {
	StageID    string             `json:"stage_id"`
	SourceSpan AuthoredSourceSpan `json:"source_span"`
	BodySpan   AuthoredSourceSpan `json:"body_span"`
	// Body and LetContextSource retain exact authored bytes. LetContext lists
	// leading declarations in order; it does not assert resolved dependencies.
	Body             string         `json:"body,omitempty"`
	LetContextSource string         `json:"let_context_source,omitempty"`
	LetContext       []LetStatement `json:"let_context,omitempty"`
	// UnresolvedLetNames are possible lexical references, including collisions
	// with column, alias or function names. Such bodies publish no predicates.
	UnresolvedLetNames []string `json:"unresolved_let_names,omitempty"`
	// LetContextIncomplete prevents certification when the enclosing context is
	// outside the reference-verified literal subset or has parse diagnostics.
	LetContextIncomplete bool                   `json:"let_context_incomplete,omitempty"`
	Conditions           []Condition            `json:"conditions,omitempty"`
	Expression           *ConditionExpression   `json:"expression,omitempty"`
	ExpressionFragments  []*ConditionExpression `json:"expression_fragments,omitempty"`
	ExpressionIncomplete bool                   `json:"expression_incomplete,omitempty"`
	Pipelines            []Pipeline             `json:"pipelines,omitempty"`
	Warnings             []string               `json:"warnings,omitempty"`
	Errors               []string               `json:"errors,omitempty"`
}

// Aggregation is one summarize aggregation and the column it outputs.
// Conditions with a higher PipeStage filter the summarized rows.
type Aggregation struct {
	Result    *AggregationResult `json:"result,omitempty"`
	StageID   string             `json:"stage_id,omitempty"`
	BindingID string             `json:"binding_id,omitempty"`
	Function  string             `json:"function"`        // Case-sensitive function symbol; legacy makeset/makelist aliases are canonicalized
	Field     string             `json:"field,omitempty"` // Aggregated column when the first argument is a plain column
	Column    string             `json:"column"`          // Output column: the alias, or KQL's default name such as count_ or dcount_Field
	PipeStage int                `json:"pipe_stage"`      // Pipeline stage of the summarize operator
	Pipeline  int                `json:"pipeline"`        // Index in ParseResult.Pipelines of the pipeline it aggregates
}

// Pipeline is a tabular pipeline: the query, or a pipeline nested in
// another, such as a union input. Pipe stages count across the whole query,
// so a stage orders operators only along the chain of pipelines that feed
// each other.
type Pipeline struct {
	Parent    int    `json:"parent"`             // Enclosing pipeline, -1 for the query
	Operator  string `json:"operator,omitempty"` // How it nests: union, join, lookup or subquery; empty for the query and parenthesized sources
	PipeStage int    `json:"pipe_stage"`         // Stage of the nesting operator in Parent
	Operators int    `json:"operators"`          // Tabular operators the pipeline applies to its source
	Source    string `json:"source,omitempty"`   // Table or let name the pipeline reads, as written; empty for expressions or unavailable authored source
}

// FieldProvenance indicates where a field originates relative to a join
type FieldProvenance string

const (
	ProvenanceMain      FieldProvenance = "main"
	ProvenanceJoined    FieldProvenance = "joined"
	ProvenanceJoinKey   FieldProvenance = "join_key"
	ProvenanceAmbiguous FieldProvenance = "ambiguous"
)

// JoinInfo captures the structured decomposition of a JOIN operator
type JoinInfo struct {
	Type          string       `json:"type"`                     // "inner", "leftouter", "leftanti", etc. (default: "innerunique")
	JoinFields    []string     `json:"join_fields,omitempty"`    // Fields from ON clause (simple identifiers)
	LeftFields    []string     `json:"left_fields,omitempty"`    // Left side of $left.X == $right.Y conditions
	RightFields   []string     `json:"right_fields,omitempty"`   // Right side of $left.X == $right.Y conditions
	RightTable    string       `json:"right_table,omitempty"`    // Table name if right side is a simple table reference
	Subsearch     *ParseResult `json:"subsearch,omitempty"`      // Recursively parsed right-side expression (if subquery)
	PipeStage     int          `json:"pipe_stage"`               // Pipeline stage where join appears
	ExposedFields []string     `json:"exposed_fields,omitempty"` // Proven final right-input columns for returned RHS; sorted, empty if unknown
}

// LetStatement captures a KQL let variable definition.
type LetStatement struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

// KQL keywords that should be excluded from conditions
// These are metadata fields or table names, not actual data fields
// Note: We don't exclude aggregation function names like "count", "sum" etc.
// because they can also be valid field names (e.g., "Count > 5" after summarize)
var kqlKeywords = map[string]bool{
	// Common table names
	"securityevent": true, "signinlogs": true, "auditlogs": true,
	"deviceevents": true, "deviceprocessevents": true, "devicenetworkevents": true,
	"devicefileevents": true, "deviceregistryevents": true, "devicelogonevent": true,
	"commoncomputerenvironment": true, "aaboracletable": true,

	// Time-related (these are typically metadata, not user data)
	"timegenerated": true, "timestamp": true, "ingestiontime": true,

	// Operators/keywords (these shouldn't appear as field names in conditions)
	"where": true, "project": true, "extend": true, "summarize": true,
	"join": true, "union": true, "let": true, "datatable": true,
	"by": true, "on": true, "with": true, "and": true, "or": true, "not": true,
	"in": true, "between": true,
}

// conditionExtractor walks the parse tree to extract conditions
type conditionExtractor struct {
	bindingContext      *kqlBindingContext
	declarationNames    map[string]bool
	budget              *parseBudget
	dataflowOperators   map[*TabularOperatorContext]dataflowOperatorInfo
	dataflowPipelines   map[*TabularExpressionContext]int
	dataflowUnionTables map[*UnionTableContext]int
	implicitInputStages map[*TabularExpressionContext]int
	mvApplyStageIDs     map[int]string
	partitionStageIDs   map[int]string
	dataflowFrames      []dataflowOwnerFrame
	aggregateLists      map[antlr.Tree]*aggregateListProgress
	aggregationContexts []*AggregationItemContext // Positional owners parallel to aggregations

	sourceOwners         *kqlSourceOwners
	authoredStream       *antlr.CommonTokenStream
	authoredRuneBytes    []int
	constructors         map[ITabularSourceContext]kqlConstructorSource
	sourceSelectors      *sourcePatternScan
	sourceAliasPipelines map[int]bool
	*BaseKQLParserListener
	conditions          []Condition
	computedFields      map[string]string // Fields created by extend/project: computed field -> source field
	computedExpressions map[string]string // Fields created by extend/project: computed field -> expression
	groupByFields       []string          // Fields from summarize BY clauses
	groupByExpressions  []string          // Unaliased summarize BY expressions that are not plain columns
	aggregations        []Aggregation     // Aggregations computed by summarize
	pipelines           []Pipeline        // Tabular pipelines, in query order
	inventorySources    []string          // Effective native source names, separate from authored graph text
	pipelineStack       []int             // Pipelines enclosing the current tree position
	operatorStages      []int             // Stages of the tabular operators enclosing the current tree position
	queryPipeline       int               // The query's own pipeline, or -1
	commands            []string          // Commands used in the query
	projectedFields     []string          // Fields selected by project operators
	joins               []JoinInfo
	currentStage        int
	inSubquery          int // depth of subquery nesting
	inLookup            int // depth of lookup operators, whose right side filters dimension rows
	inFunctionCall      int // depth of function call nesting (countif, sumif, etc.)
	negated             bool
	lastLogicalOp       string
	errors              []string
	expressionLeaves    map[IComparisonExpressionContext]*ConditionExpression
	searchLeaves        map[ISearchOperatorContext]*ConditionExpression
	searchOrder         []ISearchOperatorContext
	inSearch            int
	letNames            map[string]bool
	roleTokens          []antlr.Token
	roleAnalysis        *kqlDeclarationAnalysis
	roleScopeBuilt      bool
	ambiguousLets       map[string]bool
	membership          *membershipProtection
	typed               *typedProtection
	subqueryMarkers     []int // Rune offsets of synthetic unresolved IN-subquery literals
	unsupportedSubquery bool
	scalarScopedFilter  bool // a separately collected filter belongs to toscalar input
	emptyColumnStages   map[*TabularOperatorContext]bool
	originalQuery       string // normalized query text for extracting subexpressions
}

func (e *conditionExtractor) authoredIdentifier(ctx antlr.ParserRuleContext) string {
	if ctx == nil {
		return ""
	}
	decode := func(authored string) string {
		name := decodeKQLIdentifier(authored, e.budget)
		// Dynamic accessors are normalized by the existing simple-reference
		// path (bag['key'] -> bag.key); only a standalone authored name may
		// replace that normalized identity.
		if name == authored && strings.ContainsAny(authored, "[]()") {
			return decodeKQLIdentifier(ctx.GetText(), e.budget)
		}
		return name
	}
	if e.typed != nil && e.typed.hasOrigin(ctx) {
		return decode(e.typed.sourceOf(ctx))
	}
	if e.sourceOwners != nil {
		if authored, ok := e.sourceOwners.authoredContext(ctx, e.budget); ok {
			return decode(authored)
		}
	}
	return decodeKQLIdentifier(ctx.GetText(), e.budget)
}

// applyAuthoredOperand restores only a recognized field occurrence. Literal
// and let-definition provenance stays with typedProtection; opaque references
// are rejected by the predicate boundary before this seam.
func (e *conditionExtractor) applyAuthoredOperand(operand *Operand, tree antlr.Tree) *Operand {
	operand = e.typed.apply(operand, tree)
	if operand == nil || operand.Kind != OperandField || operand.Binding != "" || e.sourceOwners == nil {
		return operand
	}
	ctx, ok := tree.(antlr.ParserRuleContext)
	if !ok {
		return operand
	}
	authored, ok := e.sourceOwners.authoredContext(ctx, e.budget)
	if !ok {
		sourceAbort("field operand lacks authored occurrence")
	}
	copy := *operand
	copy.Source = authored
	// Typed provenance may already prove a normalized accessor/numeric
	// reference (3bag['key'] -> 3bag.key). Keep that occurrence's proof.
	if e.typed.provesReferenceIn(ctx, operand.Value) {
		return &copy
	}
	// Parentheses belong to Source, not to the field's decoded identity.
	identity := tree
	for {
		child := kqlTransparentScalarChild(identity, e.budget)
		if child == nil {
			break
		}
		identity = child
	}
	copy.Value = e.authoredIdentifier(identity.(antlr.ParserRuleContext))
	return &copy
}

func (e *conditionExtractor) applyAuthoredKQLOperand(operand kqlOperand, tree antlr.Tree) kqlOperand {
	operand.rhs = e.applyAuthoredOperand(operand.rhs, tree)
	if operand.reference && operand.rhs != nil && operand.rhs.Kind == OperandField {
		operand.text = operand.rhs.Value
	}
	return operand
}

func (e *conditionExtractor) authoredComparisonField(ctx *ComparisonExpressionContext, field string) string {
	if e.sourceOwners == nil {
		return field
	}
	for _, expression := range ctx.AllAdditiveExpression() {
		e.budget.step()
		if decodeKQLIdentifier(expression.GetText(), e.budget) == field || e.typed != nil && e.typed.sourceOf(expression) == field {
			return e.authoredIdentifier(expression)
		}
	}
	return field
}

func (e *conditionExtractor) ownsDataflow(ctx antlr.ParserRuleContext) bool {
	e.budget.step()
	if len(e.emptyColumnStages) > 0 {
		for parent := antlr.Tree(ctx); parent != nil; parent = parent.GetParent() {
			e.budget.step()
			if stage, ok := parent.(*TabularOperatorContext); ok && stage != ctx && e.emptyColumnStages[stage] {
				return false
			}
		}
	}
	if e.sourceOwners == nil && len(e.dataflowFrames) == 0 {
		// Direct predicate helpers do not enter the query listener. Their
		// existing budget and extraction behavior still applies.
		return ctx != nil
	}
	if len(e.dataflowFrames) == 0 || e.dataflowFrames[len(e.dataflowFrames)-1].ExternalChild {
		return false
	}
	if e.sourceOwners == nil || ctx == nil {
		return false
	}
	return true
}

func (e *conditionExtractor) enterDataflowOwner(ctx *TabularExpressionContext) {
	owner, ok := e.sourceOwners.Queries[ctx]
	if !ok {
		sourceAbort("tabular expression lacks authored owner")
	}
	parentExternal := len(e.dataflowFrames) != 0 && e.dataflowFrames[len(e.dataflowFrames)-1].ExternalChild
	_, joinChild := ctx.GetParent().(*JoinOperatorContext)
	e.dataflowFrames = append(e.dataflowFrames, dataflowOwnerFrame{OwnerID: owner, Pipeline: e.currentPipeline(), Selected: owner == e.sourceOwners.source.SelectedOwnerID, ExternalChild: parentExternal || joinChild})
}

func (e *conditionExtractor) leaveDataflowOwner() {
	if len(e.dataflowFrames) == 0 {
		sourceAbort("tabular owner stack underflow")
	}
	e.dataflowFrames = e.dataflowFrames[:len(e.dataflowFrames)-1]
}

// errorListener collects parse errors
type errorListener struct {
	*antlr.DefaultErrorListener
	errors      []string
	diagnostics []syntaxDiagnostic
	budget      *parseBudget
}

func (l *errorListener) SyntaxError(recognizer antlr.Recognizer, offendingSymbol interface{}, line, column int, msg string, e antlr.RecognitionException) {
	if l.budget != nil {
		l.budget.step()
		if len(l.errors) >= 32 {
			l.budget.reject("syntax error count")
		}
		if len(msg) > 1024 {
			msg = msg[:1024]
		}
	}
	diagnostic := syntaxDiagnostic{line: line, column: column}
	if parser, ok := recognizer.(antlr.Parser); ok {
		for node := antlr.Tree(parser.GetParserRuleContext()); node != nil; node = node.GetParent() {
			if l.budget != nil {
				l.budget.step()
			}
			switch node.(type) {
			case *WhereOperatorContext, *SearchOperatorContext:
				diagnostic.predicate = true
			}
		}
	}
	l.diagnostics = append(l.diagnostics, diagnostic)
	l.errors = append(l.errors, msg)
}

// normalizeQuery preprocesses a KQL query to normalize operators and functions that the parser doesn't handle well.
// This converts case-sensitive operators and special functions to their standard forms for parsing purposes.
func normalizeQuery(query string) string {
	if !utf8.ValidString(query) {
		return query
	}
	return normalize(query, false)
}

// normalize rewrites constructs the grammar does not support into ones it
// does. Unless strict, it also rescues text that is not a single query: a
// write-up before the query, escaped newlines, workbook parameters, a second
// query after the first, or a query that starts with an operator.
func normalize(query string, strict bool) string {
	return normalizeBudgeted(query, strict, nil)
}

func normalizeWithMetadata(query string, strict bool, metadata *kqlNormalizationMetadata) string {
	return normalizeBudgetedMetadata(query, strict, nil, metadata)
}

func normalizeBudgeted(query string, strict bool, budget *parseBudget) string {
	return normalizeBudgetedMetadata(query, strict, budget, nil)
}

func normalizeBudgetedMetadata(query string, strict bool, budget *parseBudget, metadata *kqlNormalizationMetadata) string {
	budget.input(query)
	budget.step()
	if !strict {
		// Select the same main query before shielding its newlines. Keep let
		// prefixes available for the existing scoped constant normalization.
		if start := skipLetStatements(query); start < len(query) {
			selected := mainQuerySpanForSource(query, budget)
			if metadata != nil && metadata.mapped != nil && metadata.mapped.Text == query {
				copySpan := selected
				*metadata.mapped = *applyKQLSourceEdits(metadata.mapped, []kqlSourceEdit{{Start: start, End: len(query), Parts: []kqlSourcePart{{Copy: &copySpan}}}}, budget)
			}
			query = query[:start] + query[selected.Start:selected.End]
		}
	}
	// Let bodies are intentionally outside the selected query. A search in the
	// selected portion must survive every later normalization rewrite.
	normalized := query
	if metadata != nil {
		normalized, metadata.membership = protectMembershipSourcesWithSource(normalized, budget, kqlRecorder(metadata, budget))
	}
	normalized, searches := protectSearchClausesWithSource(normalized, budget, kqlRecorder(metadata, budget), skipLetStatements(normalized))

	// Remove line continuation backslashes (backslash followed by newline)
	// Common in PowerShell-style queries copied from scripts
	normalized = replaceAllKQLMapped(normalized, "\\\n", "\n", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllKQLMapped(normalized, "\\\r\n", "\r\n", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Fix escaped newlines from JSON extraction - but only outside of string literals
	// This handles queries extracted from YAML/JSON where \r\n became literal characters
	if !strict {
		normalized = normalizeEscapeSequences(normalized, kqlRecorder(metadata, budget))
		budget.input(normalized)
		budget.step()
	}

	// Normalize actual UTF-8 whitespace runes that the lexer does not treat as WS.
	// Sentinel exports occasionally contain NBSP after query text.
	normalized = normalizeUnicodeWhitespace(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip documentation preambles like "Description:...Query:..."
	// These are common in documentation templates where the actual query follows "Query:"
	if !strict {
		normalized = stripDocumentationPreamble(normalized, kqlRecorder(metadata, budget))
		budget.input(normalized)
		budget.step()
	}

	// Strip leading comments to get to the actual query
	normalized = stripLeadingComments(normalized, strict, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip declare query_parameters(...) statements
	// These define query parameters but aren't needed for condition extraction
	normalized = stripDeclareStatements(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Inline lets that bind constants before later steps rewrite their
	// literals, so a condition reads a let's value as an inline literal.
	if metadata != nil {
		protection := newTypedProtection(normalized, budget)
		if metadata.typed != nil {
			for marker, origin := range metadata.typed.markers {
				budget.step()
				protection.markers[marker] = origin
			}
		}
		metadata.typed = protection
		normalized = metadata.typed.shieldNative(normalized, budget, kqlRecorder(metadata, budget))
		budget.input(normalized)
	}
	if metadata != nil {
		normalized = inlineLetConstantsWithCaptured(normalized, extractLetStatements(normalized, budget), metadata.capturedConstants, budget, metadata.typed, kqlRecorder(metadata, budget))
	} else {
		normalized = inlineLetConstants(normalized, extractLetStatements(normalized, budget), budget)
	}
	budget.input(normalized)
	budget.step()

	// Replace parameterized placeholders with dummy values
	// e.g., {TimeRange} -> 1d, {SourceTable} -> DummyTable
	if !strict {
		normalized = replaceParametersWithSource(normalized, metadata, budget)
		budget.input(normalized)
		budget.step()
	}

	// Convert ASIM functions to dummy table names (these are parser functions that return tables)
	// Handle both simple calls (imAuthentication) and parameterized calls (_Im_Dns(param=value))
	normalized = replaceASIMFunctions(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle externaldata operator by replacing with dummy table
	normalized = replaceExternalData(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle datatable with inline data by replacing with dummy table
	normalized = replaceDatatableWithData(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle arg() cross-workspace function: arg("...").Table -> Table
	// Azure Resource Graph queries use arg("sub-id").Resources pattern
	normalized = replaceArgFunction(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip only standalone materialize calls, never suffixes of other names.
	normalized = normalizeMaterializeCalls(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Rename reserved keywords used as field names
	// "pattern" is a reserved word in the grammar but used as a field name in some queries
	normalized = renameReservedFieldNames(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Recover only complete built-in collection calls, never UDF name suffixes.
	normalized = normalizeCollectionCallAliases(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize string operator aliases commonly found in Sentinel content.
	normalized = normalizeStringOperatorAliases(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle summarize without aggregation (summarize by x -> summarize count() by x)
	// The grammar requires aggregation before BY, but KQL allows just "summarize by"
	normalized = normalizeSummarizeBy(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Convert SQL-style <> to KQL != (handle all spacing variations)
	normalized = normalizeNotEqualOperator(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize timespan literals without space: 0min -> 0 min, 30min -> 30 min
	// The lexer expects space or recognizes combined form only for certain patterns
	if metadata != nil {
		normalized = normalizeTimespanLiteralsTracked(normalized, metadata.typed, budget, kqlRecorder(metadata, budget))
	} else {
		normalized = normalizeTimespanLiterals(normalized)
	}
	budget.input(normalized)
	budget.step()
	if metadata != nil {
		normalized = markedRegexLiterals(normalized, datetimeWithSpaceRe, "datetime(${1}T${2})", metadata.typed, budget, kqlRecorder(metadata, budget))
	} else {
		normalized = normalizeDatetimeLiterals(normalized, budget)
	}
	budget.input(normalized)
	budget.step()
	if metadata != nil {
		normalized = joinAdjacentStringLiteralsTracked(normalized, metadata.typed, budget, kqlRecorder(metadata, budget))
	} else {
		normalized = joinAdjacentStringLiterals(normalized, budget)
	}
	budget.input(normalized)
	budget.step()
	normalized = normalizeMakeGraphEdges(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = stripGraphMatchStages(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize trailing decimals: 1000. -> 1000.0
	// The grammar requires at least one digit after the decimal point
	if metadata != nil {
		normalized = normalizeTrailingDecimalsTracked(normalized, metadata.typed, budget, kqlRecorder(metadata, budget))
	} else {
		normalized = normalizeTrailingDecimals(normalized)
	}
	budget.input(normalized)
	budget.step()

	// Normalize \0 escape sequences to \x00 (null character)
	// The grammar only supports \x hex escapes, not bare \0
	if metadata != nil {
		normalized = markNullEscapeStrings(normalized, metadata.typed, budget, kqlRecorder(metadata, budget))
	}
	normalized = normalizeNullEscapes(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Convert operator aliases to standard forms
	normalized = replaceAllOutsideStrings(normalized, "| mvexpand ", "| mv-expand ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "\nmvexpand ", "\nmv-expand ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "| mvapply ", "| mv-apply ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Convert "filter" to "where" (filter is a legacy alias)
	normalized = replaceAllOutsideStrings(normalized, "| filter ", "| where ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "\nfilter ", "\nwhere ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip kind= from lookup operator (grammar doesn't support it)
	normalized = replaceAllOutsideStrings(normalized, "lookup kind=leftouter ", "lookup ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "lookup kind=inner ", "lookup ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "lookup kind=rightouter ", "lookup ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = replaceAllOutsideStrings(normalized, "lookup kind=fullouter ", "lookup ", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize lookup subqueries: lookup (union ...) -> lookup (LookupTable)
	// The grammar doesn't support complex expressions inside lookup
	normalized = normalizeLookupSubquery(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize make-series: convert "in range(...)" to "from ... to ... step ..."
	// and add default step if missing
	normalized = normalizeMakeSeries(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize complete kind aliases only in an actual join header.
	normalized = normalizeJoinKindAliases(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize join condition 'and' to comma (grammar expects comma-separated conditions)
	// on $left.A == $right.B and $left.C == $right.D -> on $left.A == $right.B, $left.C == $right.D
	normalized = replaceRegexOutsideProtected(normalized, joinConditionAndRe, ", $$$1.", budget, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip all hint.xxx=value patterns (hint.strategy=broadcast, hint.shufflekey=x, etc.)
	// The grammar doesn't support these join hints
	normalized = stripJoinHints(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip mv-apply subqueries: mv-apply x on (subquery) -> mv-apply x
	// The subquery isn't needed for condition extraction
	normalized = stripMvApplySubquery(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize parse operators to an opaque, grammar-supported tabular stage.
	// Their authored forms are retained in source metadata for provenance.
	normalized = normalizeParseStages(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip return type annotations from evaluate: evaluate func(x) : (col:type) -> evaluate func(x)
	normalized = stripReturnTypeAnnotations(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	if metadata != nil {
		normalized = normalizeFilterSelectorTrivia(normalized, metadata.typed, budget, kqlRecorder(metadata, budget), metadata.selectorPreflight)
		budget.input(normalized)
	}

	if metadata != nil && metadata.typed != nil {
		normalized = metadata.typed.shieldDottedSources(normalized, budget, kqlRecorder(metadata, budget), metadata.selectorPreflight)
		budget.input(normalized)
	}

	// Join side qualifiers name columns, rather than dynamic property access.
	// Keep their quoted terminals away from generic bracket rewrites while
	// retaining exact authored token ownership.
	normalized = normalizeJoinQuotedSelectorTrivia(normalized, budget, kqlRecorder(metadata, budget))
	budget.input(normalized)

	// Normalize dot-bracket pattern: obj.[0] -> obj[0], obj.["key"] -> obj["key"]
	// This unusual KQL syntax isn't handled by our grammar
	if metadata != nil {
		normalized = markReferenceSources(normalized, typedBracketReference, func(source string) string {
			return convertBracketAccess(replaceAllOutsideStrings(source, ".[", "["))
		}, metadata.typed, budget, kqlRecorder(metadata, budget))
	}
	normalized = replaceAllOutsideStrings(normalized, ".[", "[", kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Convert bracket property access to dot notation
	// obj['key'] -> obj._key_ (the lexer's QUOTED_IDENTIFIER conflicts with bracket access)
	if metadata != nil {
		normalized = convertBracketAccessProtected(normalized, metadata.typed, budget, kqlRecorder(metadata, budget))
	} else {
		normalized = convertBracketAccess(normalized)
	}
	budget.input(normalized)
	budget.step()

	// Reduce "field in (Tabular | project X)" to a scalar placeholder so
	// expression parsing can continue. Portable extraction still sees the
	// original query for table and predicate discovery.
	placeholder := SubqueryPlaceholder
	if metadata != nil {
		// Earlier normalization can construct authored strings by joining
		// adjacent literals. Select provenance markers only after that step.
		membership := metadata.membership
		typed := metadata.typed
		mapped := metadata.mapped
		partitionExpressionIncomplete := metadata.partitionExpressionIncomplete
		*metadata = *newKQLNormalizationMetadata(normalized+"\n"+query, budget)
		metadata.membership = membership
		metadata.typed = typed
		metadata.mapped = mapped
		metadata.partitionExpressionIncomplete = partitionExpressionIncomplete
		placeholder = metadata.subqueryMarker
	}
	normalized = normalizeInSubqueriesWithPlaceholderTracked(normalized, placeholder, budget, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Fix identifiers that start with numbers by prepending underscore
	// e.g., 3plogTime -> _3plogTime
	if metadata != nil {
		normalized = markReferenceSources(normalized, typedNumericReference, func(source string) string { return fixNumericIdentifiers(source) }, metadata.typed, budget, kqlRecorder(metadata, budget))
	}
	normalized = fixNumericIdentifiers(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Convert tuple unpacking to single assignment
	// (a, b, c) = func() -> _tuple_result = func()
	normalized = convertTupleUnpacking(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Extract main query from let statements (parse only the final query for conditions)
	// This MUST happen before union normalization so (union ...) after lets is handled
	if strict {
		start := skipLetStatements(normalized)
		if metadata != nil && metadata.mapped != nil && metadata.mapped.Text == normalized {
			*metadata.mapped = *applyKQLSourceEdits(metadata.mapped, []kqlSourceEdit{{Start: 0, End: start}}, budget)
		}
		normalized = normalized[start:]
		budget.input(normalized)
		budget.step()
	} else {
		selected := mainQuerySpanForSource(normalized, budget)
		if metadata != nil && metadata.mapped != nil && metadata.mapped.Text == normalized {
			*metadata.mapped = *applyKQLSourceEdits(metadata.mapped, []kqlSourceEdit{{Start: 0, End: selected.Start}, {Start: selected.End, End: len(normalized)}}, budget)
		}
		normalized = normalized[selected.Start:selected.End]
		budget.input(normalized)
		budget.step()
		normalized = rescueOperatorFirstQuery(normalized, kqlRecorder(metadata, budget))
		budget.input(normalized)
		budget.step()
	}

	// Strip function parameters in union statements (grammar doesn't support them)
	// union Func('a'), Func2('b') -> union Func, Func2
	normalized = stripUnionFunctionParams(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle union with withsource and isfuzzy parameters
	// union withsource=... -> union
	// union isfuzzy=true -> union
	// Also handles (union ...) wrapped queries
	normalized = normalizeUnionParameters(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle queries that start with union (grammar requires union to follow a table reference)
	if hasKeywordPrefix(strings.TrimLeft(strings.ToLower(normalized), " \t\r\n"), "union") {
		recorder := kqlRecorder(metadata, budget)
		recordKQLInsertion(recorder, 0, "DummyTable | ", "normalizeUnionParameters")
		normalized = finishKQLRecorded(normalized, "DummyTable | "+normalized, recorder)
		budget.input(normalized)
		budget.step()
	}

	// Handle union inside join parentheses: join (union ...) -> join (DummyTable | union ...)
	// The grammar requires a tabularSource before union, even inside join
	normalized = normalizeJoinUnion(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()
	normalized = normalizeBracketedUnion(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle find operator: find in (Table1, Table2, ...) where ... -> extract conditions from where clause
	// The find operator isn't in the grammar, so convert to table + where
	normalized = normalizeFindOperator(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Handle search operator: search in (Table1, Table2) "pattern" -> simplified form
	// The search operator needs special handling
	// Search clauses stay tabular operators, protected from lossy rewrites.
	budget.input(normalized)
	budget.step()

	// Normalize top-nested operator: top-nested N of X by count() -> summarize count() by X
	// The grammar doesn't support the "of" keyword in top-nested
	normalized = normalizeTopNested(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Normalize partition bodies that start with an operator rather than a table
	// source, e.g. `partition by aid (top 1 by TimeGenerated desc)`.
	normalized = normalizePartitionOperator(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip named parameters from function calls: func(param=value) -> func()
	// These are common in user-defined function calls like parser(pack=true)
	normalized = stripNamedFunctionParams(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	budget.input(normalized)
	budget.step()

	// Strip render operator parameters: render areachart kind=stacked -> render areachart
	// The grammar doesn't support all render parameter forms
	normalized = stripRenderParameters(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	// Strip trailing semicolons and comments (common in saved queries and function definitions)
	// Must handle cases like "| where x == 1; // comment" -> "| where x == 1"
	normalized = stripTrailingSemicolonsAndComments(normalized, kqlRecorder(metadata, budget))
	budget.input(normalized)
	budget.step()

	normalized = searches.restore(normalized, budget, kqlRecorder(metadata, budget))
	if metadata != nil {
		normalized = metadata.restoreSubqueryMarkersWithSource(normalized, budget, kqlRecorder(metadata, budget))
		if metadata.typed != nil {
			normalized = metadata.typed.restoreShields(normalized, budget, kqlRecorder(metadata, budget))
			normalized = metadata.typed.restore(normalized, budget, kqlRecorder(metadata, budget))
		}
		metadata.searchCount = searches.restored
	}
	return normalized
}

// rescueOperatorFirstQuery gives a query that starts with a pipe (workbook
// queries) or an operator (Azure Resource Graph queries start with "where",
// workbook queries with "extend") a placeholder table to filter.
func rescueOperatorFirstQuery(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	trimmed := strings.TrimLeft(query, " \t")
	if recorder != nil && len(trimmed) != len(query) {
		recorder.Replace(0, len(query)-len(trimmed), "", "rescueOperatorFirstQuery")
		finishKQLRecorded(query, trimmed, recorder)
		recorder.Edits = nil
	}
	query = trimmed
	if strings.HasPrefix(query, "|") {
		if recorder != nil {
			recordKQLInsertion(recorder, 0, "DummyTable ", "")
		}
		return finishKQLRecorded(query, "DummyTable "+query, recorder)
	}
	lower := strings.ToLower(query)
	for _, operator := range []string{"where", "extend", "project", "summarize"} {
		if strings.HasPrefix(lower, operator) && len(lower) > len(operator) && strings.ContainsRune(" \t\n", rune(lower[len(operator)])) {
			if recorder != nil {
				recordKQLInsertion(recorder, 0, "DummyTable | ", "")
			}
			return finishKQLRecorded(query, "DummyTable | "+query, recorder)
		}
	}
	return query
}

// skipLetStatements returns the index where the query after its leading let
// statements and comments starts.
func skipLetStatements(query string) int {
	i := 0
	n := len(query)
	for i < n {
		// Skip whitespace and newlines
		for i < n && (query[i] == ' ' || query[i] == '\t' || query[i] == '\n' || query[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}

		// Check for line comment
		if i+1 < n && query[i] == '/' && query[i+1] == '/' {
			// Skip to end of line
			for i < n && query[i] != '\n' && query[i] != '\r' {
				i++
			}
			continue
		}

		// Block comments are accepted KQL lexer trivia and may appear before
		// either a let declaration or the main query.
		if i+1 < n && query[i] == '/' && query[i+1] == '*' {
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				break
			}
			commentStart := i
			probe := i + end + 4
			for probe < n {
				for probe < n && (query[probe] == ' ' || query[probe] == '\t' || query[probe] == '\n' || query[probe] == '\r') {
					probe++
				}
				if probe+1 < n && query[probe] == '/' && query[probe+1] == '/' {
					for probe < n && query[probe] != '\n' && query[probe] != '\r' {
						probe++
					}
					continue
				}
				if probe+1 < n && query[probe] == '/' && query[probe+1] == '*' {
					end = strings.Index(query[probe+2:], "*/")
					if end < 0 {
						probe = n
						break
					}
					probe += end + 4
					continue
				}
				break
			}
			if probe < n && (letKeywordEnd(query, probe) != probe || isKQLRootUnionKeyword(query, probe)) {
				i = probe
			} else {
				i = commentStart
				break
			}
			continue
		}

		// Check for let statement
		if letKeywordEnd(query, i) != i {
			// Skip the let statement entirely
			i = skipLetStatement(query, i)
			continue
		}

		// Not a let statement, this is the start of the main query
		break
	}
	return i
}

func isKQLRootUnionKeyword(query string, at int) bool {
	if at+len("union") > len(query) || !strings.EqualFold(query[at:at+len("union")], "union") {
		return false
	}
	return at+len("union") == len(query) || !isIdentChar(query[at+len("union")])
}

func mainQuerySpanForSource(query string, budget *parseBudget) kqlByteSpan {
	i := skipLetStatements(query)
	i = skipLeadingQueryParameterDeclarations(query, i, budget)
	i += skipLetStatements(query[i:])
	return mainQuerySpanFromStart(query, i)
}

func mainQuerySpanFromStart(query string, i int) kqlByteSpan {
	n := len(query)
	if i >= n {
		return kqlByteSpan{0, n} // No main query found
	}

	// Find where this main query ends (before any subsequent query)
	mainQueryStart := i
	mainQueryEnd := n

	// Scan to find a new query starting after blank lines
	// A new query starts with: let statement, or table name (after optional comments)
	// outside any brackets: blank lines inside a subquery do not end the query.
	j := i
	depth := 0
	for j < n {
		// Skip whitespace
		wsStart := j
		for j < n && (query[j] == ' ' || query[j] == '\t') {
			j++
		}

		// Check for newlines (two or more blank lines indicate possible new query)
		nlCount := 0
		for j < n && (query[j] == '\n' || query[j] == '\r') {
			if query[j] == '\n' || (query[j] == '\r' && (j+1 >= n || query[j+1] != '\n')) {
				nlCount++
			}
			j++
		}

		// After blank lines, check what comes next
		if nlCount >= 2 && depth == 0 {
			// Skip any comments and whitespace
			checkPos := j
			for checkPos < n {
				// Skip whitespace
				for checkPos < n && (query[checkPos] == ' ' || query[checkPos] == '\t' || query[checkPos] == '\n' || query[checkPos] == '\r') {
					checkPos++
				}
				// Check for comment
				if checkPos+1 < n && query[checkPos] == '/' && query[checkPos+1] == '/' {
					// Skip comment line
					for checkPos < n && query[checkPos] != '\n' && query[checkPos] != '\r' {
						checkPos++
					}
					continue
				}
				break
			}

			// Check if it's a let statement
			if checkPos+4 <= n && strings.ToLower(query[checkPos:checkPos+4]) == "let " {
				mainQueryEnd = wsStart
				break
			}

			// Check if it's a table name (identifier starting a new query)
			// Table names start with a letter and are followed by pipe or newline
			if checkPos < n && (query[checkPos] >= 'A' && query[checkPos] <= 'Z' || query[checkPos] >= 'a' && query[checkPos] <= 'z') {
				// Read the identifier
				identEnd := checkPos
				for identEnd < n && isIdentChar(query[identEnd]) {
					identEnd++
				}
				// Skip whitespace
				for identEnd < n && (query[identEnd] == ' ' || query[identEnd] == '\t') {
					identEnd++
				}
				// Check if followed by | or newline (indicates table name starting query)
				if identEnd < n && (query[identEnd] == '|' || query[identEnd] == '\n' || query[identEnd] == '\r') {
					mainQueryEnd = wsStart
					break
				}
			}
		}

		// Skip to next line
		if nlCount == 0 {
			j = skipLineTrackingDepth(query, j, &depth)
		}
	}

	return kqlByteSpan{mainQueryStart, mainQueryEnd}
}

// skipLeadingQueryParameterDeclarations advances over validated top-level
// query_parameters preambles while keeping offsets in the original byte stream.
func skipLeadingQueryParameterDeclarations(query string, start int, budget *parseBudget) int {
	if start >= len(query) || !hasKQLDeclareKeywordCandidate(query[start:], budget) {
		return start
	}
	var tokens []antlr.Token
	if budget != nil {
		tokens = preflight(query[start:], budget, true, nil).GetAllTokens()
	} else {
		lexer := NewKQLLexer(antlr.NewInputStream(query[start:]))
		lexer.RemoveErrorListeners()
		stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
		stream.Fill()
		tokens = stream.GetAllTokens()
	}
	if budget != nil {
		budget.reserveWork(len(tokens))
	}
	visible := make([]antlr.Token, 0, len(tokens))
	for _, token := range tokens {
		if budget != nil {
			budget.step()
		}
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			visible = append(visible, token)
		}
	}
	byteOffsets := newKQLRuneByteIndex(query[start:], budget)
	consumedRune := 0
	for i := 0; i < len(visible); {
		if budget != nil {
			budget.step()
		}
		if visible[i].GetTokenType() == KQLLexerLET {
			depth, end := 0, -1
			for j := i + 1; j < len(visible); j++ {
				if budget != nil {
					budget.step()
				}
				switch visible[j].GetTokenType() {
				case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
					depth++
				case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
					if depth > 0 {
						depth--
					}
				case KQLLexerSEMICOLON:
					if depth == 0 {
						end = j
					}
				}
				if end >= 0 {
					break
				}
			}
			if end < 0 {
				break
			}
			i = end + 1
			consumedRune = visible[end].GetStop() + 1
			continue
		}
		if (visible[i].GetTokenType() != KQLLexerDECLARE && !strings.EqualFold(visible[i].GetText(), "declare")) || i+2 >= len(visible) || !strings.EqualFold(visible[i+1].GetText(), "query_parameters") || visible[i+2].GetTokenType() != KQLLexerLPAREN {
			break
		}
		depth, closing := 1, -1
		for j := i + 3; j < len(visible); j++ {
			if budget != nil {
				budget.step()
			}
			switch visible[j].GetTokenType() {
			case KQLLexerLPAREN:
				depth++
			case KQLLexerRPAREN:
				depth--
				if depth == 0 {
					closing = j
				}
			}
			if closing >= 0 {
				break
			}
		}
		if closing < 0 {
			break
		}
		declarationStart := byteOffsets[visible[i].GetStart()]
		declarationEnd := byteOffsets[visible[closing].GetStop()+1]
		if !validQueryParameterDeclaration(query[start+declarationStart:start+declarationEnd], budget) {
			break
		}
		if closing+1 < len(visible) && visible[closing+1].GetTokenType() == KQLLexerSEMICOLON {
			i = closing + 2
			consumedRune = visible[closing+1].GetStop() + 1
			continue
		}
		if closing+1 == len(visible) {
			consumedRune = visible[closing].GetStop() + 1
		}
		break
	}
	if consumedRune <= 0 || consumedRune >= len(byteOffsets) {
		return start
	}
	return start + byteOffsets[consumedRune]
}

func validQueryParameterDeclaration(declaration string, budget *parseBudget) bool {
	validationBudget := budget
	if validationBudget == nil {
		var release func()
		validationBudget, release = newParseBudget(context.Background(), defaultParseLimits())
		defer release()
	}
	query := declaration + ";"
	listener := &errorListener{budget: validationBudget}
	stream := preflight(query, validationBudget, false, listener)
	for _, token := range stream.GetAllTokens() {
		validationBudget.step()
		if token.GetTokenType() == KQLLexerBLOCK_COMMENT {
			return false
		}
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: validationBudget})
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	tree := parser.Query()
	return len(listener.errors) == 0 && tree != nil && tree.TabularExpression() == nil && len(tree.AllStatement()) == 1 &&
		tree.Statement(0).DeclareStatement() != nil && tree.Statement(0).SEMICOLON() != nil && parser.GetCurrentToken().GetTokenType() == antlr.TokenEOF
}

// skipLineTrackingDepth advances from i to the end of the line, or past a
// string literal that spans lines, and updates depth for the brackets outside
// strings and comments. It returns the index of the line ending or len(query).
func skipLineTrackingDepth(query string, i int, depth *int) int {
	for i < len(query) && query[i] != '\n' && query[i] != '\r' {
		if next, ok := materializedBoolHintEnd(query, i, len(query), nil); ok {
			i = next
			continue
		}
		switch c := query[i]; {
		case c == '/' && i+1 < len(query) && query[i+1] == '/':
			for i < len(query) && query[i] != '\n' && query[i] != '\r' {
				i++
			}
			return i
		case isStringLiteralStart(query, i):
			end := stringLiteralEnd(query, i)
			if end < 0 {
				for i < len(query) && query[i] != '\n' && query[i] != '\r' {
					i++
				}
				return i
			}
			i = end
			continue
		case c == '(' || c == '[' || c == '{':
			*depth++
		case (c == ')' || c == ']' || c == '}') && *depth > 0:
			*depth--
		}
		i++
	}
	return i
}

// skipLetStatement skips a let statement starting at position i and returns position after the semicolon
func skipLetStatement(query string, i int) int {
	n := len(query)

	// Skip the keyword; the declaration may start with any lexical trivia.
	i += 3

	// Find the semicolon that ends this let statement, tracking nesting
	parenDepth := 0
	braceDepth := 0

	for i < n {
		if isStringLiteralStart(query, i) {
			end := stringLiteralEnd(query, i)
			if end < 0 {
				return n
			}
			i = end
			continue
		}
		if strings.HasPrefix(query[i:], "/*") {
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return n
			}
			i += end + 4
			continue
		}
		c := query[i]

		// Handle line comments
		if c == '/' && i+1 < n && query[i+1] == '/' {
			// Skip to end of line
			for i < n && query[i] != '\n' && query[i] != '\r' {
				i++
			}
			continue
		}

		// Track nesting
		switch c {
		case '(':
			parenDepth++
		case ')':
			parenDepth--
		case '{':
			braceDepth++
		case '}':
			braceDepth--
		case ';':
			// Semicolon outside of all nesting ends the let statement
			if parenDepth <= 0 && braceDepth <= 0 {
				return i + 1
			}
		}

		i++
	}

	return n
}

// convertBracketAccess converts bracket notation to dot notation where possible
// Handles: obj['key'] -> obj.key, obj["key"] -> obj.key, array[0] -> array._0
// Also handles: ['Column Name'] = expr -> _Column_Name_ = expr (column aliases with special chars)
// This works around the lexer's QUOTED_IDENTIFIER rule that captures [...]
func convertBracketAccess(query string) string {
	return convertBracketAccessProtected(query, nil, nil)
}

func convertBracketAccessProtected(query string, protection *typedProtection, budget *parseBudget, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	i := 0
	inString := false
	stringChar := byte(0)
	isVerbatim := false

	// Cache the preceding syntax position when skipping comments, so accessor
	// trivia is handled in one pass without rescanning comment bodies.
	commentEnd, commentPrevious := -1, -1
	previousSyntax := func(at int) int {
		previous := at - 1
		for previous >= 0 && strings.ContainsRune(" \t\r\n", rune(query[previous])) {
			budget.step()
			previous--
		}
		if previous == commentEnd {
			return commentPrevious
		}
		return previous
	}

	for i < len(query) {
		c := query[i]

		// Preserve block comments, including apparent accessors and quotes.
		if !inString && strings.HasPrefix(query[i:], "/*") {
			if close := strings.Index(query[i+2:], "*/"); close >= 0 {
				end := i + close + 4
				commentPrevious = previousSyntax(i)
				commentEnd = end - 1
				result.WriteString(query[i:end])
				i = end
				continue
			}
		}

		// Skip line comments (// ...) - important to avoid false string detection in comments
		if !inString && c == '/' && i+1 < len(query) && query[i+1] == '/' {
			commentPrevious = previousSyntax(i)
			// Write the comment as-is until end of line
			for i < len(query) && query[i] != '\n' && query[i] != '\r' {
				result.WriteByte(query[i])
				i++
			}
			commentEnd = i - 1
			continue
		}

		// Track string literals to skip brackets inside them
		if !inString && (c == '"' || c == '\'') {
			// Check for verbatim string (@"..." or @'...')
			isVerbatim = i > 0 && query[i-1] == '@'
			inString = true
			stringChar = c
			result.WriteByte(c)
			i++
			continue
		}

		if inString {
			result.WriteByte(c)
			if c == stringChar {
				if isVerbatim {
					if i+1 < len(query) && query[i+1] == stringChar {
						result.WriteByte(query[i+1])
						i += 2
						continue
					}
					inString = false
				} else {
					// Regular strings of either quote style use backslash escapes.
					backslashes := 0
					for j := i - 1; j >= 0 && query[j] == '\\'; j-- {
						backslashes++
					}
					if backslashes%2 == 0 {
						inString = false
					}
				}
			}
			i++
			continue
		}

		// Look for [ pattern (only outside strings)
		if c == '[' && i+1 < len(query) {
			// Check if preceded by an identifier (property access) or standalone (column reference)
			precededByIdent := i > 0 && (isIdentChar(query[i-1]) || query[i-1] == ')' || query[i-1] == '\'' || query[i-1] == '"')

			if !precededByIdent {
				budget := suppliedBudget(nil)
				if recorder != nil {
					budget = recorder.Budget
				}
				if end, _, valid := columnNameSpan(query, i, budget); valid {
					result.WriteString(query[i:end])
					i = end
					continue
				}
			}

			// Case 1: ['...'] or ["..."] - quoted property access or column alias
			if query[i+1] == '\'' || query[i+1] == '"' {
				literalEnd := stringLiteralEnd(query, i+1)
				if literalEnd > i+1 && literalEnd < len(query) && query[literalEnd] == ']' {
					// Decode the key before sanitizing it; escapes are part of the
					// literal syntax, not the property name.
					key := decodeKQLString(query[i+1 : literalEnd])
					bracketEnd := literalEnd + 1
					if !precededByIdent {
						result.WriteString(query[i:bracketEnd])
						i = bracketEnd
						continue
					}
					// Check if key is a valid identifier (alphanumeric + underscore
					// only) the grammar does not read as a keyword
					if isValidPropertyKey(key) && !grammarReservedWords[strings.ToLower(key)] {
						replacement := key
						if precededByIdent {
							budget.reserveWork(len(replacement) + 1)
							budget.step()
							replacement = "." + replacement
						}
						if protection != nil && precededByIdent {
							marker := protection.mark(letOrigin{source: query[i:bracketEnd], normalized: replacement, bracketReference: true}, budget)
							budget.reserveWork(len(marker) + len(replacement))
							replacement = marker + replacement
						}
						result.WriteString(replacement)
						if recorder != nil {
							recorder.Replace(i, bracketEnd, replacement, "")
						}
						i = bracketEnd
						continue
					}
					// Key has special characters (like $) - sanitize it
					// Check if this is a column alias pattern: ['special name'] = expr
					// Look ahead for = sign
					afterBracket := bracketEnd
					for afterBracket < len(query) && (query[afterBracket] == ' ' || query[afterBracket] == '\t') {
						afterBracket++
					}
					if afterBracket < len(query) && query[afterBracket] == '=' &&
						(afterBracket+1 >= len(query) || query[afterBracket+1] != '=') {
						// This is a column alias with special characters
						// Convert to valid identifier by replacing non-alphanumeric chars
						sanitized := sanitizeIdentifier(key)
						result.WriteString(sanitized)
						if recorder != nil {
							recorder.Replace(i, bracketEnd, sanitized, "")
						}
						i = bracketEnd
						continue
					}
					// Property access with special characters in key (like obj['$kind'])
					// Sanitize the key name
					sanitized := sanitizeIdentifier(key)
					replacement := sanitized
					if precededByIdent {
						budget.reserveWork(len(replacement) + 1)
						budget.step()
						replacement = "." + replacement
					}
					if protection != nil && precededByIdent {
						marker := protection.mark(letOrigin{source: query[i:bracketEnd], normalized: replacement, bracketReference: true}, budget)
						budget.reserveWork(len(marker) + len(replacement))
						replacement = marker + replacement
					}
					result.WriteString(replacement)
					if recorder != nil {
						recorder.Replace(i, bracketEnd, replacement, "")
					}
					i = bracketEnd
					continue
				}
			}

			// Case 2: [0], [1], [-1], [-2], etc. - numeric array index (positive or negative)
			startIdx := i + 1
			if startIdx < len(query) && query[startIdx] == '-' {
				startIdx++ // Skip the minus sign
			}
			if startIdx < len(query) && query[startIdx] >= '0' && query[startIdx] <= '9' {
				// Find the end of the number
				end := startIdx
				for end < len(query) && query[end] >= '0' && query[end] <= '9' {
					end++
				}
				// Check if it ends with ]
				if end < len(query) && query[end] == ']' {
					// Convert [0] to ._idx0 or _idx0 depending on context
					replacement := "_idx"
					if precededByIdent {
						budget.reserveWork(len(replacement) + 1)
						budget.step()
						replacement = "." + replacement
					}
					if query[i+1] == '-' {
						budget.reserveWork(1 + end - i - 2)
						budget.step()
						replacement += "n" + query[i+2:end] // n for negative
					} else {
						budget.reserveWork(end - i - 1)
						budget.step()
						replacement += query[i+1 : end]
					}
					if protection != nil && precededByIdent {
						marker := protection.mark(letOrigin{source: query[i : end+1], normalized: replacement, bracketReference: true}, budget)
						budget.reserveWork(len(marker) + len(replacement))
						replacement = marker + replacement
					}
					result.WriteString(replacement)
					if recorder != nil {
						recorder.Replace(i, end+1, replacement, "")
					}
					i = end + 1
					continue
				}
			}

			// Case 3: [variable] or [function()] - dynamic index expression
			// Find the matching ] considering nested brackets and parens
			depth := 1
			end := i + 1
			inStr := false
			strCh := byte(0)
			for end < len(query) && depth > 0 {
				budget.step()
				c := query[end]
				if !inStr && isStringLiteralStart(query, end) {
					if next := stringLiteralEnd(query, end); next > end {
						end = next
						continue
					}
				}
				if !inStr && strings.HasPrefix(query[end:], "/*") {
					if close := strings.Index(query[end+2:], "*/"); close >= 0 {
						end += close + 4
						continue
					}
				}
				if !inStr && strings.HasPrefix(query[end:], "//") {
					for end < len(query) && query[end] != '\n' && query[end] != '\r' {
						end++
					}
					continue
				}
				if !inStr {
					switch c {
					case '"', '\'':
						inStr = true
						strCh = c
					case '[':
						depth++
					case ']':
						depth--
					}
				} else {
					if c == strCh && (end == 0 || query[end-1] != '\\') {
						inStr = false
					}
				}
				end++
			}
			if depth == 0 && end > i+2 {
				// Keep a typed opaque origin for every generated accessor. Never
				// infer semantics from the public spelling of a placeholder.
				replacement := "_dyn"
				previous := previousSyntax(i)
				accessor := previous >= 0 && (isIdentChar(query[previous]) || query[previous] == ']' || query[previous] == ')' || query[previous] == '\'' || query[previous] == '"')
				if accessor {
					replacement = "." + replacement
				}
				if protection != nil && accessor {
					replacement = protection.mark(letOrigin{source: query[i:end], normalized: replacement, opaqueReference: true, bracketReference: true}, budget) + replacement
				}
				result.WriteString(replacement)
				if recorder != nil {
					recorder.Replace(i, end, replacement, "")
				}
				i = end
				continue
			}
		}
		result.WriteByte(query[i])
		i++
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("bracket access edit mismatch")
		}
	}
	return text
}

// fixNumericIdentifiers fixes identifiers that start with a digit by prepending underscore
// This handles cases like: 3plogTime -> _3plogTime, 3p_observed_Time -> _3p_observed_Time
// KQL grammar requires identifiers to start with letter or underscore
func fixNumericIdentifiers(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	i := 0
	inString := false
	stringChar := byte(0)
	verbatimString := false

	for i < len(query) {
		c := query[i]

		// Skip line comments
		if !inString && c == '/' && i+1 < len(query) && query[i+1] == '/' {
			for i < len(query) && query[i] != '\n' && query[i] != '\r' {
				result.WriteByte(query[i])
				i++
			}
			continue
		}
		if !inString && strings.HasPrefix(query[i:], "```") {
			if end := strings.Index(query[i+3:], "```"); end >= 0 {
				end += i + 6
				result.WriteString(query[i:end])
				i = end
				continue
			}
			result.WriteString(query[i:])
			break
		}

		// Track strings
		if !inString && (c == '"' || c == '\'') {
			inString = true
			stringChar = c
			verbatimString = i > 0 && query[i-1] == '@'
			result.WriteByte(c)
			i++
			continue
		}

		if inString {
			if verbatimString && c == stringChar && i+1 < len(query) && query[i+1] == stringChar {
				result.WriteString(query[i : i+2])
				i += 2
				continue
			}
			result.WriteByte(c)
			if c == stringChar {
				if !verbatimString {
					backslashes := 0
					for j := i - 1; j >= 0 && query[j] == '\\'; j-- {
						backslashes++
					}
					if backslashes%2 == 0 {
						inString = false
					}
				} else {
					inString = false
				}
			}
			i++
			continue
		}

		// Copy datetime literals, whose time part (2026-02-04T10:00) starts
		// with digits followed by letters, unchanged
		if loc := datetimeLiteralRe.FindStringIndex(query[i:]); loc != nil && loc[0] == 0 && (i == 0 || !isIdentChar(query[i-1])) {
			result.WriteString(query[i : i+loc[1]])
			i += loc[1]
			continue
		}

		if c == '[' {
			if end := strings.IndexByte(query[i:], ']'); end >= 0 {
				result.WriteString(query[i : i+end+1])
				i += end + 1
				continue
			}
		}
		if c >= '0' && c <= '9' && (i == 0 || !isIdentChar(query[i-1])) {
			if token := numericPrefix.FindString(query[i:]); token != "" && (i+len(token) == len(query) || !isIdentChar(query[i+len(token)])) {
				result.WriteString(token)
				i += len(token)
				continue
			}
		}
		// Check for identifier starting with digit
		// Only consider it an identifier if preceded by non-identifier char
		if c >= '0' && c <= '9' {
			// Check if this could be the start of an identifier
			// (preceded by space, newline, tab, =, comma, or operator char)
			if i == 0 || !isIdentChar(query[i-1]) {
				// Check if followed by letters (making it an identifier, not just a number)
				j := i + 1
				for j < len(query) && (query[j] >= '0' && query[j] <= '9') {
					j++
				}
				// Now check if there are letters after the digits
				if j < len(query) && ((query[j] >= 'a' && query[j] <= 'z') || (query[j] >= 'A' && query[j] <= 'Z') || query[j] == '_') {
					// Check if this is a time literal (e.g., 1d, 5m, 30s, 2h)
					// Time literals have exactly one letter at the end (d, h, m, s, ms, us, ns)
					endOfIdent := j
					for endOfIdent < len(query) && isIdentChar(query[endOfIdent]) {
						endOfIdent++
					}
					suffix := query[j:endOfIdent]
					isTimeLiteral := suffix == "d" || suffix == "h" || suffix == "m" || suffix == "s" ||
						suffix == "ms" || suffix == "us" || suffix == "ns" ||
						suffix == "tick" || suffix == "ticks" ||
						suffix == "minute" || suffix == "minutes" ||
						suffix == "hour" || suffix == "hours" ||
						suffix == "day" || suffix == "days" ||
						suffix == "second" || suffix == "seconds"

					if !isTimeLiteral {
						// This is an identifier starting with digits, prepend underscore
						if recorder != nil {
							recorder.Replace(i, i, "_", "")
						}
						result.WriteByte('_')
					}
				}
			}
		}

		result.WriteByte(c)
		i++
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("numeric identifier edit mismatch")
		}
	}
	return text
}

// convertTupleUnpacking converts tuple unpacking syntax to simple assignment
// (a, b, c) = func() -> _tuple_result = func()
// This handles patterns like: extend (Anomalies, Score, Baseline) = series_decompose_anomalies(...)
func convertTupleUnpacking(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	code := kqlSyntaxView(query, recorders...)
	i := 0

	for i < len(query) {
		// Look for pattern: whitespace or beginning + ( + identifiers with commas + ) + whitespace + =
		if code[i] == '(' {
			if recorder != nil {
				id := kqlOccurrenceAt(recorder.Source, i, recorder.Budget)
				summarize := id >= 0 && id < len(recorder.Source.Occurrences) && recorder.Source.Occurrences[id].Kind == "stage" && recorder.Source.Occurrences[id].Command == "summarize"
				if summarize {
					result.WriteByte(query[i])
					i++
					continue
				}
			}

			// Check if this looks like tuple unpacking
			// Find the closing paren
			end := i + 1
			parenDepth := 1
			for end < len(query) && parenDepth > 0 {
				switch code[end] {
				case '(':
					parenDepth++
				case ')':
					parenDepth--
				}
				end++
			}

			if parenDepth == 0 && end < len(query) {
				// Check if what's inside looks like identifiers with commas
				inside := strings.ReplaceAll(code[i+1:end-1], "\x00", " ")
				if looksLikeTupleUnpacking(inside) {
					// Find the = sign after the closing paren
					eqIdx := end
					for eqIdx < len(query) && (query[eqIdx] == ' ' || query[eqIdx] == '\t') {
						eqIdx++
					}
					if eqIdx < len(query) && query[eqIdx] == '=' && (eqIdx+1 >= len(query) || query[eqIdx+1] != '=') {
						// This is tuple unpacking, replace with simple assignment
						if recorder != nil {
							recorder.Replace(i, end, "_tuple_result", "convertTupleUnpacking")
						}
						result.WriteString("_tuple_result")
						i = end
						continue
					}
				}
			}
		}
		result.WriteByte(query[i])
		i++
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("tuple unpack edit mismatch")
		}
	}
	return text
}

// looksLikeTupleUnpacking checks if content looks like "identifier, identifier, ..."
func looksLikeTupleUnpacking(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) == 0 {
		return false
	}

	// Must contain at least one comma
	if !strings.Contains(s, ",") {
		return false
	}

	// Split by comma and check each part is an identifier
	parts := strings.Split(s, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if len(part) == 0 {
			return false
		}
		// Check if it's a valid identifier
		for i, c := range part {
			if i == 0 {
				if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' {
					return false
				}
			} else {
				if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
					return false
				}
			}
		}
	}
	return true
}

// isValidPropertyKey checks if a string can be used as a property key in dot notation
// Note: We don't allow $ because it's not valid in our KQL grammar identifiers
func isValidPropertyKey(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i, c := range s {
		if i == 0 {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' {
				return false
			}
		} else {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
				return false
			}
		}
	}
	return true
}

// sanitizeIdentifier converts a string with special characters to a valid identifier
// e.g., "DataVolume(Bytes)" -> "_DataVolume_Bytes_", "Column Name" -> "_Column_Name_"
func sanitizeIdentifier(s string) string {
	var result strings.Builder
	result.WriteByte('_') // Start with underscore to ensure valid identifier
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			result.WriteRune(c)
		} else {
			result.WriteByte('_')
		}
	}
	result.WriteByte('_') // End with underscore
	return result.String()
}

// normalizeEscapeSequences converts literal \r\n to actual newlines and \uXXXX to Unicode chars, but only outside strings and comments
func normalizeEscapeSequences(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	inLineComment := false
	inBlockComment := false
	i := 0

	for i < len(query) {
		c := query[i]
		if inLineComment {
			result.WriteByte(c)
			i++
			if c == '\n' || c == '\r' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if c == '*' && i+1 < len(query) && query[i+1] == '/' {
				result.WriteString("*/")
				i += 2
				inBlockComment = false
			} else {
				result.WriteByte(c)
				i++
			}
			continue
		}
		if isStringLiteralStart(query, i) {
			end := stringLiteralEnd(query, i)
			if end < 0 {
				result.WriteString(query[i:])
				break
			}
			result.WriteString(query[i:end])
			i = end
			continue
		}
		if c == '/' && i+1 < len(query) {
			switch query[i+1] {
			case '/':
				result.WriteString("//")
				i += 2
				inLineComment = true
				continue
			case '*':
				result.WriteString("/*")
				i += 2
				inBlockComment = true
				continue
			}
		}

		// Outside strings, convert escape sequences
		if c == '\\' && i+1 < len(query) {
			next := query[i+1]
			switch next {
			case 'n':
				result.WriteByte('\n')
				if recorder != nil {
					recorder.replace(i, i+2, "\n", "")
				}
				i += 2
				continue
			case 'r':
				result.WriteByte('\r')
				if recorder != nil {
					recorder.replace(i, i+2, "\r", "")
				}
				i += 2
				continue
			case 't':
				result.WriteByte('\t')
				if recorder != nil {
					recorder.replace(i, i+2, "\t", "")
				}
				i += 2
				continue
			case 'u':
				// Handle Unicode escape sequence: \uXXXX
				if i+5 < len(query) {
					hex := query[i+2 : i+6]
					if isValidHex(hex) {
						start := i
						i += 6
						before := result.Len()
						handleUnicodeEscape(hex, &result)
						if recorder != nil {
							recorder.replace(start, i, result.String()[before:], "")
						}
						continue
					}
				}
			case '\\':
				// Handle double backslash followed by uXXXX: \\uXXXX
				if i+6 < len(query) && query[i+2] == 'u' {
					hex := query[i+3 : i+7]
					if isValidHex(hex) {
						start := i
						i += 7
						before := result.Len()
						handleUnicodeEscape(hex, &result)
						if recorder != nil {
							recorder.replace(start, i, result.String()[before:], "")
						}
						continue
					}
				}
			}
		}

		result.WriteByte(c)
		i++
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("escaped sequence edit mismatch")
		}
	}
	return text
}

// normalizeUnicodeWhitespace converts non-ASCII whitespace outside string
// literals to regular spaces so the lexer does not emit ERROR_CHAR tokens.
func normalizeUnicodeWhitespace(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	result.Grow(len(query))

	inString := false
	stringChar := byte(0)
	isVerbatim := false
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	for i := 0; i < len(query); {
		c := query[i]

		if !inString && c == '/' && i+1 < len(query) && query[i+1] == '/' {
			for i < len(query) && query[i] != '\n' && query[i] != '\r' {
				result.WriteByte(query[i])
				i++
			}
			continue
		}

		if !inString && c == '/' && i+1 < len(query) && query[i+1] == '*' {
			result.WriteByte(c)
			result.WriteByte(query[i+1])
			i += 2
			for i < len(query) {
				result.WriteByte(query[i])
				if query[i] == '*' && i+1 < len(query) && query[i+1] == '/' {
					i++
					result.WriteByte(query[i])
					i++
					break
				}
				i++
			}
			continue
		}

		if !inString && (c == '"' || c == '\'') {
			isVerbatim = i > 0 && query[i-1] == '@'
			inString = true
			stringChar = c
			result.WriteByte(c)
			i++
			continue
		}

		if inString {
			result.WriteByte(c)
			if c == stringChar {
				if isVerbatim {
					if i+1 < len(query) && query[i+1] == c {
						i++
						result.WriteByte(query[i])
					} else {
						inString = false
						isVerbatim = false
					}
				} else {
					// Regular strings of either quote style use backslash escapes.
					backslashes := 0
					for j := i - 1; j >= 0 && query[j] == '\\'; j-- {
						backslashes++
					}
					if backslashes%2 == 0 {
						inString = false
					}
				}
			}
			i++
			continue
		}

		if c < utf8.RuneSelf {
			result.WriteByte(c)
			i++
			continue
		}

		r, size := utf8.DecodeRuneInString(query[i:])
		if r == utf8.RuneError && size == 1 {
			result.WriteByte(c)
			i++
			continue
		}

		switch {
		case r == 0x200b || r == 0x200c || r == 0x200d || r == 0x2060 || r == 0xfeff:
			// Drop zero-width formatting characters outside string literals.
			if recorder != nil {
				recorder.replace(i, i+size, "", "")
			}
		case unicode.IsSpace(r):
			result.WriteByte(' ')
			if recorder != nil {
				recorder.replace(i, i+size, " ", "")
			}
		default:
			result.WriteRune(r)
		}
		i += size
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("Unicode whitespace edit mismatch")
		}
	}
	return text
}

// isValidHex checks if a 4-character string is valid hexadecimal
func isValidHex(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// handleUnicodeEscape converts a 4-digit hex code to appropriate output
func handleUnicodeEscape(hex string, result *strings.Builder) {
	// Convert hex to rune
	var codepoint rune
	for _, h := range hex {
		codepoint *= 16
		if h >= '0' && h <= '9' {
			codepoint += h - '0'
		} else if h >= 'a' && h <= 'f' {
			codepoint += h - 'a' + 10
		} else if h >= 'A' && h <= 'F' {
			codepoint += h - 'A' + 10
		}
	}
	// Replace certain problematic Unicode chars with space or skip them
	switch codepoint {
	case 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff: // zero-width chars
		// Skip these entirely
	case 0x202f, 0x00a0: // narrow no-break space, no-break space
		result.WriteByte(' ')
	case 0x201c, 0x201d: // curly double quotes
		result.WriteByte('"')
	case 0x2018, 0x2019: // curly single quotes
		result.WriteByte('\'')
	default:
		// Write the actual Unicode character
		result.WriteRune(codepoint)
	}
}

// normalizeSummarizeBy adds a dummy aggregation when summarize has only BY clause
// KQL allows "summarize by x" but grammar requires aggregation before BY
func normalizeSummarizeBy(query string, recorders ...*kqlSourceRecorder) string {
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query) + 32)
	lastCopied := 0
	changed := false
	searchFrom := 0
	var insertions []int
	var recorder *kqlSourceRecorder
	prefixEnd := 0
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
		prefixEnd = skipLetStatements(query)
	}

	for {
		idx := indexKeyword(lowerQuery, "summarize", searchFrom)
		if idx == -1 {
			break
		}

		afterSummarize := idx + len("summarize")
		byStart := afterSummarize
		for byStart < len(query) && (query[byStart] == ' ' || query[byStart] == '\t' || query[byStart] == '\n' || query[byStart] == '\r') {
			byStart++
		}

		if hasKeywordPrefix(lowerQuery[byStart:], "by") {
			// The leading lexical let prefix is discarded before this parse's
			// selected query is parsed. Its independently parsed RHS gets its own
			// source inventory, so leave a proven unowned prefix unchanged here.
			preservePrefix := recorder != nil && byStart+len("by") <= prefixEnd
			if preservePrefix {
				selected := recorder.Source.Occurrences[recorder.Source.SelectedOwnerID].Span
				at := 0
				for _, piece := range recorder.Source.Pieces {
					recorder.Budget.step()
					end := at + len(piece.Text)
					if end > idx && at < byStart+len("by") && (piece.OccurrenceID != -1 || piece.Origin.End > selected.Start || piece.Origin.Start >= piece.Origin.End) {
						preservePrefix = false
						break
					}
					at = end
				}
			}
			if preservePrefix {
				searchFrom = afterSummarize
				continue
			}
			b.WriteString(query[lastCopied:byStart])
			b.WriteString("count() ")
			insertions = append(insertions, byStart)
			lastCopied = byStart
			changed = true
		}

		searchFrom = afterSummarize
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	if recorder != nil {
		for _, at := range insertions {
			recordKQLInsertion(recorder, at, "count() ", "normalizeSummarizeBy")
		}
		finishKQLRecorded(query, b.String(), recorder)
	}
	return b.String()
}

// stripReturnTypeAnnotations removes return type annotations from evaluate statements
// evaluate func(x) : (col:type, ...) -> evaluate func(x)
func stripReturnTypeAnnotations(query string, recorders ...*kqlSourceRecorder) string {
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	for {
		// Find "evaluate"
		rel := strings.Index(lowerQuery[searchFrom:], "evaluate")
		if rel == -1 {
			break
		}
		idx := searchFrom + rel

		// Find the closing paren of the evaluate function call
		evalSearchStart := idx + 8
		parenStart := -1
		for i := evalSearchStart; i < len(query); i++ {
			if lowerQuery[i] == 0 {
				continue
			}
			if query[i] == '(' {
				parenStart = i
				break
			}
			if query[i] != ' ' && query[i] != '\t' && query[i] != '\n' && query[i] != '\r' &&
				((query[i] < 'a' || query[i] > 'z') &&
					(query[i] < 'A' || query[i] > 'Z') &&
					query[i] != '_') {
				break
			}
		}

		if parenStart == -1 {
			searchFrom = idx + 8
			continue
		}

		// Find matching closing paren
		depth := 1
		parenEnd := parenStart + 1
		for parenEnd < len(query) && depth > 0 {
			if lowerQuery[parenEnd] == 0 {
				parenEnd++
				continue
			}
			switch query[parenEnd] {
			case '(':
				depth++
			case ')':
				depth--
			}
			parenEnd++
		}

		if depth != 0 {
			break
		}

		// Now look for " : (" after the closing paren
		colonStart := parenEnd
		for colonStart < len(query) && (query[colonStart] == ' ' || query[colonStart] == '\t' || query[colonStart] == '\n' || query[colonStart] == '\r') {
			colonStart++
		}

		if colonStart >= len(query) || query[colonStart] != ':' {
			// No colon after evaluate, continue
			searchFrom = idx + 8
			continue
		}

		// Find the opening paren after the colon
		typeStart := colonStart + 1
		for typeStart < len(query) && (query[typeStart] == ' ' || query[typeStart] == '\t' || query[typeStart] == '\n' || query[typeStart] == '\r') {
			typeStart++
		}

		if typeStart >= len(query) || query[typeStart] != '(' {
			searchFrom = idx + 8
			continue
		}

		// Find the matching closing paren for the type specification
		depth = 1
		typeEnd := typeStart + 1
		for typeEnd < len(query) && depth > 0 {
			if lowerQuery[typeEnd] == 0 {
				typeEnd++
				continue
			}
			switch query[typeEnd] {
			case '(':
				depth++
			case ')':
				depth--
			}
			typeEnd++
		}

		if depth != 0 {
			break
		}

		// Remove from colon to closing paren: "evaluate func(...) : (...)" -> "evaluate func(...)"
		// Copy everything up to parenEnd (keep the function call), skip parenEnd..typeEnd (the type annotation)
		b.WriteString(query[lastCopied:parenEnd])
		if recorder != nil {
			recorder.Replace(parenEnd, typeEnd, "", "stripReturnTypeAnnotations")
		}
		lastCopied = typeEnd
		searchFrom = typeEnd
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := b.String()
	if recorder != nil {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != result {
			sourceAbort("return type deletion edit mismatch")
		}
	}
	return result
}

// lookupContainsUnionOperator scans the syntax-masked RHS. Parentheses inherit
// tabular ownership only at a source position or as join/lookup inputs; scalar
// parentheses (for example project (union)) cannot introduce an operator.
func lookupContainsUnionOperator(s string, budget *parseBudget) bool {
	type scope struct{ tabular, start, inputs bool }
	current := scope{tabular: true, start: true}
	var parents []scope
	for i := 0; i < len(s); {
		budget.step()
		c := s[i]
		if c == 0 || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		switch c {
		case '(':
			childTabular := current.tabular && (current.start || current.inputs)
			current.start = false
			parents = appendTemporary(parents, budget, current)
			current = scope{tabular: childTabular, start: childTabular}
			i++
			continue
		case ')':
			if len(parents) > 0 {
				current = parents[len(parents)-1]
				parents = parents[:len(parents)-1]
			}
			i++
			continue
		case '|':
			if current.tabular {
				current.start = true
				current.inputs = false
			}
			i++
			continue
		}
		if isKQLIdentifierByte(c) {
			start := i
			for i < len(s) && isKQLIdentifierByte(s[i]) {
				budget.step()
				i++
			}
			word := s[start:i]
			if current.tabular && current.start {
				if word == "union" {
					return true
				}
				current.inputs = word == "join" || word == "lookup" || word == "materialize"
			}
			if word == "on" {
				current.inputs = false
			}
			current.start = false
			continue
		}
		current.start = false
		i++
	}
	return false
}

// normalizeLookupSubquery simplifies complex expressions inside lookup subqueries
// lookup (union T1, T2) -> lookup (LookupTable)
// The grammar only supports simple table references inside lookup
func normalizeLookupSubquery(query string, recorders ...*kqlSourceRecorder) string {
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	for {
		idx := indexKeyword(lowerQuery, "lookup", searchFrom)
		if idx == -1 {
			break
		}

		// Find the opening paren
		parenStart := idx + 6
		for parenStart < len(query) && (query[parenStart] == ' ' || query[parenStart] == '\t' || query[parenStart] == '\n' || query[parenStart] == '\r') {
			parenStart++
		}

		if parenStart < len(query) && query[parenStart] != '(' {
			optionStart := parenStart
			for parenStart < len(query) && query[parenStart] != '(' && query[parenStart] != '|' && query[parenStart] != ' ' && query[parenStart] != '\t' && query[parenStart] != '\n' && query[parenStart] != '\r' {
				parenStart++
			}
			optionText := strings.TrimSpace(lowerQuery[optionStart:parenStart])
			if optionText == "" || !strings.HasPrefix(optionText, "kind=") {
				searchFrom = idx + 6
				continue
			}
			for parenStart < len(query) && (query[parenStart] == ' ' || query[parenStart] == '\t') {
				parenStart++
			}
		}

		if parenStart >= len(query) || query[parenStart] != '(' {
			// No paren, skip
			searchFrom = idx + 6
			continue
		}

		// Check if there's a union inside the paren
		// Find content between ( and matching )
		depth := 1
		parenEnd := parenStart + 1
		for parenEnd < len(query) && depth > 0 {
			if lowerQuery[parenEnd] == 0 {
				parenEnd++
				continue
			}
			switch query[parenEnd] {
			case '(':
				depth++
			case ')':
				depth--
			}
			parenEnd++
		}

		if depth != 0 {
			break
		}

		// Only a tabular union operator requires this opaque replacement.
		content := lowerQuery[parenStart+1 : parenEnd-1]
		var budget *parseBudget
		if recorder != nil {
			budget = recorder.Budget
		}
		if lookupContainsUnionOperator(content, budget) {
			// Replace entire (union ...) with (LookupTable)
			// Keep the parens: copy up to parenStart+1, write "LookupTable", skip to parenEnd-1
			b.WriteString(query[lastCopied : parenStart+1])
			b.WriteString("LookupTable")
			if recorder != nil {
				recorder.Replace(parenStart+1, parenEnd-1, "LookupTable", "normalizeLookupSubquery")
			}
			lastCopied = parenEnd - 1
			searchFrom = parenEnd
			changed = true
		} else {
			// No union, advance
			searchFrom = parenEnd
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := b.String()
	if recorder != nil {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != result {
			sourceAbort("lookup subquery edit mismatch")
		}
	}
	return result
}

// stripMvApplySubquery hides on-clause bodies from outer condition extraction.
// With source ownership, a mapped placeholder preserves the authored stage;
// without it, the legacy normalization removes the entire operator.
func stripMvApplySubquery(query string, recorders ...*kqlSourceRecorder) string {
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	pieceIndex, pieceStart := 0, 0
	// Edits are discovered in source order. Advance through the source pieces
	// once rather than restarting an owner lookup for every mv-apply stage.
	stageOwner := func(start, end int) (int, bool) {
		checkedKQLSpan(kqlByteSpan{start, end}, recorder.Source.Text)
		pieces := recorder.Source.Pieces
		for pieceIndex < len(pieces) && pieceStart+len(pieces[pieceIndex].Text) <= start {
			recorder.Budget.step()
			pieceStart += len(pieces[pieceIndex].Text)
			pieceIndex++
		}
		owner, at := -1, pieceStart
		for i := pieceIndex; i < len(pieces) && at < end; i++ {
			recorder.Budget.step()
			piece := pieces[i]
			next := at + len(piece.Text)
			if next > start {
				id := piece.OccurrenceID
				for id >= 0 && id < len(recorder.Source.Occurrences) && recorder.Source.Occurrences[id].Kind != "stage" {
					recorder.Budget.step()
					id = recorder.Source.Occurrences[id].ParentID
				}
				if id < 0 || owner >= 0 && owner != id {
					return 0, false
				}
				owner = id
			}
			at = next
		}
		return owner, owner >= 0
	}

	for {
		// Find "| mv-apply" (the full operator with pipe)
		rel := strings.Index(lowerQuery[searchFrom:], "| mv-apply")
		if rel == -1 {
			break
		}
		idx := searchFrom + rel

		// Find " on " or " on(" after mv-apply
		mvSearchStart := idx + 10
		onIdx := -1
		for i := mvSearchStart; i < len(query)-3; i++ {
			if (query[i] == ' ' || query[i] == '\n' || query[i] == '\t') &&
				lowerQuery[i+1:i+3] == "on" &&
				(i+3 >= len(query) || query[i+3] == ' ' || query[i+3] == '\n' || query[i+3] == '\t' || query[i+3] == '(') {
				onIdx = i + 1
				break
			}
		}

		if onIdx == -1 {
			// No "on" found for this mv-apply, it's a simple mv-apply without subquery - keep it
			searchFrom = idx + 10
			continue
		}

		// Find the opening paren after "on"
		parenStart := onIdx + 2
		for parenStart < len(query) && (query[parenStart] == ' ' || query[parenStart] == '\t' || query[parenStart] == '\n') {
			parenStart++
		}

		if parenStart >= len(query) || query[parenStart] != '(' {
			// No paren after "on", just "on" keyword (edge case) - skip
			searchFrom = idx + 10
			continue
		}

		// Find matching closing paren
		depth := 1
		parenEnd := parenStart + 1
		for parenEnd < len(query) && depth > 0 {
			if lowerQuery[parenEnd] == 0 {
				parenEnd++
				continue
			}
			switch query[parenEnd] {
			case '(':
				depth++
			case ')':
				depth--
			}
			parenEnd++
		}

		if depth != 0 {
			// Unbalanced parens, skip
			break
		}

		// Keep an inventoried operator as an opaque parser-only stage, so later
		// stages retain their authored ordinals. The mapped owner restores the
		// actual command and source in public dataflow; child predicates remain
		// governed by the existing mv-apply completeness check.
		placeholder := false
		if recorder != nil {
			if owner, ok := stageOwner(idx+2, idx+2+len("mv-apply")); ok {
				recorder.ReplaceOwned(idx, parenEnd, "| take 0 ", "normalizeMvApplyStage", owner)
				placeholder = true
			} else {
				recorder.Replace(idx, parenEnd, "", "stripMvApplySubquery")
			}
		}
		b.WriteString(query[lastCopied:idx])
		if placeholder {
			b.WriteString("| take 0 ")
		}
		lastCopied = parenEnd
		searchFrom = parenEnd
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := b.String()
	if recorder != nil {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != result {
			sourceAbort("mv-apply deletion edit mismatch")
		}
	}
	return result
}

// normalizeParseStages keeps each parse operator's authored pipeline position
// while making its output explicitly opaque to the condition/dataflow walkers.
// The parser-only take(0) stage is never published: source ownership restores
// the authored parse command, and the rewrite marker forces opaque handling.
func normalizeParseStages(query string, recorders ...*kqlSourceRecorder) string {
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var sourceEdits []kqlSourceEdit
	findNextParse := func(from int) (int, int) {
		bestAt, bestLength := -1, 0
		for _, candidate := range []struct {
			text string
			len  int
		}{
			{"| parse ", len("parse")}, {"| parse\t", len("parse")}, {"| parse\n", len("parse")},
			{"| parse-where ", len("parse-where")}, {"| parse-where\t", len("parse-where")}, {"| parse-where\n", len("parse-where")},
		} {
			at := strings.Index(lowerQuery[from:], candidate.text)
			if at >= 0 && (bestAt < 0 || at < bestAt) {
				bestAt, bestLength = at, candidate.len
			}
		}
		if bestAt < 0 {
			return -1, 0
		}
		return from + bestAt, bestLength
	}

	for {
		// Select the earliest parse-family operator. Searching plain parse
		// first would skip an earlier parse-where when both occur in one query.
		idx, parseKeywordLen := findNextParse(searchFrom)
		if idx == -1 {
			break
		}

		// Find the end of this parse statement (next pipe, closing paren, or end of query)
		parseStart := idx + 2 + parseKeywordLen
		pipeOrEnd := parseStart

		// Count starting paren depth from query beginning to idx, ignoring
		// protected literals and comments.
		parenDepth := 0
		for i := 0; i < idx; i++ {
			if lowerQuery[i] == 0 {
				continue
			}
			switch lowerQuery[i] {
			case '(':
				parenDepth++
			case ')':
				parenDepth--
			}
		}
		startingDepth := parenDepth

		for pipeOrEnd < len(query) {
			c := lowerQuery[pipeOrEnd]
			if c == 0 {
				pipeOrEnd++
				continue
			}
			endStage := false
			switch c {
			case '|':
				// The syntax view masks string and comment contents.
				endStage = true
			case ';':
				// Semicolon ends statements (like let statements that contain parse)
				endStage = parenDepth <= startingDepth
			case ')':
				// Closing paren - stop here if we'd go below starting depth
				if parenDepth <= startingDepth {
					endStage = true
				} else {
					parenDepth--
				}
			case '(':
				parenDepth++
			case '\n':
				// Check if next non-whitespace is a new operator
				nextNonSpace := pipeOrEnd + 1
				for nextNonSpace < len(query) && (query[nextNonSpace] == ' ' || query[nextNonSpace] == '\t') {
					nextNonSpace++
				}
				if nextNonSpace < len(query) && lowerQuery[nextNonSpace] == '|' {
					pipeOrEnd = nextNonSpace
					endStage = true
				}
			}
			if endStage {
				break
			}
			pipeOrEnd++
		}

		// Replace an inventoried selected-query parse body with a harmless
		// tabular placeholder and retain its authored stage occurrence. A parse
		// in a leading let is outside this source inventory, so preserve the
		// previous deletion behavior for that unselected text.
		placeholder := false
		if len(recorders) > 0 && recorders[0] != nil {
			recorder := recorders[0]
			if recorder.Source.Text == query {
				owner, owned := recorder.Owner(idx+2, idx+2+parseKeywordLen, "stage")
				if owned {
					recorder.Budget.outputSize(1)
					sourceEdits = append(sourceEdits, kqlSourceEdit{
						Start: idx, End: pipeOrEnd, Rewrite: "normalizeParseStage",
						Parts: []kqlSourcePart{{Text: "| take 0 ", Origin: recorder.Source.Occurrences[owner].Span, OccurrenceID: owner}},
					})
					placeholder = true
				} else {
					sourceEdits = append(sourceEdits, kqlSourceEdit{Start: idx, End: pipeOrEnd, Rewrite: "stripParseStatements"})
				}
			}
		}
		b.WriteString(query[lastCopied:idx])
		if placeholder {
			b.WriteString("| take 0 ")
		}
		lastCopied = pipeOrEnd
		searchFrom = pipeOrEnd
		changed = true
	}

	if !changed {
		return query
	}
	if len(sourceEdits) > 0 {
		recorder := recorders[0]
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, sourceEdits, recorder.Budget)
	}
	b.WriteString(query[lastCopied:])
	return b.String()
}

// normalizeNotEqualOperator converts SQL-style <> to KQL !=
// Handles all spacing variations: x<>y, x<> y, x <> y, x<>"foo"
func normalizeNotEqualOperator(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	result.Grow(len(query))
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	code := kqlSyntaxView(query, recorders...)
	i := 0
	for i < len(query) {
		// Check for <> pattern
		if i+1 < len(query) && code[i] == '<' && code[i+1] == '>' {
			result.WriteString("!=")
			if recorder != nil {
				recorder.replace(i, i+2, "!=", "")
			}
			i += 2
			continue
		}
		result.WriteByte(query[i])
		i++
	}
	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("not-equal edit mismatch")
		}
	}
	return text
}

// normalizeDistinctColumns strips function wrappers from distinct column lists
// distinct a, tostring(b), c -> distinct a, b, c
// The grammar only supports simple column names in distinct, not expressions
func normalizeDistinctColumns(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	// Find each distinct clause
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		// Find "distinct " (must have space after to avoid "distinctive" etc)
		pos := strings.Index(lowerQuery[searchFrom:], "distinct ")
		if pos == -1 {
			break
		}
		keywordStart := searchFrom + pos
		distinctStart := keywordStart + len("distinct ")
		// A suffix of an identifier or a hyphenated operator (notably
		// sample-distinct) is not the distinct operator. Do not rewrite its
		// operands; the generated grammar handles them in their own scope.
		if keywordStart > 0 && (isIdentChar(lowerQuery[keywordStart-1]) || lowerQuery[keywordStart-1] == '-' || lowerQuery[keywordStart-1] == '.') {
			if recorder != nil {
				recorder.Budget.step()
			}
			searchFrom = distinctStart
			continue
		}

		// Find the end of the distinct clause (next pipe, newline, or end)
		endPos := len(query)
		columnEnd := distinctStart
		parenDepth := 0
	distinctScan:
		for i := distinctStart; i < len(query); i++ {
			switch lowerQuery[i] {
			case '(':
				parenDepth++
			case ')':
				if parenDepth == 0 {
					// A closing paren at the outer level ends a nested tabular
					// expression. Do not let its enclosing operator text become
					// part of this distinct stage's replacement span.
					endPos = i
					break distinctScan
				}
				parenDepth--
			case '|', '\n':
				if parenDepth == 0 {
					endPos = i
					break distinctScan
				}
			}
			if !isKQLSpaceByte(query[i]) {
				columnEnd = i + 1
			}
		}

		// Process the column list
		// Whitespace immediately before the pipe/newline belongs to the
		// surrounding query owner, not necessarily this distinct stage (for
		// example, a distinct nested in toscalar()). Keep that trivia outside
		// the replacement span so source provenance stays within the operator.
		columnPart := query[distinctStart:columnEnd]
		normalizedCols := normalizeDistinctColumnList(columnPart)
		if recorder != nil && normalizedCols != columnPart {
			recorder.Replace(distinctStart, columnEnd, normalizedCols, "normalizeDistinctColumns")
		}

		// Write everything up to distinctStart, then the normalized columns
		b.WriteString(query[lastCopied:distinctStart])
		b.WriteString(normalizedCols)
		b.WriteString(query[columnEnd:endPos])
		lastCopied = endPos
		// Adjust searchFrom relative to what's been written vs original
		// Since we're searching lowerQuery (original), we need to advance past endPos
		searchFrom = endPos
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// normalizeDistinctColumnList processes the column list portion of a distinct clause
// Unwraps single-argument function calls like tostring(x) -> x
// Keeps multi-argument or complex functions as-is to avoid breaking them
func normalizeDistinctColumnList(columns string) string {
	var result strings.Builder
	i := 0

	for i < len(columns) {
		// Skip whitespace
		if columns[i] == ' ' || columns[i] == '\t' {
			result.WriteByte(columns[i])
			i++
			continue
		}

		// Check for comma
		if columns[i] == ',' {
			result.WriteByte(columns[i])
			i++
			continue
		}

		// Handle string literals - pass through as-is
		if columns[i] == '"' || columns[i] == '\'' {
			quote := columns[i]
			result.WriteByte(columns[i])
			i++
			for i < len(columns) && columns[i] != quote {
				if columns[i] == '\\' && i+1 < len(columns) {
					result.WriteByte(columns[i])
					i++
				}
				if i < len(columns) {
					result.WriteByte(columns[i])
					i++
				}
			}
			if i < len(columns) {
				result.WriteByte(columns[i]) // closing quote
				i++
			}
			continue
		}

		// Handle other non-identifier characters - pass through
		if !isIdentChar(columns[i]) && columns[i] != '.' {
			result.WriteByte(columns[i])
			i++
			continue
		}

		// Read an identifier or function call
		start := i
		// Read the identifier
		for i < len(columns) && (isIdentChar(columns[i]) || columns[i] == '.') {
			i++
		}
		name := columns[start:i]

		// Skip whitespace
		wsStart := i
		for i < len(columns) && (columns[i] == ' ' || columns[i] == '\t') {
			i++
		}

		// Check if followed by = (alias assignment: Alias = Field)
		if i < len(columns) && columns[i] == '=' {
			// Skip the alias and = sign, read the actual expression until the
			// next top-level comma. The RHS can be a wrapper function such as
			// tostring(Device.Name), not only a bare identifier.
			i++ // skip =
			// Skip whitespace after =
			for i < len(columns) && (columns[i] == ' ' || columns[i] == '\t') {
				i++
			}
			exprStart := i
			depth := 0
			var quote byte
			for i < len(columns) {
				ch := columns[i]
				if quote != 0 {
					if ch == '\\' && i+1 < len(columns) {
						i += 2
						continue
					}
					if ch == quote {
						quote = 0
					}
					i++
					continue
				}
				if ch == '"' || ch == '\'' {
					quote = ch
					i++
					continue
				}
				switch ch {
				case '(':
					depth++
				case ')':
					if depth > 0 {
						depth--
					}
				case ',':
					if depth == 0 {
						goto writeAliasExpression
					}
				}
				i++
			}
		writeAliasExpression:
			expression := strings.TrimSpace(columns[exprStart:i])
			if expression == "" {
				result.WriteString("_distinct_col_")
			} else {
				result.WriteString(normalizeDistinctColumnList(expression))
			}
			continue
		}

		// Check if followed by (
		if i < len(columns) && columns[i] == '(' {
			// This is a function call - extract first argument
			parenDepth := 1
			argStart := i + 1
			i++
			for i < len(columns) && parenDepth > 0 {
				switch columns[i] {
				case '(':
					parenDepth++
				case ')':
					parenDepth--
				case '"', '\'':
					// Skip string literal
					quote := columns[i]
					i++
					for i < len(columns) && columns[i] != quote {
						if columns[i] == '\\' && i+1 < len(columns) {
							i++
						}
						i++
					}
				}
				i++
			}
			// Extract the first argument from any function call
			// For distinct, the grammar doesn't support function calls at all
			if parenDepth == 0 {
				// Get content inside parentheses. Only unwrap single-argument
				// wrappers; multi-argument calls carry semantics we must keep.
				content := columns[argStart : i-1]
				args := splitCommaList(content)
				if len(args) != 1 {
					result.WriteString(columns[start:i])
					continue
				}
				firstArg := strings.TrimSpace(stripOuterParens(args[0]))

				// Check if first arg is a simple identifier (optionally with dots)
				isSimple := len(firstArg) > 0
				for _, c := range firstArg {
					if !isIdentChar(byte(c)) && c != '.' {
						isSimple = false
						break
					}
				}
				if isSimple {
					// If there's a dot (property access), use only the last part
					// distinct doesn't support property access like x.y
					if dotIdx := strings.LastIndex(firstArg, "."); dotIdx != -1 {
						firstArg = firstArg[dotIdx+1:]
					}
					result.WriteString(firstArg)
				} else {
					// First arg is complex, use placeholder
					result.WriteString("_distinct_col_")
				}
			} else {
				// Malformed parens, use placeholder
				result.WriteString("_distinct_col_")
			}
		} else {
			// Plain identifier - restore any whitespace we skipped
			result.WriteString(name)
			i = wsStart
			for i < len(columns) && (columns[i] == ' ' || columns[i] == '\t') {
				result.WriteByte(columns[i])
				i++
			}
		}
	}

	return result.String()
}

// stripTrailingSemicolonsAndComments removes trailing semicolons and line comments
// Handles patterns like "| where x == 1; // comment" -> "| where x == 1"
func stripTrailingSemicolonsAndComments(query string, recorders ...*kqlSourceRecorder) string {
	result := query

	for {
		// Strip trailing whitespace
		result = strings.TrimRight(result, " \t\n\r")
		if len(result) == 0 {
			break
		}

		// Check for trailing line comment (find last // not in a string or
		// in a comment)
		lastCommentIdx := -1
		for i := 0; i < len(result); {
			switch {
			case isStringLiteralStart(result, i):
				end := stringLiteralEnd(result, i)
				if end < 0 {
					end = len(result)
				}
				i = end
			case strings.HasPrefix(result[i:], "/*"):
				if end := strings.Index(result[i+2:], "*/"); end >= 0 {
					i += end + 4
				} else {
					i = len(result)
				}
			case result[i] == '/' && i+1 < len(result) && result[i+1] == '/':
				lastCommentIdx = i
				for i < len(result) && result[i] != '\r' && result[i] != '\n' {
					i++
				}
			default:
				i++
			}
		}

		// If there's a trailing line comment on the last line, strip it
		if lastCommentIdx != -1 {
			// Check if there's a newline after this comment
			hasNewlineAfter := false
			for j := lastCommentIdx + 2; j < len(result); j++ {
				if result[j] == '\r' || result[j] == '\n' {
					hasNewlineAfter = true
					break
				}
			}
			if !hasNewlineAfter {
				// This comment is at the end - strip it
				result = strings.TrimRight(result[:lastCommentIdx], " \t")
				continue
			}
		}

		// Check for trailing semicolon
		if strings.HasSuffix(result, ";") {
			result = strings.TrimSuffix(result, ";")
			continue
		}

		// No more changes
		break
	}

	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query && len(result) < len(query) {
		recorder := recorders[0]
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, []kqlSourceEdit{{Start: len(result), End: len(query)}}, recorder.Budget)
		if recorder.Source.Text != result {
			sourceAbort("trailing suffix edit mismatch")
		}
	}
	return result
}

// stripRenderParameters removes parameters from render operator
// render areachart kind=stacked -> render areachart
// The grammar doesn't support all render parameter forms (like kind=value without parens)
func stripRenderParameters(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	// Find render operator
	lowerQuery := kqlSyntaxView(query, recorders...)
	idx := strings.Index(lowerQuery, "| render ")
	if idx == -1 {
		idx = strings.Index(lowerQuery, "|render ")
	}
	if idx == -1 {
		return query
	}

	// Find start of render clause (after "| render ")
	renderStart := idx
	for renderStart < len(query) && query[renderStart] != 'r' && query[renderStart] != 'R' {
		renderStart++
	}

	// Skip "render "
	renderStart += 7
	for renderStart < len(query) && (query[renderStart] == ' ' || query[renderStart] == '\t') {
		renderStart++
	}

	// Read the chart type (first identifier)
	chartTypeStart := renderStart
	for renderStart < len(query) && isIdentChar(query[renderStart]) {
		renderStart++
	}

	// chartType ends at renderStart now
	// Skip any whitespace
	for renderStart < len(query) && (query[renderStart] == ' ' || query[renderStart] == '\t') {
		renderStart++
	}

	// If followed by "with" in parens, that's fine
	// If followed by identifier=value (like kind=stacked), strip it
	if renderStart < len(query) && query[renderStart] != '\n' && query[renderStart] != '|' {
		// Check if it's "with ("
		remaining := strings.ToLower(query[renderStart:])
		if strings.HasPrefix(remaining, "with ") || strings.HasPrefix(remaining, "with(") {
			// Keep "with (...)" - find the end
			return query
		}
		// Otherwise strip everything after chart type until newline or pipe or end
		end := renderStart
		for end < len(query) && query[end] != '\n' && query[end] != '|' {
			end++
		}
		if recorder != nil {
			recorder.Replace(renderStart-1, end, "", "stripRenderParameters")
		}
		return finishKQLRecorded(query, query[:chartTypeStart]+query[chartTypeStart:renderStart-1]+query[end:], recorder)
	}

	return query
}

// normalizeTimespanLiterals shortens long-form timespan units outside literals
// and comments so the lexer recognizes them.
func normalizeTimespanLiterals(query string) string {
	suffixMap := map[string]string{
		"min":     "m",
		"minute":  "m",
		"minutes": "m",
		"sec":     "s",
		"second":  "s",
		"seconds": "s",
		"hour":    "h",
		"hours":   "h",
		"day":     "d",
		"days":    "d",
	}

	protected := protectedKQLBytes(query, nil)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	for i := 0; i < len(query); i++ {
		if protected[i] || query[i] < '0' || query[i] > '9' || i > 0 && isIdentChar(query[i-1]) {
			continue
		}
		numEnd := i + 1
		for numEnd < len(query) && query[numEnd] >= '0' && query[numEnd] <= '9' {
			numEnd++
		}
		for longSuffix, shortSuffix := range suffixMap {
			if numEnd+len(longSuffix) > len(query) || !strings.EqualFold(query[numEnd:numEnd+len(longSuffix)], longSuffix) {
				continue
			}
			afterSuffix := numEnd + len(longSuffix)
			if afterSuffix < len(query) && isIdentChar(query[afterSuffix]) {
				continue
			}
			b.WriteString(query[lastCopied:numEnd])
			b.WriteString(shortSuffix)
			lastCopied = afterSuffix
			i = afterSuffix - 1
			break
		}
	}
	if lastCopied == 0 {
		return query
	}
	b.WriteString(query[lastCopied:])
	return b.String()
}

// normalizeTrailingDecimals adds a zero after trailing decimal points
// The grammar requires at least one digit after the decimal: 1000. -> 1000.0
func normalizeTrailingDecimals(query string) string {
	var result strings.Builder
	result.Grow(len(query))
	protected := protectedKQLBytes(query, nil)
	inString := false
	stringChar := byte(0)
	isVerbatim := false

	for i := 0; i < len(query); i++ {
		c := query[i]
		if protected[i] {
			result.WriteByte(c)
			continue
		}

		// Track strings to avoid modifying decimals inside string literals
		if !inString && (c == '"' || c == '\'') {
			inString = true
			stringChar = c
			isVerbatim = i > 0 && query[i-1] == '@'
			result.WriteByte(c)
			continue
		}
		if inString {
			if c == stringChar {
				if isVerbatim {
					if i+1 < len(query) && query[i+1] == stringChar {
						result.WriteByte(c)
						i++
						result.WriteByte(query[i])
						continue
					}
					inString = false
					isVerbatim = false
				} else {
					// Regular strings of either quote style use backslash escapes.
					backslashes := 0
					for j := i - 1; j >= 0 && query[j] == '\\'; j-- {
						backslashes++
					}
					if backslashes%2 == 0 {
						inString = false
					}
				}
			}
			result.WriteByte(c)
			continue
		}

		// Check for pattern: digit followed by . not followed by digit
		if c == '.' && i > 0 && isDigit(query[i-1]) {
			// Check what follows the dot
			nextIdx := i + 1
			if (nextIdx >= len(query) || (!isDigit(query[nextIdx]) && query[nextIdx] != '.')) &&
				isStandaloneNumericLiteralBeforeDot(query, i) &&
				isTrailingDecimalBoundary(query, nextIdx) {
				// Trailing decimal point - add .0
				result.WriteByte('.')
				result.WriteByte('0')
				continue
			}
		}

		result.WriteByte(c)
	}

	return result.String()
}

func isStandaloneNumericLiteralBeforeDot(query string, dotIdx int) bool {
	start := dotIdx - 1
	for start >= 0 && isDigit(query[start]) {
		start--
	}
	if start < 0 {
		return true
	}
	return !isIdentChar(query[start]) && query[start] != '.'
}

func isTrailingDecimalBoundary(query string, idx int) bool {
	if idx >= len(query) {
		return true
	}
	switch query[idx] {
	case ' ', '\t', '\r', '\n', ',', ';', ')', ']', '}', '|', '+', '-', '*', '/', '%', '=', '!', '<', '>':
		return true
	default:
		return false
	}
}

// normalizeNullEscapes converts \0 to \x00 in regular strings
// The KQL grammar only supports \x hex escapes, not bare \0
func normalizeNullEscapes(query string, recorders ...*kqlSourceRecorder) string {
	var result strings.Builder
	result.Grow(len(query) + 50) // Extra space for expanded escapes

	inSingleQuote := false
	inDoubleQuote := false
	inVerbatim := false // @"..." or @'...'
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	for i := 0; i < len(query); i++ {
		c := query[i]

		// Check for verbatim string start
		if !inSingleQuote && !inDoubleQuote && !inVerbatim && c == '@' && i+1 < len(query) {
			if query[i+1] == '"' || query[i+1] == '\'' {
				result.WriteByte(c)
				result.WriteByte(query[i+1])
				inVerbatim = true
				if query[i+1] == '"' {
					inDoubleQuote = true
				} else {
					inSingleQuote = true
				}
				i++
				continue
			}
		}

		// Track string state
		if c == '"' && !inSingleQuote {
			if inVerbatim && inDoubleQuote {
				// Check for doubled quote (escape in verbatim)
				if i+1 < len(query) && query[i+1] == '"' {
					result.WriteByte(c)
					result.WriteByte(query[i+1])
					i++
					continue
				}
				inDoubleQuote = false
				inVerbatim = false
			} else if !inVerbatim {
				inDoubleQuote = !inDoubleQuote
			}
		} else if c == '\'' && !inDoubleQuote {
			if inVerbatim && inSingleQuote {
				// Check for doubled quote (escape in verbatim)
				if i+1 < len(query) && query[i+1] == '\'' {
					result.WriteByte(c)
					result.WriteByte(query[i+1])
					i++
					continue
				}
				inSingleQuote = false
				inVerbatim = false
			} else if !inVerbatim {
				inSingleQuote = !inSingleQuote
			}
		}

		// Check for \0 in regular strings (not verbatim)
		if (inSingleQuote || inDoubleQuote) && !inVerbatim && c == '\\' && i+1 < len(query) && query[i+1] == '0' {
			// Check that it's not followed by more digits (like \012 octal) or x (like \0x...)
			nextAfter := i + 2
			_, _, nextDigit := kqlOctalDigit(query[nextAfter:])
			if nextAfter >= len(query) || (!nextDigit && query[nextAfter] != 'x') {
				// Convert \0 to \x00
				if recorder != nil {
					recorder.Replace(i, i+2, "\\x00", "")
				}
				result.WriteString("\\x00")
				i++ // Skip the '0'
				continue
			}
		}

		// Handle regular escapes - skip past the escaped character
		if (inSingleQuote || inDoubleQuote) && !inVerbatim && c == '\\' && i+1 < len(query) {
			result.WriteByte(c)
			i++
			result.WriteByte(query[i])
			continue
		}

		result.WriteByte(c)
	}

	text := result.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("null escape edit mismatch")
		}
	}
	return text
}

// isDigit checks if a byte is a digit
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// isIdentChar checks if a byte can be part of an identifier
func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// UTF-8 bytes conservatively continue an identifier for lexical boundary
// purposes; full identifier validation belongs to the parser.
func isKQLIdentifierByte(c byte) bool {
	return isIdentChar(c) || c >= utf8.RuneSelf
}

func hasKeywordPrefix(s, keyword string) bool {
	if !strings.HasPrefix(s, keyword) {
		return false
	}
	return len(s) == len(keyword) || !isKQLIdentifierByte(s[len(keyword)])
}

func indexKeyword(s, keyword string, start int) int {
	for start < len(s) {
		idx := strings.Index(s[start:], keyword)
		if idx == -1 {
			return -1
		}
		idx += start
		beforeOK := idx == 0 || !isKQLIdentifierByte(s[idx-1])
		after := idx + len(keyword)
		afterOK := after >= len(s) || !isKQLIdentifierByte(s[after])
		if beforeOK && afterOK {
			return idx
		}
		start = idx + len(keyword)
	}
	return -1
}

func indexKeywordOutsideStrings(s, keyword string, start int) int {
	for start < len(s) {
		idx := indexOutsideStrings(s, keyword, start, true)
		if idx == -1 {
			return -1
		}
		beforeOK := idx == 0 || !isKQLIdentifierByte(s[idx-1])
		after := idx + len(keyword)
		afterOK := after >= len(s) || !isKQLIdentifierByte(s[after])
		if beforeOK && afterOK {
			return idx
		}
		start = idx + len(keyword)
	}
	return -1
}

func indexOutsideStrings(s, needle string, start int, caseInsensitive bool) int {
	if needle == "" {
		return start
	}
	if start < 0 {
		start = 0
	}
	if len(needle) > len(s) || start > len(s)-len(needle) {
		return -1
	}

	var quote byte
	verbatim := false
	for i := start; i <= len(s)-len(needle); i++ {
		ch := s[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(s) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'') {
			quote = s[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		candidate := s[i : i+len(needle)]
		if (!caseInsensitive && candidate == needle) || (caseInsensitive && strings.EqualFold(candidate, needle)) {
			return i
		}
	}
	return -1
}

func indexByteOutsideStrings(s string, needle byte, start int) int {
	return indexOutsideStrings(s, string(needle), start, false)
}

// SubqueryPlaceholder is retained for legacy normalization/debug compatibility.
// Public parse and semantic results preserve inline tabular membership as an
// opaque ScalarPredicate and do not emit this value as a condition.
const SubqueryPlaceholder = "SubqueryResult"

func normalizeInSubqueries(query string) string {
	return normalizeInSubqueriesWithPlaceholder(query, SubqueryPlaceholder)
}

func normalizeInSubqueriesWithPlaceholder(query, placeholder string, budgets ...*parseBudget) string {
	return normalizeInSubqueriesWithPlaceholderTracked(query, placeholder, suppliedBudget(budgets), nil)
}

func normalizeInSubqueriesWithPlaceholderTracked(query, placeholder string, budget *parseBudget, recorder *kqlSourceRecorder) string {
	budget.step()
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	var quote byte
	verbatim := false

	for i := 0; i < len(query); i++ {
		budget.step()
		ch := query[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(query) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}

		if ch == '@' && i+1 < len(query) && (query[i+1] == '"' || query[i+1] == '\'') {
			quote = query[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}

		if ch != '(' || !precededByInOperator(query, i) {
			continue
		}

		close := findMatchingParen(query, i)
		if close <= i {
			continue
		}

		if !containsPipeOutsideStrings(query[i+1 : close]) {
			i = close
			continue
		}

		b.WriteString(query[lastCopied : i+1])
		// A synthetic literal distinguishes this legacy unresolved marker
		// from a genuine reference to a column named SubqueryResult.
		replacement := strconv.Quote(placeholder)
		b.WriteString(replacement)
		if recorder != nil {
			recorder.Replace(i+1, close, replacement, "normalizeInSubqueriesWithPlaceholder")
		}
		lastCopied = close
		changed = true
		i = close
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

func precededByInOperator(query string, openParen int) bool {
	i := openParen - 1
	for i >= 0 && (query[i] == ' ' || query[i] == '\t' || query[i] == '\r' || query[i] == '\n') {
		i--
	}
	end := i + 1
	for i >= 0 && (isIdentChar(query[i]) || query[i] == '!') {
		i--
	}
	token := strings.ToLower(query[i+1 : end])
	if token != "in" && token != "!in" {
		return false
	}
	return i < 0 || !isIdentChar(query[i])
}

func containsPipeOutsideStrings(s string) bool {
	var quote byte
	verbatim := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(s) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'') {
			quote = s[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '|' {
			return true
		}
	}
	return false
}

func normalizeStringOperatorAliases(query string, recorders ...*kqlSourceRecorder) string {
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	var quote byte
	verbatim := false
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}

	for i := 0; i < len(query); i++ {
		ch := query[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(query) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}

		if ch == '@' && i+1 < len(query) && (query[i+1] == '"' || query[i+1] == '\'') {
			quote = query[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}

		if alias, ok := legacyNegatedContains(query, i); ok {
			if recorder != nil {
				recorder.replace(i, i+len(alias.token), alias.replacement, "")
			}
			b.WriteString(query[lastCopied:i])
			b.WriteString(alias.replacement)
			i += len(alias.token) - 1
			lastCopied = i + 1
			changed = true
			continue
		}
		if hasOperatorTokenAt(query, i, "!containscs") {
			if recorder != nil {
				recorder.replace(i, i+len("!containscs"), "!contains_cs", "")
			}
			b.WriteString(query[lastCopied:i])
			b.WriteString("!contains_cs")
			i += len("!containscs") - 1
			lastCopied = i + 1
			changed = true
			continue
		}
		if hasOperatorTokenAt(query, i, "containscs") {
			if recorder != nil {
				recorder.replace(i, i+len("containscs"), "contains_cs", "")
			}
			b.WriteString(query[lastCopied:i])
			b.WriteString("contains_cs")
			i += len("containscs") - 1
			lastCopied = i + 1
			changed = true
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	text := b.String()
	if recorder != nil && len(recorder.Edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("string operator alias edit mismatch")
		}
	}
	return text
}

// legacyNegatedContains matches notcontains and notcontainscs, the legacy
// spellings of !contains and !contains_cs, at query[i].
func legacyNegatedContains(query string, i int) (struct{ token, replacement string }, bool) {
	for _, alias := range []struct{ token, replacement string }{
		{"notcontainscs", "!contains_cs"},
		{"notcontains", "!contains"},
	} {
		if hasOperatorTokenAt(query, i, alias.token) {
			return alias, true
		}
	}
	return struct{ token, replacement string }{}, false
}

func hasOperatorTokenAt(query string, idx int, token string) bool {
	if idx+len(token) > len(query) {
		return false
	}
	if strings.ToLower(query[idx:idx+len(token)]) != token {
		return false
	}
	if idx > 0 && isIdentChar(query[idx-1]) {
		return false
	}
	after := idx + len(token)
	return after == len(query) || !isIdentChar(query[after])
}

type unionParameterSpan struct{ start, end int }

func unionScanStep(recorder *kqlSourceRecorder) {
	if recorder != nil {
		recorder.Budget.step()
	}
}

func unionScanStepChunked(recorder *kqlSourceRecorder, offset int) {
	if offset&63 == 0 {
		unionScanStep(recorder)
	}
}

func hasUnionKeywordCandidate(input string, recorder *kqlSourceRecorder) bool {
	for at := 0; at+5 <= len(input); at++ {
		unionScanStepChunked(recorder, at)
		if input[at] != 'u' && input[at] != 'U' {
			continue
		}
		if strings.EqualFold(input[at:at+5], "union") {
			return true
		}
	}
	return false
}

func skipUnionTrivia(input string, protected []bool, at int, recorder *kqlSourceRecorder) int {
	for at < len(input) {
		unionScanStep(recorder)
		if input[at] == ' ' || input[at] == '\t' || input[at] == '\r' || input[at] == '\n' {
			at++
			continue
		}
		if at+1 < len(input) && input[at] == '/' && (input[at+1] == '/' || input[at+1] == '*') {
			if input[at+1] == '/' {
				at += 2
				for at < len(input) && input[at] != '\r' && input[at] != '\n' {
					unionScanStep(recorder)
					at++
				}
				continue
			}
			at += 2
			for at+1 < len(input) && (input[at] != '*' || input[at+1] != '/') {
				unionScanStep(recorder)
				at++
			}
			if at+1 < len(input) {
				at += 2
			}
			continue
		}
		// A protected non-comment byte belongs to a string literal, not trivia.
		if protected[at] {
			return at
		}
		break
	}
	return at
}

func unionWordEnd(view string, at int) int {
	for at < len(view) && (isIdentChar(view[at]) || view[at] == '-') {
		at++
	}
	return at
}

func unionBracketedNameEnd(input string, at int, recorder *kqlSourceRecorder) (int, bool) {
	if at >= len(input) || input[at] != '[' || at+1 >= len(input) || !isStringLiteralStart(input, at+1) {
		return at, false
	}
	unionScanStep(recorder)
	literalEnd := unionStringLiteralEnd(input, at+1, recorder)
	if literalEnd <= at+2 || literalEnd >= len(input) || input[literalEnd] != ']' {
		return at, false
	}
	unionScanStep(recorder)
	return literalEnd + 1, true
}

func unionStringLiteralEnd(input string, start int, recorder *kqlSourceRecorder) int {
	if start < 0 || start >= len(input) {
		return -1
	}
	for _, delimiter := range []string{"```", `"""`} {
		if strings.HasPrefix(input[start:], delimiter) {
			for at := start + len(delimiter); at+len(delimiter) <= len(input); at++ {
				unionScanStepChunked(recorder, at)
				if strings.HasPrefix(input[at:], delimiter) {
					return at + len(delimiter)
				}
			}
			return -1
		}
	}
	verbatim := input[start] == '@'
	at := start
	if verbatim {
		at++
	}
	quote := input[at]
	for at++; at < len(input); at++ {
		unionScanStepChunked(recorder, at)
		switch {
		case verbatim && input[at] == quote && at+1 < len(input) && input[at+1] == quote:
			at++
		case !verbatim && input[at] == '\\':
			at++
		case input[at] == quote:
			return at + 1
		}
	}
	return -1
}

func isUnionBracketedName(value string, recorder *kqlSourceRecorder) bool {
	end, ok := unionBracketedNameEnd(value, 0, recorder)
	return ok && end == len(value)
}

func unionParameterValue(input, view string, protected []bool, at int, recorder *kqlSourceRecorder) (int, bool) {
	at = skipUnionTrivia(input, protected, at, recorder)
	if at >= len(input) || view[at] != '=' {
		return at, false
	}
	at++
	// Kusto parses option values after lexical trivia, regardless of whether
	// whitespace appears before or after '='. An absent value still fails when
	// the next token is a separator or when the candidate value runs directly
	// into the comma-delimited source list (checked by the caller).
	at = skipUnionTrivia(input, protected, at, recorder)
	if at >= len(input) || protected[at] || isUnionHeaderSeparator(input[at]) {
		return at, false
	}
	if input[at] == '[' {
		return unionBracketedNameEnd(input, at, recorder)
	}
	start := at
	for at < len(input) && !protected[at] && !isUnionHeaderSeparator(input[at]) {
		unionScanStep(recorder)
		at++
	}
	if at == start {
		return at, false
	}
	return at, true
}

func isUnionHeaderSeparator(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == '(' || c == ')' || c == '|'
}

// scanUnionParameterSpans recognizes option assignments only in an actual
// union header. Every byte scan charges the shared parse budget when present.
func scanUnionParameterSpans(input string, recorder *kqlSourceRecorder) []unionParameterSpan {
	if !hasUnionKeywordCandidate(input, recorder) {
		return nil
	}
	budget := (*parseBudget)(nil)
	if recorder != nil {
		budget = recorder.Budget
	}
	protected := protectedKQLBytes(input, budget)
	view := []byte(input)
	for i := range view {
		unionScanStepChunked(recorder, i)
		if protected[i] {
			view[i] = 0
		} else if 'A' <= view[i] && view[i] <= 'Z' {
			view[i] += 'a' - 'A'
		}
	}
	lower := string(view)
	var spans []unionParameterSpan
	previous := byte(0)
	for at := 0; at < len(input); {
		unionScanStepChunked(recorder, at)
		if at+1 < len(input) && input[at] == '/' && (input[at+1] == '/' || input[at+1] == '*') {
			at = skipUnionTrivia(input, protected, at, recorder)
			continue
		}
		if isStringLiteralStart(input, at) {
			end := stringLiteralEnd(input, at)
			if end <= at {
				at++
			} else {
				previous = '\''
				at = end
			}
			continue
		}
		if protected[at] || input[at] == ' ' || input[at] == '\t' || input[at] == '\r' || input[at] == '\n' {
			at++
			continue
		}
		if lower[at] == 'u' && strings.HasPrefix(lower[at:], "union") &&
			(at == 0 || !isIdentChar(lower[at-1])) &&
			(at+5 == len(lower) || !isIdentChar(lower[at+5])) &&
			(previous == 0 || previous == '|' || previous == '(' || previous == ';') {
			cursor := at + 5
			for {
				cursor = skipUnionTrivia(input, protected, cursor, recorder)
				if cursor >= len(input) || protected[cursor] || !isIdentChar(lower[cursor]) {
					break
				}
				wordStart := cursor
				wordEnd := unionWordEnd(lower, cursor)
				word := lower[wordStart:wordEnd]
				if word != "isfuzzy" && word != "withsource" && word != "with_source" && word != "kind" {
					break
				}
				assignmentAt := skipUnionTrivia(input, protected, wordEnd, recorder)
				if assignmentAt >= len(input) || view[assignmentAt] != '=' {
					// These option-shaped words are also valid table identifiers.
					// Only consume them as metadata when an assignment operator follows.
					break
				}
				valueEnd, valid := unionParameterValue(input, lower, protected, wordEnd, recorder)
				if !valid {
					// A malformed option makes the header opaque; do not turn it
					// into a different query by stripping earlier options.
					spans = append(spans, unionParameterSpan{-1, -1})
					break
				}
				equalsAt := skipUnionTrivia(input, protected, wordEnd, recorder)
				valueStart := skipUnionTrivia(input, protected, equalsAt+1, recorder)
				value := lower[valueStart:valueEnd]
				if word == "isfuzzy" {
					if value != "true" && value != "false" {
						spans = append(spans, unionParameterSpan{-1, -1})
						break
					}
				} else if word == "withsource" && isUnionBracketedName(input[valueStart:valueEnd], recorder) {
					// Bracketed Kusto names may include spaces and escaped quotes.
				} else if !isSimpleIdentifier(value) || strings.Contains(value, ".") {
					spans = append(spans, unionParameterSpan{-1, -1})
					break
				}
				end := valueEnd
				next := skipUnionTrivia(input, protected, end, recorder)
				if next < len(input) && input[next] == ',' {
					// Kusto union options form a whitespace-separated list; the
					// comma belongs to the source list and cannot separate options.
					spans = append(spans, unionParameterSpan{-1, -1})
					break
				}
				if previousByte := at; previousByte < wordStart && input[previousByte:wordStart] != "" {
					// Keep comments and their authored spacing, but remove the
					// ordinary whitespace immediately before the option.
					start := wordStart
					for start > previousByte+5 && (input[start-1] == ' ' || input[start-1] == '\t' || input[start-1] == '\r' || input[start-1] == '\n') {
						start--
					}
					spans = append(spans, unionParameterSpan{start, end})
				}
				cursor = end
			}
		}
		if input[at] == ';' || input[at] == '|' || input[at] == '(' {
			previous = input[at]
		} else if input[at] != ' ' && input[at] != '\t' && input[at] != '\r' && input[at] != '\n' {
			previous = input[at]
		}
		at++
	}
	return spans
}

func removeUnionParameterSpans(input string, spans []unionParameterSpan, recorder *kqlSourceRecorder) string {
	if len(spans) == 0 {
		return input
	}
	for _, span := range spans {
		if span.start < 0 || span.end < span.start {
			return input
		}
	}
	var out strings.Builder
	out.Grow(len(input))
	last := 0
	for _, span := range spans {
		if span.start < last || span.end < span.start {
			continue
		}
		out.WriteString(input[last:span.start])
		if recorder != nil {
			recorder.Replace(span.start, span.end, "", "normalizeUnionParameters")
		}
		last = span.end
	}
	out.WriteString(input[last:])
	return finishKQLRecorded(input, out.String(), recorder)
}

func removeUnionParameters(input string, recorder *kqlSourceRecorder) string {
	return removeUnionParameterSpans(input, scanUnionParameterSpans(input, recorder), recorder)
}

func hasMalformedUnionParameters(spans []unionParameterSpan) bool {
	for _, span := range spans {
		if span.start < 0 || span.end < span.start {
			return true
		}
	}
	return false
}

// normalizeUnionParameters removes union parameters like isfuzzy=true, withsource=...
// Also handles queries that start with (union ...) by stripping outer parens
func normalizeUnionParameters(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	result := query

	// Handle outer parens around union: (union ...) | ... -> union ... | ...
	// or: (union ...) -> union ...
	// Also handles: (union ...) // comment -> union ... // comment
	trimmed := strings.TrimSpace(result)
	if strings.HasPrefix(strings.ToLower(trimmed), "(union") && (len(trimmed) == len("(union") || !isIdentChar(trimmed[len("(union")])) {
		// Find the matching closing paren
		depth := 0
		for i := 0; i < len(trimmed); i++ {
			if trimmed[i] == '(' {
				depth++
			} else if trimmed[i] == ')' {
				depth--
				if depth == 0 {
					// Check what comes after the closing paren
					afterClose := strings.TrimSpace(trimmed[i+1:])
					if len(afterClose) == 0 {
						// Entire query wrapped in parens: (union ...) -> union ...
						result = trimmed[1:i]
						if recorder != nil {
							leading := len(query) - len(strings.TrimLeft(query, " \t\r\n"))
							recorder.Replace(0, leading+1, "", "")
							recorder.Replace(leading+i, len(query), "", "")
							finishKQLRecorded(query, result, recorder)
							recorder.Edits = nil
						}
					} else if strings.HasPrefix(afterClose, "|") || strings.HasPrefix(afterClose, "//") {
						// Pattern: (union ...) | more... -> union ... | more...
						// or: (union ...) // comment... -> union ... // comment...
						result = trimmed[1:i] + " " + afterClose
						if recorder != nil {
							leading := len(query) - len(strings.TrimLeft(query, " \t\r\n"))
							afterSpace := len(trimmed[i+1:]) - len(strings.TrimLeft(trimmed[i+1:], " \t\r\n"))
							recorder.Replace(0, leading+1, "", "")
							recorder.Replace(leading+i, leading+i+1+afterSpace, " ", "")
							keptEnd := leading + i + 1 + afterSpace + len(afterClose)
							if keptEnd < len(query) {
								recorder.Replace(keptEnd, len(query), "", "")
							}
							finishKQLRecorded(query, result, recorder)
							recorder.Edits = nil
						}
					}
					// Otherwise don't modify (complex nesting)
					break
				}
			}
		}
	}

	result = removeUnionParameters(result, recorder)

	// Replace wildcard * in union with dummy table name
	// "union *" -> "union AllTables"
	// This handles patterns like: union *, union withsource=T *
	result = replaceUnionWildcard(result, recorder)

	// Strip * suffixes from table name patterns like Device*, Table_*
	// "union Device*" -> "union Device"
	result = stripTableWildcards(result, recorder)

	return result
}

// normalizeJoinUnion handles union inside join parentheses
// join (union T1, T2) -> join (DummyTable | union T1, T2)
// The grammar requires a tabularSource before union
func normalizeJoinUnion(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query) + 64)
	lastCopied := 0
	changed := false
	searchFrom := 0

	// Find all join operators
	for {
		joinRel := strings.Index(lowerQuery[searchFrom:], "join")
		if joinRel == -1 {
			break
		}
		joinIdx := searchFrom + joinRel
		searchFrom = joinIdx + 4

		// Skip to find the opening paren after join and optional kind=... hint=...
		i := joinIdx + 4 // after "join"
		for i < len(query) && (query[i] == ' ' || query[i] == '\t' || query[i] == '\n' || query[i] == '\r') {
			i++
		}

		// Skip kind=... and hint=... clauses
		for i < len(query) {
			// Check for kind=
			if i+5 < len(query) && lowerQuery[i:i+5] == "kind=" {
				i += 5
				// Skip the kind value
				for i < len(query) && query[i] != ' ' && query[i] != '\t' && query[i] != '\n' && query[i] != '(' {
					i++
				}
				// Skip whitespace
				for i < len(query) && (query[i] == ' ' || query[i] == '\t' || query[i] == '\n' || query[i] == '\r') {
					i++
				}
				continue
			}
			// Check for hint.xxx=
			if i+5 < len(query) && lowerQuery[i:i+5] == "hint." {
				// Skip hint.xxx=value
				for i < len(query) && query[i] != ' ' && query[i] != '\t' && query[i] != '\n' && query[i] != '(' {
					i++
				}
				// Skip whitespace
				for i < len(query) && (query[i] == ' ' || query[i] == '\t' || query[i] == '\n' || query[i] == '\r') {
					i++
				}
				continue
			}
			break
		}

		// Now we should be at the opening paren
		if i >= len(query) || query[i] != '(' {
			continue
		}
		parenStart := i

		// Check if content after ( starts with union (skip whitespace)
		j := i + 1
		for j < len(query) && (query[j] == ' ' || query[j] == '\t' || query[j] == '\n' || query[j] == '\r') {
			j++
		}

		// Handle double parens: ((union ...)) - find the innermost paren before union
		innerParenStart := -1
		for j < len(query) && query[j] == '(' {
			innerParenStart = j
			j++ // skip inner paren
			for j < len(query) && (query[j] == ' ' || query[j] == '\t' || query[j] == '\n' || query[j] == '\r') {
				j++
			}
		}

		if j+5 < len(query) && lowerQuery[j:j+5] == "union" {
			// Check it's a word boundary
			if j+5 < len(query) && !isIdentChar(query[j+5]) {
				// Insert DummyTable | after the innermost opening paren (or the main one if no inner)
				insertPoint := parenStart + 1
				if innerParenStart != -1 {
					insertPoint = innerParenStart + 1
				}
				b.WriteString(query[lastCopied:insertPoint])
				b.WriteString("DummyTable | ")
				recordKQLInsertion(recorder, insertPoint, "DummyTable | ", "normalizeJoinUnion")
				lastCopied = insertPoint
				searchFrom = j + 5 // skip past "union"
				changed = true
			}
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// isAsOperatorHint checks the syntax view, whose comments/literals are zeroed.
func isAsOperatorHint(view string, at int) bool {
	skip := func(i int) int {
		for i >= 0 && (view[i] == 0 || view[i] == ' ' || view[i] == '\t' || view[i] == '\r' || view[i] == '\n' || view[i] == '\f') {
			i--
		}
		return i
	}
	end := skip(at - 1)
	if end < 1 || view[end-1:end+1] != "as" {
		return false
	}
	before := skip(end - 2)
	return before >= 0 && view[before] == '|'
}

// stripJoinHints removes hint.xxx=value patterns from join statements
// Common hints: hint.strategy=broadcast, hint.shufflekey=x, hint.remote=auto
func stripJoinHints(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	var hintBudget *parseBudget
	if recorder != nil {
		hintBudget = recorder.Budget
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		hintIdx := strings.Index(lowerQuery[searchFrom:], "hint.")
		if hintIdx == -1 {
			break
		}
		hintIdx += searchFrom
		// The as operator owns its materialization parameter structurally.
		// Leave it intact, including malformed values, for grammar validation.
		if isAsOperatorHint(lowerQuery, hintIdx) {
			searchFrom = hintIdx + len("hint.")
			continue
		}
		if hintIdx > 0 && (isIdentChar(query[hintIdx-1]) || query[hintIdx-1] == '.') {
			searchFrom = hintIdx + len("hint.")
			continue
		}

		if end, ok := materializedBoolHintEnd(query, hintIdx, len(query), hintBudget); ok {
			trailing := end
			for trailing < len(query) && (query[trailing] == ' ' || query[trailing] == '\t') {
				trailing++
			}
			b.WriteString(query[lastCopied:hintIdx])
			if recorder != nil {
				recorder.Replace(hintIdx, trailing, "", "stripJoinHints")
			}
			lastCopied, searchFrom, changed = trailing, trailing, true
			continue
		}

		// A hint has an option name immediately after "hint." and an assignment
		// operator. Do not search ahead for an equals sign: it may belong to a
		// later predicate such as `where hint.foo == 1`.
		eqIdx := hintIdx + len("hint.")
		optionStart := eqIdx
		for eqIdx < len(query) && isIdentChar(query[eqIdx]) {
			eqIdx++
		}
		optionEnd := eqIdx
		for eqIdx < len(query) && (query[eqIdx] == ' ' || query[eqIdx] == '\t') {
			eqIdx++
		}
		if optionEnd == optionStart || eqIdx >= len(query) || query[eqIdx] != '=' ||
			(eqIdx+1 < len(query) && query[eqIdx+1] == '=') {
			searchFrom = optionStart
			continue
		}

		// Find end of value - can be simple identifier or a function call with parens
		endIdx := eqIdx + 1
		// Skip whitespace after =
		for endIdx < len(query) && (query[endIdx] == ' ' || query[endIdx] == '\t') {
			endIdx++
		}

		// Check if value is a parenthesized expression
		if endIdx < len(query) && query[endIdx] == '(' {
			// Find matching close paren
			depth := 1
			endIdx++
			for endIdx < len(query) && depth > 0 {
				switch query[endIdx] {
				case '(':
					depth++
				case ')':
					depth--
				}
				endIdx++
			}
		} else {
			// Simple value - read until whitespace, comma, or open paren
			for endIdx < len(query) && query[endIdx] != ' ' && query[endIdx] != '\t' && query[endIdx] != '\n' && query[endIdx] != '(' && query[endIdx] != ')' && query[endIdx] != ',' {
				endIdx++
			}
		}

		// Remove the hint and any trailing whitespace
		trailing := endIdx
		for trailing < len(query) && (query[trailing] == ' ' || query[trailing] == '\t') {
			trailing++
		}

		b.WriteString(query[lastCopied:hintIdx])
		if recorder != nil {
			recorder.Replace(hintIdx, trailing, "", "stripJoinHints")
		}
		lastCopied = trailing
		searchFrom = trailing
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// replaceUnionWildcard replaces the * wildcard in union statements with a dummy table
func replaceUnionWildcard(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	// Look for patterns like "union *" or "union  *" (with extra spaces)
	// Also handles after parameter stripping: "union *" from "union withsource=T *"

	// Find all occurrences of standalone * that represent table wildcards
	// Can appear as: "union *", "union Table, *", etc.
	// Single-pass: scan forward, collect replacement positions, then build output
	var b strings.Builder
	b.Grow(len(query) + 64)
	lastCopied := 0
	changed := false
	code := kqlSyntaxView(query, recorders...)

	for i := 0; i < len(query); i++ {
		if code[i] == '*' {
			// Check if this is a standalone * (not part of *= or ** or inside a string)
			// It should be preceded by whitespace/comma and followed by whitespace/|/comment/end
			prevOk := i == 0 || query[i-1] == ' ' || query[i-1] == '\t' || query[i-1] == '\n' || query[i-1] == ','
			afterIdx := i + 1
			afterOk := afterIdx >= len(query) ||
				query[afterIdx] == ' ' || query[afterIdx] == '\t' || query[afterIdx] == '\n' || query[afterIdx] == '\r' ||
				query[afterIdx] == '|' || query[afterIdx] == ',' ||
				(afterIdx+1 < len(query) && query[afterIdx] == '/' && query[afterIdx+1] == '/')

			// Also reject if followed by a digit (multiplication like * 1.0)
			if afterOk && afterIdx < len(query) && isDigit(query[afterIdx]) {
				afterOk = false
			}
			// Reject if preceded by a digit (like 7 * something)
			if prevOk && i > 0 && isDigit(query[i-1]) {
				prevOk = false
			}

			if prevOk && afterOk {
				// Verify it's in a union context - look backwards for "union" keyword
				// without any closing parens or arithmetic operators between
				inUnionContext := false
				beforeStar := query[:i]
				lowerBefore := strings.ToLower(beforeStar)

				// Find the last occurrence of "union"
				lastUnionIdx := strings.LastIndex(lowerBefore, "union")
				if lastUnionIdx != -1 {
					// Check what's between "union" and the star
					// Should only be: whitespace, table names, commas, maybe some params
					// Should NOT have: closing parens without matching opens (arithmetic context)
					// Should NOT have: pipe operator | (which ends the union context)
					between := beforeStar[lastUnionIdx+5:]
					depth := 0
					validContext := true
					for _, ch := range between {
						if ch == '(' {
							depth++
						} else if ch == ')' {
							depth--
							if depth < 0 {
								// More closing parens than opening - we're in a different context
								validContext = false
								break
							}
						} else if ch == '|' && depth == 0 {
							// Pipe at depth 0 means we've left the union context
							validContext = false
							break
						}
					}
					// Also check we're not in a deep nesting
					if validContext && depth == 0 {
						inUnionContext = true
					}
				}

				if inUnionContext {
					b.WriteString(query[lastCopied:i])
					b.WriteString("AllTables")
					if recorder != nil {
						recorder.Replace(i, i+1, "AllTables", "normalizeUnionParameters")
					}
					lastCopied = i + 1
					changed = true
				}
			}
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := finishKQLRecorded(query, b.String(), recorder)
	if recorder != nil {
		recorder.Edits = nil
	}
	return result
}

// stripTableWildcards removes * from table name patterns like Device*, *_CL, Table_*
// These are valid KQL but the grammar doesn't support them
func stripTableWildcards(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	// Look for patterns like "union TableName*", "union *_CL", or "union TableName*, OtherTable"
	// The * is attached to an identifier (no space on one side)
	// Single-pass: scan forward and skip * characters that are table wildcards
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	code := kqlSyntaxView(query, recorders...)

	for i := 0; i < len(query); i++ {
		if code[i] == '*' {
			// Projection selectors are native wildcard syntax, not union table
			// patterns. Preserve their authored occurrence for typed validation.
			if recorder != nil && recorder.Source.Text == query && projectionSelectorOwnsOffset(recorder.Source, i, recorder.Budget) {
				continue
			}
			shouldRemove := false

			// Case 1: Suffix wildcard (Device*)
			// Check if preceded by an identifier character (letter, digit, underscore)
			if i > 0 && isIdentChar(query[i-1]) {
				// Check if followed by whitespace, comma, pipe, end, or closing paren
				afterOk := i+1 >= len(query) ||
					query[i+1] == ' ' || query[i+1] == '\t' || query[i+1] == '\n' ||
					query[i+1] == ',' || query[i+1] == '|' || query[i+1] == ')'
				if afterOk {
					shouldRemove = true
				}
			}

			// Case 2: Prefix wildcard (*_CL)
			// Check if followed by an identifier character
			if !shouldRemove && i+1 < len(query) && (isIdentChar(query[i+1]) || query[i+1] == '_') {
				// Check if preceded by whitespace, comma, or start
				prevOk := i == 0 ||
					query[i-1] == ' ' || query[i-1] == '\t' || query[i-1] == '\n' ||
					query[i-1] == ','
				if prevOk {
					shouldRemove = true
				}
			}

			if shouldRemove {
				b.WriteString(query[lastCopied:i])
				if recorder != nil {
					recorder.Replace(i, i+1, "", "normalizeUnionParameters")
				}
				lastCopied = i + 1
				changed = true
			}
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := finishKQLRecorded(query, b.String(), recorder)
	if recorder != nil {
		recorder.Edits = nil
	}
	return result
}

// stripNamedFunctionParams removes named parameter assignments from function calls
// that appear at the start of a query (user-defined function calls)
// Example: parser(pack=true) -> parser or parser (pack=pack) -> parser
func stripNamedFunctionParams(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	trimmed := strings.TrimSpace(query)
	if len(trimmed) == 0 {
		return query
	}

	// Check if query starts with an identifier followed by optional space and (
	// Pattern: identifier(... or identifier (...)
	i := 0
	for i < len(trimmed) && (isIdentChar(trimmed[i]) || trimmed[i] == '_') {
		i++
	}
	if i == 0 {
		return query // doesn't start with identifier
	}

	// Skip optional whitespace
	j := i
	for j < len(trimmed) && (trimmed[j] == ' ' || trimmed[j] == '\t') {
		j++
	}

	// Check for (
	if j >= len(trimmed) || trimmed[j] != '(' {
		return query // no opening paren
	}

	// Find matching close paren
	parenDepth := 1
	k := j + 1
	inString := false
	stringChar := byte(0)
	hasNamedParam := false

	for k < len(trimmed) && parenDepth > 0 {
		c := trimmed[k]
		if !inString {
			if c == '"' || c == '\'' {
				inString = true
				stringChar = c
			} else if c == '(' {
				parenDepth++
			} else if c == ')' {
				parenDepth--
			} else if c == '=' && parenDepth == 1 {
				// Check if this is a named param (not ==)
				if k+1 < len(trimmed) && trimmed[k+1] != '=' && (k == 0 || trimmed[k-1] != '=' && trimmed[k-1] != '!' && trimmed[k-1] != '<' && trimmed[k-1] != '>') {
					hasNamedParam = true
				}
			}
		} else {
			if c == stringChar && (k == 0 || trimmed[k-1] != '\\') {
				inString = false
			}
		}
		k++
	}

	if parenDepth != 0 {
		return query // unbalanced parens
	}

	if !hasNamedParam {
		return query // no named params, leave as is
	}

	// Remove the parameter list entirely
	// identifier(named=params) | rest -> identifier | rest
	parenEnd := k
	afterParen := strings.TrimSpace(trimmed[parenEnd:])

	// Reconstruct: keep identifier, drop params, keep rest
	result := trimmed[:i] + " " + afterParen
	result = strings.TrimSpace(result)
	if recorder != nil {
		leading := len(query) - len(strings.TrimLeft(query, " \t\r\n"))
		trailing := leading + len(trimmed)
		if leading > 0 {
			recorder.Replace(0, leading, "", "stripNamedFunctionParams")
		}
		after := trimmed[parenEnd:]
		space := len(after) - len(strings.TrimLeft(after, " \t\r\n"))
		separator := ""
		if afterParen != "" {
			separator = " "
		}
		recorder.Replace(leading+i, leading+parenEnd+space, separator, "stripNamedFunctionParams")
		if trailing < len(query) {
			recorder.Replace(trailing, len(query), "", "stripNamedFunctionParams")
		}
	}
	return finishKQLRecorded(query, result, recorder)
}

// normalizeMakeSeries handles make-series syntax variants:
// 1. "in range(start, end, step)" -> "from start to end step step"
// 2. Missing step -> add "step 1h"
func normalizeMakeSeries(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query) + 64)
	lastCopied := 0
	changed := false
	searchFrom := 0

	// Find make-series occurrences
	for {
		pos := strings.Index(lowerQuery[searchFrom:], "make-series")
		if pos == -1 {
			break
		}
		pos += searchFrom

		// Find the end of this make-series clause (next | or end of string)
		endPos := pos
		inString := false
		stringChar := byte(0)
		parenDepth := 0
		for endPos < len(query) {
			c := query[endPos]
			if !inString {
				if c == '"' || c == '\'' {
					inString = true
					stringChar = c
				} else if c == '(' {
					parenDepth++
				} else if c == ')' {
					parenDepth--
				} else if c == '|' && parenDepth == 0 {
					break
				}
			} else {
				if c == stringChar && (endPos == 0 || query[endPos-1] != '\\') {
					inString = false
				}
			}
			endPos++
		}

		makeSeriesClause := query[pos:endPos]
		lowerClause := strings.ToLower(makeSeriesClause)

		// Handle "in range(start, end, step)" pattern
		if strings.Contains(lowerClause, " in range(") {
			rangeIdx := strings.Index(lowerClause, " in range(")
			if rangeIdx != -1 {
				// Find the range(...) parameters
				actualRangeStart := pos + rangeIdx + 10 // after " in range("
				// Find matching close paren
				rpDepth := 1
				rangeEnd := actualRangeStart
				for rangeEnd < endPos && rpDepth > 0 {
					switch query[rangeEnd] {
					case '(':
						rpDepth++
					case ')':
						rpDepth--
					}
					rangeEnd++
				}
				if rpDepth == 0 {
					// Extract the parameters
					params := query[actualRangeStart : rangeEnd-1]
					// Split by comma (simple split - may need refinement for nested expressions)
					parts := splitByTopLevelComma(params)
					if len(parts) == 3 {
						// in range(start, end, step) -> from start to end step step
						b.WriteString(query[lastCopied : pos+rangeIdx])
						b.WriteString(" from ")
						b.WriteString(strings.TrimSpace(parts[0]))
						b.WriteString(" to ")
						b.WriteString(strings.TrimSpace(parts[1]))
						b.WriteString(" step ")
						b.WriteString(strings.TrimSpace(parts[2]))
						if recorder != nil {
							replacement := " from " + strings.TrimSpace(parts[0]) + " to " + strings.TrimSpace(parts[1]) + " step " + strings.TrimSpace(parts[2])
							recorder.Replace(pos+rangeIdx, rangeEnd, replacement, "normalizeMakeSeries")
						}
						lastCopied = rangeEnd
						changed = true
					}
				}
			}
		} else if !strings.Contains(lowerClause, " step ") && !strings.Contains(lowerClause, "\nstep ") && !strings.Contains(lowerClause, "\tstep ") {
			// No step clause found, add default step
			// Find position after "on expression" to insert step
			// Simple approach: find where to insert before | or end
			insertPos := endPos
			// Check if there's a "by" clause - insert step before it
			byIdx := strings.LastIndex(lowerClause, " by ")
			if byIdx != -1 {
				insertPos = pos + byIdx
			}
			b.WriteString(query[lastCopied:insertPos])
			b.WriteString(" step 1h")
			recordKQLInsertion(recorder, insertPos, " step 1h", "normalizeMakeSeries")
			lastCopied = insertPos
			changed = true
		}

		searchFrom = pos + 11 // move past "make-series"
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// splitByTopLevelComma splits a string by commas that are not inside parentheses
func splitByTopLevelComma(s string) []string {
	var parts []string
	var current strings.Builder
	parenDepth := 0

	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' {
			parenDepth++
		} else if c == ')' {
			parenDepth--
		} else if c == ',' && parenDepth == 0 {
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteByte(c)
	}
	parts = append(parts, current.String())
	return parts
}

// stripUnionFunctionParams removes function call parameters from union statements
// The grammar doesn't support: union Func('a'), Func2('b')
// Converts to: union Func, Func2
func stripUnionFunctionParams(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	// Most queries have no union. Preserve the existing inexpensive candidate
	// check before charging the additional structural scan.
	if !strings.Contains(strings.ToLower(query), "union") {
		return query
	}

	budget.reserveWork(len(query))
	syntax := kqlSyntaxView(query, recorders...)
	idx := indexKeywordOutsideStrings(syntax, "union", 0)
	if idx < 0 {
		return query
	}
	afterUnion := idx + len("union")
	if afterUnion >= len(query) || !isKQLSpaceByte(query[afterUnion]) {
		return query
	}

	// Each parenthesized expression has its own union-operand boundary. A
	// pipe in a grouped operand ends that operand's pipeline, not the enclosing
	// union's operand list. Continue scanning siblings after the matching close.
	active := []bool{true}
	var result strings.Builder
	last := 0
	afterEquals := false
	for i := afterUnion; i < len(query); {
		budget.step()
		if end, lexical := skipKQLLexicalRegion(query, i, len(query), budget); lexical {
			i = end
			continue
		}
		c := query[i]
		switch c {
		case '(':
			active = appendTemporary(active, budget, false)
			afterEquals = false
			i++
			continue
		case ')':
			if len(active) > 1 {
				active = active[:len(active)-1]
			} else {
				active[0] = false
			}
			afterEquals = false
			i++
			continue
		case '|', ';':
			active[len(active)-1] = false
			afterEquals = false
			i++
			continue
		case '=':
			afterEquals = true
			i++
			continue
		}
		if !isIdentChar(c) {
			if !isKQLSpaceByte(c) {
				afterEquals = false
			}
			i++
			continue
		}
		start := i
		for i < len(query) && isIdentChar(query[i]) {
			budget.step()
			i++
		}
		ident := strings.ToLower(query[start:i])
		afterIdent := i
		if ident == "union" {
			active[len(active)-1] = true
			afterEquals = false
			continue
		}
		for i < len(query) && (query[i] == ' ' || query[i] == '\t') {
			budget.step()
			i++
		}
		if active[len(active)-1] && !afterEquals && ident != "true" && ident != "false" && i < len(query) && query[i] == '(' {
			close := findKQLMatchingParen(query, i, budget)
			if close >= 0 {
				result.WriteString(query[last:afterIdent])
				if recorder != nil {
					recorder.Replace(afterIdent, close+1, "", "stripUnionFunctionParams")
				}
				last, i = close+1, close+1
				afterEquals = false
				continue
			}
		}
		i = afterIdent
		afterEquals = false
	}
	if last == 0 {
		return query
	}
	result.WriteString(query[last:])
	return finishKQLRecorded(query, result.String(), recorder)
}

// asimEntry holds a pre-computed lowercase ASIM function name and its length.
type asimEntry struct {
	lower string
	len   int
}

// asimByFirstByte groups ASIM function names by their lowercase first byte for
// O(1) lookup at each query position. Within each group entries are sorted
// longest-first so the greedy match is always correct.
var asimByFirstByte [256][]asimEntry

func init() {
	asimFunctions := []string{
		"imAuthentication", "imProcess", "imNetworkSession", "imDns",
		"imWebSession", "imFileEvent", "imProcessCreate", "imProcessTerminate",
		"imRegistry", "imAuditEvent", "imUserManagement",
		"_Im_Authentication", "_Im_Process", "_Im_NetworkSession", "_Im_Dns",
		"_Im_WebSession", "_Im_FileEvent", "_Im_Registry", "_Im_AuditEvent",
		"_Im_ProcessCreate", "_Im_ProcessTerminate", "_Im_UserManagement",
		// Sentinel watchlist and other underscore-prefixed functions
		"_GetWatchlist", "_GetWatchlistAlias",
	}

	for _, fn := range asimFunctions {
		lower := strings.ToLower(fn)
		fb := lower[0]
		asimByFirstByte[fb] = append(asimByFirstByte[fb], asimEntry{lower: lower, len: len(lower)})
	}
	// Sort each bucket longest-first so greedy matching picks the longest name.
	for i := range asimByFirstByte {
		bucket := asimByFirstByte[i]
		if len(bucket) > 1 {
			sort.Slice(bucket, func(a, b int) bool {
				return bucket[a].len > bucket[b].len
			})
		}
	}
}

// replaceASIMFunctions replaces ASIM function calls with dummy table references.
// Handles both simple calls (imAuthentication) and parameterised calls
// (_Im_Dns(param=value)) in a single pass over the query.
func replaceASIMFunctions(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	qLen := len(query)

	var b strings.Builder
	b.Grow(qLen)
	lastCopied := 0
	changed := false

	for i := 0; i < qLen; {
		// Word-boundary check before: the character preceding this position
		// must not be an identifier character.
		if i > 0 && isIdentChar(query[i-1]) {
			i++
			continue
		}

		// Look up candidate ASIM names by the lowercase byte at position i.
		bucket := asimByFirstByte[lowerQuery[i]]
		if len(bucket) == 0 {
			i++
			continue
		}

		matched := false
		for _, entry := range bucket {
			end := i + entry.len
			if end > qLen {
				continue
			}
			if lowerQuery[i:end] != entry.lower {
				continue
			}

			// We have a case-insensitive match.  Decide whether this is a
			// function-call form  func(...)  or a simple (bare) usage.

			// Skip optional whitespace after the function name to look for '('.
			parenPos := end
			for parenPos < qLen && (query[parenPos] == ' ' || query[parenPos] == '\t' || query[parenPos] == '\n') {
				parenPos++
			}

			if parenPos < qLen && query[parenPos] == '(' {
				// ── function-call form: replace func(...) ──
				depth := 1
				closeParen := parenPos + 1
				for closeParen < qLen && depth > 0 {
					switch query[closeParen] {
					case '(':
						depth++
					case ')':
						depth--
					}
					closeParen++
				}
				if depth != 0 {
					// Unbalanced parens — skip this match entirely.
					i = end
					matched = true
					break
				}

				b.WriteString(query[lastCopied:i])
				b.WriteString("ASIMResult")
				if recorder != nil {
					recorder.Replace(i, closeParen, "ASIMResult", "replaceASIMFunctions")
				}
				lastCopied = closeParen
				i = closeParen
				changed = true
				matched = true
				break
			}

			// ── simple (bare) form ──
			// Word-boundary check after: next char must not be an ident char
			// (and must not be '(' which was already handled above).
			if end < qLen && isIdentChar(query[end]) {
				continue // partial match of a longer identifier — try next entry
			}

			b.WriteString(query[lastCopied:i])
			b.WriteString("ASIMResult")
			if recorder != nil {
				recorder.Replace(i, end, "ASIMResult", "replaceASIMFunctions")
			}
			lastCopied = end
			i = end
			changed = true
			matched = true
			break
		}

		if !matched {
			i++
		}
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// replaceDatatableWithData replaces datatable(...) [ data ] with a dummy table reference
// This handles inline data definitions that conflict with the lexer's QUOTED_IDENTIFIER rule
func replaceDatatableWithData(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		idx := strings.Index(lowerQuery[searchFrom:], "datatable")
		if idx == -1 {
			break
		}
		idx += searchFrom

		// Match a complete constructor keyword, never an authored table such
		// as DatatableResult followed by a different constructor later on.
		afterName := idx + len("datatable")
		if (idx > 0 && isIdentChar(query[idx-1])) || (afterName < len(query) && isIdentChar(query[afterName])) {
			searchFrom = afterName
			continue
		}
		var budget *parseBudget
		if recorder != nil {
			budget = recorder.Budget
		}
		openParen, triviaOK := letHeaderTrivia(query, afterName, budget)
		if !triviaOK || openParen == len(query) || query[openParen] != '(' {
			searchFrom = afterName
			continue
		}

		// Find the matching closing paren for the column definition
		depth := 1
		closeParen := openParen + 1
		for closeParen < len(query) && depth > 0 {
			switch query[closeParen] {
			case '(':
				depth++
			case ')':
				depth--
			}
			closeParen++
		}
		if depth != 0 {
			break
		}

		// Now look for the data block: [ ... ]
		// Skip whitespace after closing paren
		dataStart := closeParen
		for dataStart < len(query) && (query[dataStart] == ' ' || query[dataStart] == '\t' || query[dataStart] == '\n' || query[dataStart] == '\r') {
			dataStart++
		}

		// Check if there's a bracket data block
		if dataStart < len(query) && query[dataStart] == '[' {
			// Find the closing bracket
			bracketDepth := 1
			dataEnd := dataStart + 1
			inString := false
			stringChar := byte(0)
			for dataEnd < len(query) && bracketDepth > 0 {
				c := query[dataEnd]
				if !inString {
					switch c {
					case '"', '\'':
						inString = true
						stringChar = c
					case '[':
						bracketDepth++
					case ']':
						bracketDepth--
					}
				} else {
					if c == stringChar && (dataEnd == 0 || query[dataEnd-1] != '\\') {
						inString = false
					}
				}
				dataEnd++
			}

			if bracketDepth == 0 {
				// Replace datatable(...) [ data ] with DatatableResult
				b.WriteString(query[lastCopied:idx])
				b.WriteString("DatatableResult")
				if recorder != nil {
					recorder.Replace(idx, dataEnd, "DatatableResult", "replaceDatatableWithData")
				}
				lastCopied = dataEnd
				searchFrom = dataEnd
				changed = true
				continue
			}
		}

		// No bracket data, just move past this datatable
		break
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// replaceArgFunction replaces arg("...").Table patterns with just Table
// Azure Resource Graph uses arg("subscription-id").Resources for cross-workspace queries
func replaceArgFunction(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		// Find arg( at word boundary
		idx := strings.Index(lowerQuery[searchFrom:], "arg(")
		if idx == -1 {
			break
		}
		idx += searchFrom

		// Check it's at word boundary
		if idx > 0 && isIdentChar(query[idx-1]) {
			// Not a standalone arg(...) call; leave the identifier unchanged.
			searchFrom = idx + len("arg")
			continue
		}

		// Find the closing paren of arg(...)
		openParen := idx + 3 // position of (
		depth := 1
		closeParen := openParen + 1
		for closeParen < len(query) && depth > 0 {
			switch query[closeParen] {
			case '(':
				depth++
			case ')':
				depth--
			case '"':
				// Skip string
				closeParen++
				for closeParen < len(query) && query[closeParen] != '"' {
					if query[closeParen] == '\\' {
						closeParen++
					}
					closeParen++
				}
			}
			closeParen++
		}
		if depth != 0 {
			break
		}

		// Check if followed by .
		if closeParen < len(query) && query[closeParen] == '.' {
			// Remove the entire arg(...). prefix — keep what's after the dot
			b.WriteString(query[lastCopied:idx])
			if recorder != nil {
				recorder.Replace(idx, closeParen+1, "", "replaceArgFunction")
			}
			lastCopied = closeParen + 1
			searchFrom = closeParen + 1
		} else {
			// No dot after, replace with ArgResult
			b.WriteString(query[lastCopied:idx])
			b.WriteString("ArgResult")
			if recorder != nil {
				recorder.Replace(idx, closeParen, "ArgResult", "replaceArgFunction")
			}
			lastCopied = closeParen
			searchFrom = closeParen
		}
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// replaceExternalData replaces externaldata(...) [...] with (...) with a dummy table reference
// Full syntax: externaldata (Column:Type, ...) [ @"url" ] with (option=value)
func replaceExternalData(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		idx := indexKeywordOutsideStrings(query, "externaldata", searchFrom)
		if idx == -1 {
			break
		}

		openParen := idx + len("externaldata")
		for openParen < len(query) && (query[openParen] == ' ' || query[openParen] == '\t' || query[openParen] == '\n' || query[openParen] == '\r') {
			openParen++
		}
		if openParen >= len(query) || query[openParen] != '(' {
			searchFrom = idx + len("externaldata")
			continue
		}

		closeParen := findMatchingParen(query, openParen)
		if closeParen == -1 {
			break
		}

		// Now look for the data source block: [ ... ]
		end := closeParen + 1
		// Skip whitespace
		for end < len(query) && (query[end] == ' ' || query[end] == '\t' || query[end] == '\n' || query[end] == '\r') {
			end++
		}
		// Check for [ ... ] data source
		if end < len(query) && query[end] == '[' {
			bracketDepth := 1
			end++
			for end < len(query) && bracketDepth > 0 {
				switch query[end] {
				case '[':
					bracketDepth++
				case ']':
					bracketDepth--
				}
				end++
			}
			// Skip whitespace after ]
			for end < len(query) && (query[end] == ' ' || query[end] == '\t' || query[end] == '\n' || query[end] == '\r') {
				end++
			}
			// Check for 'with' clause: with (...)
			if end+4 <= len(query) && strings.EqualFold(query[end:end+4], "with") {
				end += 4
				// Skip whitespace
				for end < len(query) && (query[end] == ' ' || query[end] == '\t' || query[end] == '\n' || query[end] == '\r') {
					end++
				}
				// Find ( ... )
				if end < len(query) && query[end] == '(' {
					if closeWith := findMatchingParen(query, end); closeWith != -1 {
						end = closeWith + 1
					}
				}
			}
		}

		// Replace entire externaldata expression with ExtDataResult
		b.WriteString(query[lastCopied:idx])
		b.WriteString("ExtDataResult")
		if recorder != nil {
			recorder.Replace(idx, end, "ExtDataResult", "replaceExternalData")
		}
		lastCopied = end
		searchFrom = end
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// stripDocumentationPreamble removes documentation wrappers from queries
// Some queries are wrapped with "Description:...Query:..." headers
func stripDocumentationPreamble(query string, recorders ...*kqlSourceRecorder) string {
	// Process line by line, skipping documentation and finding where KQL starts
	lines := strings.Split(query, "\n")
	lineStarts := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		lineStarts[i] = lineStarts[i-1] + len(lines[i-1]) + 1
	}
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	for i, line := range lines {
		lineTrimmed := strings.TrimSpace(line)
		lowerLine := strings.ToLower(lineTrimmed)
		for _, marker := range []string{"query:", "kql query:", "kql:"} {
			if lowerLine == marker {
				start := lineStarts[i] + len(line)
				if start < len(query) {
					start++
				}
				span := trimKQLSpaceSpan(query, start, len(query))
				return recordKQLSelectedSource(query, query[span.Start:span.End], []kqlByteSpan{span}, recorder)
			}
			if strings.HasPrefix(lowerLine, marker+" ") {
				markerStart := strings.Index(strings.ToLower(line), marker)
				if markerStart == -1 {
					continue
				}
				afterSpan := trimKQLSpaceSpan(query, lineStarts[i]+markerStart+len(marker), lineStarts[i]+len(line))
				afterMarker := query[afterSpan.Start:afterSpan.End]
				restStart := lineStarts[i] + len(line)
				if restStart < len(query) {
					restStart++
				}
				restSpan := trimKQLSpaceSpan(query, restStart, len(query))
				rest := query[restSpan.Start:restSpan.End]
				if rest == "" {
					return recordKQLSelectedSource(query, afterMarker, []kqlByteSpan{afterSpan}, recorder)
				}
				if afterMarker == "" {
					return recordKQLSelectedSource(query, rest, []kqlByteSpan{restSpan}, recorder)
				}
				return recordKQLSelectedSource(query, strings.TrimSpace(afterMarker+"\n"+rest), []kqlByteSpan{afterSpan, restSpan}, recorder)
			}
		}
	}

	for i, line := range lines {
		lineTrimmed := strings.TrimSpace(line)
		lowerLine := strings.ToLower(lineTrimmed)

		// Skip empty lines
		if lineTrimmed == "" {
			continue
		}

		// Skip comment lines (// or #)
		if strings.HasPrefix(lineTrimmed, "//") || strings.HasPrefix(lineTrimmed, "#") {
			continue
		}

		// Parenthesized tabular expressions are common in KQL, especially
		// `(union ...)` and `(Table | where ...)` query roots.
		if strings.HasPrefix(lineTrimmed, "(") {
			span := kqlByteSpan{lineStarts[i], len(query)}
			return recordKQLSelectedSource(query, query[span.Start:span.End], []kqlByteSpan{span}, recorder)
		}

		// Skip documentation-style lines (Key: Value pattern)
		firstColonIdx := strings.Index(lineTrimmed, ":")
		if firstColonIdx > 0 {
			before := lineTrimmed[:firstColonIdx]
			// If the part before the FIRST colon is a simple word, it's likely documentation
			// This catches "Link: https://..." and "Description: some text" patterns
			if !strings.ContainsAny(before, " |()=<>\"'") {
				continue
			}
		}

		// A table name followed by a pipe, on this line or the next, starts the
		// query whatever its casing, word count or the operators after the pipe.
		nameEnd := 0
		for nameEnd < len(lineTrimmed) && isIdentChar(lineTrimmed[nameEnd]) {
			nameEnd++
		}
		if nameEnd > 0 && !isDigit(lineTrimmed[0]) {
			afterName := lineStarts[i] + strings.Index(line, lineTrimmed) + nameEnd
			if strings.HasPrefix(strings.TrimLeft(query[afterName:], " \t\r\n"), "|") {
				span := kqlByteSpan{lineStarts[i], len(query)}
				return recordKQLSelectedSource(query, query[span.Start:span.End], []kqlByteSpan{span}, recorder)
			}
		}

		// Check if this line looks like natural language (multiple words that form a sentence)
		// Natural language sentences typically have many words and don't look like KQL
		isNaturalLanguage := false
		wordCount := strings.Count(lineTrimmed, " ") + 1

		// Lines with many words (>6) that don't start with a KQL operator are likely natural language.
		if wordCount > 6 && !strings.HasPrefix(lineTrimmed, "|") && !hasKQLStarterPrefix(lowerLine) {
			// Check it doesn't look like KQL with lots of conditions
			// KQL lines with many words typically have operators like ==, contains, in, etc.
			hasKQLOperator := strings.Contains(lineTrimmed, "==") ||
				strings.Contains(lineTrimmed, "!=") ||
				strings.Contains(lowerLine, " contains ") ||
				strings.Contains(lowerLine, " in ") ||
				strings.Contains(lowerLine, " startswith ") ||
				strings.Contains(lowerLine, " endswith ")
			if !hasKQLOperator {
				isNaturalLanguage = true
			}
		}

		// Also check for lines ending with punctuation that suggests natural language
		lastChar := lineTrimmed[len(lineTrimmed)-1]
		if (lastChar == ':' || lastChar == '.') && wordCount >= 4 && !hasKQLStarterPrefix(lowerLine) {
			isNaturalLanguage = true
		}

		if isNaturalLanguage {
			continue
		}

		// Check if this could be the start of KQL
		isLikelyKQL := false

		// Lines starting with | are definitely KQL pipeline operators
		if strings.HasPrefix(lineTrimmed, "|") || strings.HasPrefix(lineTrimmed, "| ") {
			isLikelyKQL = true
		}

		if hasKQLStarterPrefix(lowerLine) {
			isLikelyKQL = true
		}

		// Table name pattern: identifier possibly followed by | or newline
		// Table names are typically PascalCase or snake_case with no spaces before special chars
		if !isLikelyKQL && len(lineTrimmed) > 0 {
			firstChar := lineTrimmed[0]
			if (firstChar >= 'A' && firstChar <= 'Z') || (firstChar >= 'a' && firstChar <= 'z') || firstChar == '_' {
				// Check for table name pattern: identifier followed by whitespace/pipe/newline
				// and NOT followed by common English words that indicate it's a sentence
				words := strings.Fields(lineTrimmed)
				if len(words) >= 1 {
					// If first word looks like a table name (PascalCase, camelCase, contains underscore, or ends with common patterns)
					firstWord := words[0]
					looksLikeTable := false

					// Camel/Pascal case pattern (has at least one capital anywhere)
					hasCapital := false
					for _, c := range firstWord {
						if c >= 'A' && c <= 'Z' {
							hasCapital = true
							break
						}
					}
					if hasCapital && !strings.Contains(firstWord, " ") && len(firstWord) >= 3 {
						looksLikeTable = true
					}

					// Contains underscore (common in table names)
					if strings.Contains(firstWord, "_") {
						looksLikeTable = true
					}

					// Ends with common table name patterns
					tableSuffixes := []string{"Events", "Logs", "Data", "Table", "CL", "Info", "Records"}
					for _, suffix := range tableSuffixes {
						if strings.HasSuffix(firstWord, suffix) {
							looksLikeTable = true
							break
						}
					}

					// Check that the second word (if exists) isn't a common English word
					if looksLikeTable && len(words) >= 2 {
						commonEnglishStarters := []string{"using", "can", "to", "the", "is", "are", "for", "in", "on", "with", "and", "or", "but", "if", "this", "that", "these", "those", "will", "should", "could", "would", "may", "might"}
						secondWord := strings.ToLower(words[1])
						for _, eng := range commonEnglishStarters {
							if secondWord == eng {
								looksLikeTable = false
								break
							}
						}
					}

					if looksLikeTable {
						isLikelyKQL = true
					}
				}
			}
		}

		if isLikelyKQL {
			// Return from this line onwards
			span := kqlByteSpan{lineStarts[i], len(query)}
			return recordKQLSelectedSource(query, query[span.Start:span.End], []kqlByteSpan{span}, recorder)
		}
	}

	return query
}

func trimKQLSpaceSpan(query string, start, end int) kqlByteSpan {
	raw := query[start:end]
	left := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
	raw = raw[left:]
	right := len(raw) - len(strings.TrimRightFunc(raw, unicode.IsSpace))
	return kqlByteSpan{start + left, end - right}
}

func recordKQLSelectedSource(query, result string, spans []kqlByteSpan, recorder *kqlSourceRecorder) string {
	if recorder == nil || result == query {
		return result
	}
	edit := kqlSourceEdit{Start: 0, End: len(query)}
	for i, span := range spans {
		copySpan := span
		edit.Parts = append(edit.Parts, kqlSourcePart{Copy: &copySpan})
		if i+1 < len(spans) {
			edit.Parts = append(edit.Parts, kqlSourcePart{Text: "\n", OccurrenceID: -1})
		}
	}
	*recorder.Source = *applyKQLSourceEdits(recorder.Source, []kqlSourceEdit{edit}, recorder.Budget)
	if recorder.Source.Text != result {
		sourceAbort("documentation selection edit mismatch")
	}
	return result
}

func hasKQLStarterPrefix(lowerLine string) bool {
	kqlStarters := []string{"let", "union", "where", "search", "find", "range", "print", "datatable"}
	for _, starter := range kqlStarters {
		if lowerLine == starter || strings.HasPrefix(lowerLine, starter+" ") || strings.HasPrefix(lowerLine, starter+"\t") {
			return true
		}
	}
	return false
}

// hasKQLDeclareKeywordCandidate is a low-allocation gate for the relatively
// expensive token-aware declaration pass. False positives are harmless; the
// lexer/token checks remain authoritative.
func hasKQLDeclareKeywordCandidate(query string, budget *parseBudget) bool {
	for start := 0; start < len(query); start++ {
		if query[start] != 'd' && query[start] != 'D' {
			continue
		}
		if budget != nil {
			budget.step()
		}
		if start+len("declare") <= len(query) && strings.EqualFold(query[start:start+len("declare")], "declare") {
			return true
		}
	}
	return false
}

// stripDeclareStatements removes declare query_parameters(...) statements
// These define query parameters but aren't part of the actual query
func stripDeclareStatements(query string, recorders ...*kqlSourceRecorder) string {
	result, _, _ := stripDeclareStatementsMapped(query, recorders...)
	return result
}

// stripDeclareStatementsMapped also returns the authored spans removed and
// the number of bytes trimmed from the resulting prefix. Callers that need to
// translate authored offsets can build a single reusable position map.
func stripDeclareStatementsMapped(query string, recorders ...*kqlSourceRecorder) (string, []kqlByteSpan, int) {
	var recorder *kqlSourceRecorder
	var budget *parseBudget
	if len(recorders) > 0 {
		recorder = recorders[0]
		if recorder != nil {
			budget = recorder.Budget
		}
	}
	// Most extraction inputs have no declaration at all. Avoid a second full
	// lex/preflight in that common path, which would consume the caller's shared
	// parse budget even though there is nothing to strip.
	if !hasKQLDeclareKeywordCandidate(query, budget) {
		result := strings.TrimLeft(query, " \t\n\r")
		trimmed := len(query) - len(result)
		if recorder != nil && recorder.Source != nil && recorder.Source.Text == query && len(result) < len(query) {
			*recorder.Source = *applyKQLSourceEdits(recorder.Source, []kqlSourceEdit{{Start: 0, End: len(query) - len(result)}}, budget)
		}
		var removed []kqlByteSpan
		if trimmed > 0 {
			removed = []kqlByteSpan{{Start: 0, End: trimmed}}
		}
		return result, removed, 0
	}
	var tokens []antlr.Token
	if budget != nil {
		tokens = preflight(query, budget, true, nil).GetAllTokens()
	} else {
		lexer := NewKQLLexer(antlr.NewInputStream(query))
		lexer.RemoveErrorListeners()
		stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
		stream.Fill()
		tokens = stream.GetAllTokens()
	}
	if budget != nil {
		budget.reserveWork(len(tokens))
	}
	visible := make([]antlr.Token, 0, len(tokens))
	for _, token := range tokens {
		if budget != nil {
			budget.step()
		}
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			visible = append(visible, token)
		}
	}
	byteOffsets := newKQLRuneByteIndex(query, budget)
	toByte := func(runeOffset int) int {
		if runeOffset <= 0 {
			return 0
		}
		if runeOffset >= len(byteOffsets) {
			return len(query)
		}
		return byteOffsets[runeOffset]
	}
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	var sourceEdits []kqlSourceEdit
	statementStart := true
	statementDepth := 0
	for i := 0; i < len(visible); i++ {
		if budget != nil {
			budget.step()
		}
		token := visible[i]
		kind := token.GetTokenType()
		if statementDepth == 0 && statementStart && kind == KQLLexerDECLARE && i+2 < len(visible) &&
			strings.EqualFold(visible[i+1].GetText(), "query_parameters") && visible[i+2].GetTokenType() == KQLLexerLPAREN {
			start := toByte(token.GetStart())
			depth := 1
			closing := -1
			for j := i + 3; j < len(visible); j++ {
				if budget != nil {
					budget.step()
				}
				switch visible[j].GetTokenType() {
				case KQLLexerLPAREN:
					depth++
				case KQLLexerRPAREN:
					depth--
					if depth == 0 {
						closing = j
					}
				}
				if closing >= 0 {
					break
				}
			}
			if closing < 0 {
				// Preserve an incomplete declaration so the normal parser can report
				// it; recovery must not silently erase the rest of the authored query.
				break
			}
			declarationEnd := toByte(visible[closing].GetStop() + 1)
			hasSemicolon := closing+1 < len(visible) && visible[closing+1].GetTokenType() == KQLLexerSEMICOLON
			if !hasSemicolon && closing+1 < len(visible) {
				// A declaration may be the final statement without a delimiter, but
				// it cannot run directly into a following tabular expression.
				statementStart = false
				continue
			}
			invalidDeclaration := func() bool {
				validationBudget := budget
				if validationBudget == nil {
					var release func()
					validationBudget, release = newParseBudget(context.Background(), defaultParseLimits())
					defer release()
				}
				return len(validateBatchDeclaration(query[start:declarationEnd], validationBudget)) != 0
			}
			if invalidDeclaration() {
				// A balanced but malformed declaration must remain visible to the
				// extraction parser so its diagnostics are preserved.
				statementStart = false
				continue
			}
			end := toByte(visible[closing].GetStop() + 1)
			hasTerminator := false
			if closing+1 < len(visible) && visible[closing+1].GetTokenType() == KQLLexerSEMICOLON {
				end = toByte(visible[closing+1].GetStop() + 1)
				closing++
				hasTerminator = true
			}
			if start >= lastCopied && end >= start && end <= len(query) {
				sourceEdits = appendTemporary(sourceEdits, budget, kqlSourceEdit{Start: start, End: end})
				b.WriteString(query[lastCopied:start])
				lastCopied = end
				changed = true
			}
			i = closing
			statementStart = hasTerminator
			continue
		}
		if statementDepth == 0 {
			if kind == KQLLexerSEMICOLON {
				statementStart = true
			} else {
				statementStart = false
			}
		}
		switch kind {
		case KQLLexerENTITY_GROUP_OPEN, KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			statementDepth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			if statementDepth > 0 {
				statementDepth--
			}
		}
	}

	if changed {
		b.WriteString(query[lastCopied:])
	} else {
		b.WriteString(query)
	}
	intermediate := b.String()
	result := strings.TrimLeft(intermediate, " \t\n\r")
	if recorder != nil && recorder.Source != nil && recorder.Source.Text == query {
		if len(sourceEdits) > 0 {
			*recorder.Source = *applyKQLSourceEdits(recorder.Source, sourceEdits, recorder.Budget)
			if recorder.Source.Text != intermediate {
				sourceAbort("declare deletion edit mismatch")
			}
		}
		if len(result) < len(intermediate) {
			*recorder.Source = *applyKQLSourceEdits(recorder.Source, []kqlSourceEdit{{Start: 0, End: len(intermediate) - len(result)}}, recorder.Budget)
		}
		if recorder.Source.Text != result {
			sourceAbort("declare prefix edit mismatch")
		}
	}
	trimmed := len(intermediate) - len(result)
	removed := make([]kqlByteSpan, 0, len(sourceEdits)+1)
	for _, edit := range sourceEdits {
		removed = append(removed, kqlByteSpan{Start: edit.Start, End: edit.End})
	}
	return result, removed, trimmed
}

// stripLeadingComments removes leading // comments from a query. Unless
// strict, it also removes what is not KQL: leading # comments and URL lines,
// and /| lines (a mistyped // commenting out a pipe stage).
func stripLeadingComments(query string, strict bool, recorders ...*kqlSourceRecorder) string {
	lines := make([]string, 0, strings.Count(query, "\n")+1)
	var result []string
	kept := make([]kqlByteSpan, 0, cap(lines))
	changed := false
	for lineStart := 0; lineStart <= len(query); {
		lineEnd := lineStart
		for lineEnd < len(query) && query[lineEnd] != '\r' && query[lineEnd] != '\n' {
			lineEnd++
		}
		lines = append(lines, query[lineStart:lineEnd])
		kept = append(kept, kqlByteSpan{Start: lineStart, End: lineEnd})
		if lineEnd == len(query) {
			break
		}
		if query[lineEnd] == '\r' && lineEnd+1 < len(query) && query[lineEnd+1] == '\n' {
			lineStart = lineEnd + 2
		} else {
			lineStart = lineEnd + 1
		}
	}
	var retained []kqlByteSpan
	foundCode := false

	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Skip empty lines, comment lines (// and #), and URL lines at the start
		if !foundCode {
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				changed = true
				continue
			}
			if strict {
				foundCode = true
				result = append(result, line)
				retained = append(retained, kept[index])
				continue
			}
			if strings.HasPrefix(trimmed, "#") {
				changed = true
				continue
			}
			// Skip lines that are URLs (http:// or https://)
			lowerTrimmed := strings.ToLower(trimmed)
			if strings.HasPrefix(lowerTrimmed, "http://") || strings.HasPrefix(lowerTrimmed, "https://") {
				changed = true
				continue
			}
			foundCode = true
		}

		// After we've found code, also strip commented-out code lines
		// that start with /| (common mistake: / instead of // to comment out a pipe statement)
		trimmedLine := strings.TrimSpace(line)
		if !strict && strings.HasPrefix(trimmedLine, "/|") {
			// This is a commented-out pipe statement, skip it
			changed = true
			continue
		}

		result = append(result, line)
		retained = append(retained, kept[index])
	}
	if !changed {
		return query
	}
	text := strings.Join(result, "\n")
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query && text != query {
		recorder := recorders[0]
		edit := kqlSourceEdit{Start: 0, End: len(query)}
		for i, span := range retained {
			copySpan := span
			edit.Parts = append(edit.Parts, kqlSourcePart{Copy: &copySpan})
			if i+1 < len(retained) {
				edit.Parts = append(edit.Parts, kqlSourcePart{Text: "\n", OccurrenceID: -1})
			}
		}
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, []kqlSourceEdit{edit}, recorder.Budget)
		if recorder.Source.Text != text {
			sourceAbort("leading comments edit mismatch")
		}
	}
	return text
}

func replaceParametersWithSource(query string, metadata *kqlNormalizationMetadata, budget *parseBudget) string {
	// Common parameter patterns (non-time-related)
	replacements := []struct {
		param string
		value string
	}{
		{param: "{SourceTable}", value: "SecurityEvent"},
		{param: "{TotalE5Seats}", value: "100"},
		{param: "{Workspace}", value: "workspace"},
		{param: "{Subscription}", value: "subscription"},
	}

	result := query

	// Handle double curly braces {{param}} (Jinja2/Sentinel/Logic Apps style)
	// Convert to single curly braces first, then let regular handling take over
	result = collapseDoubleCurlyParametersOutsideStrings(result, kqlRecorder(metadata, budget))

	for _, replacement := range replacements {
		result = replaceAllOutsideStrings(result, replacement.param, replacement.value, kqlRecorder(metadata, budget))
	}

	// Handle time range parameters with context awareness
	// {TimeRange} after a time field should become "> ago(1d)" not just "1d"
	result = replaceTimeRangeParams(result, kqlRecorder(metadata, budget))

	// Generic replacement for any remaining {param} patterns
	// Replace {word} with a dummy identifier or expression depending on context
	result = replaceGenericParametersOutsideStrings(result, kqlRecorder(metadata, budget))

	return result
}

func collapseDoubleCurlyParametersOutsideStrings(query string, recorders ...*kqlSourceRecorder) string {
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	for {
		start := indexOutsideStrings(query, "{{", searchFrom, false)
		if start == -1 {
			break
		}
		end := indexOutsideStrings(query, "}}", start+2, false)
		if end == -1 {
			break
		}

		b.WriteString(query[lastCopied:start])
		b.WriteByte('{')
		b.WriteString(query[start+2 : end])
		b.WriteByte('}')
		if recorder != nil {
			recorder.Replace(start, end+2, "{"+query[start+2:end]+"}", "")
		}
		lastCopied = end + 2
		searchFrom = lastCopied
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	result := b.String()
	if recorder != nil {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
		if recorder.Source.Text != result {
			sourceAbort("double-curly edit mismatch")
		}
	}
	return result
}

// normalizeCollectionCallAliases supports the parser's legacy collection-call
// spellings without changing a longer, qualified, quoted, or case-distinct name.
func normalizeCollectionCallAliases(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	budget.step()
	if !strings.Contains(query, "make_set") && !strings.Contains(query, "make_list") {
		return query
	}
	syntax := kqlSyntaxView(query, recorders...)
	var out strings.Builder
	last, from := 0, 0
	for from < len(query) {
		relative := strings.Index(syntax[from:], "make_")
		if relative < 0 {
			break
		}
		budget.step()
		at := from + relative
		from = at + len("make_")
		name, replacement := "", ""
		for _, candidate := range []struct{ name, legacy string }{{"make_set", "makeset"}, {"make_list", "makelist"}} {
			if strings.HasPrefix(query[at:], candidate.name) {
				name, replacement = candidate.name, candidate.legacy
				break
			}
		}
		if name == "" || at > 0 && (isKQLIdentifierByte(query[at-1]) || query[at-1] == '.') {
			continue
		}
		// Qualification may contain trivia after its dot. Inspect only the
		// adjacent masked trivia, never a preceding expression or pipeline.
		// Adjacent trivia spans are disjoint between call candidates. Together
		// these scans are one input-bounded linear pass. Use the established
		// chunked trivia charge rather than charging long comments per byte.
		previous := len(strings.TrimRight(syntax[:at], "\x00 \t\r\n\f"))
		chargeCommentTrivia(budget, at-previous)
		if previous > 0 && syntax[previous-1] == '.' {
			continue
		}
		end := at + len(name)
		from = end
		if end < len(query) && (isKQLIdentifierByte(query[end]) || query[end] == '.') {
			continue
		}
		open, ok := letHeaderTrivia(query, end, nil)
		chargeCommentTrivia(budget, open-end)
		if !ok || open >= len(query) || query[open] != '(' {
			continue
		}
		out.WriteString(query[last:at])
		out.WriteString(replacement)
		if recorder != nil {
			// A spelling alias preserves aggregate output semantics; do not mark
			// its authored stage as an opaque semantic rewrite.
			recorder.Replace(at, end, replacement, "")
		}
		last = end
	}
	if last == 0 {
		return query
	}
	out.WriteString(query[last:])
	return finishKQLRecorded(query, out.String(), recorder)
}

// normalizeJoinKindAliases keeps join-option recovery out of scalar assignments
// such as extend kind=leftantisemiValue. A header starts immediately after a
// real pipe, with only lexical trivia before join and its optional kind clause.
func normalizeJoinKindAliases(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	budget.step()
	if !strings.Contains(query, "join") || !strings.Contains(query, "kind") {
		return query
	}
	syntax := kqlSyntaxView(query, recorders...)
	var out strings.Builder
	last, from, operatorAt := 0, 0, -1
	for from < len(query) {
		at := indexKeyword(syntax, "join", from)
		if at < 0 {
			break
		}
		budget.step()
		// Each intervening byte is searched only once. Cache the operator start
		// so repeated decoys cannot repeatedly scan the same preceding trivia.
		if pipe := strings.LastIndexByte(syntax[from:at], '|'); pipe >= 0 {
			var ok bool
			operatorAt, ok = letHeaderTrivia(query, from+pipe+1, budget)
			if !ok {
				break
			}
		}
		from = at + len("join")
		if at != operatorAt || query[at:from] != "join" {
			continue
		}
		kind, ok := letHeaderTrivia(query, from, budget)
		// Hints before kind were accepted before alias normalization became
		// scoped. Skip only complete hint assignments in this header;
		// never search through the RHS table or a scalar expression for kind.
		for ok && kind+5 <= len(query) && syntax[kind:kind+5] == "hint." {
			nameEnd := kind + 5
			for nameEnd < len(query) && isIdentChar(query[nameEnd]) {
				budget.step()
				nameEnd++
			}
			eq, valid := letHeaderTrivia(query, nameEnd, budget)
			if !valid || nameEnd == kind+5 || eq >= len(query) || query[eq] != '=' || eq+1 < len(query) && query[eq+1] == '=' {
				ok = false
				break
			}
			value, valid := letHeaderTrivia(query, eq+1, budget)
			end := value
			switch {
			case !valid || value >= len(query):
				valid = false
			case query[value] == '[':
				end, _, valid = columnNameSpan(query, value, budget)
			case isStringLiteralStart(query, value):
				end = stringLiteralEnd(query, value)
				valid = end > value
				if valid {
					budget.reserveWork(end - value)
				}
			case query[value] == '(':
				depth := 1
				end++
				for end < len(query) && depth > 0 {
					budget.step()
					switch syntax[end] {
					case '(':
						depth++
					case ')':
						depth--
					case '|', ';':
						valid = false
					}
					if !valid {
						break
					}
					end++
				}
				valid = valid && depth == 0
			default:
				for end < len(query) && (isKQLIdentifierByte(query[end]) || query[end] == '.') {
					budget.step()
					end++
				}
			}
			if !valid || end == value || end < len(query) && !isKQLSpaceByte(query[end]) && !strings.HasPrefix(query[end:], "/*") && !strings.HasPrefix(query[end:], "//") {
				ok = false
				break
			}
			kind, ok = letHeaderTrivia(query, end, budget)
		}
		if !ok || kind+4 > len(query) || query[kind:kind+4] != "kind" {
			continue
		}
		eq, ok := letHeaderTrivia(query, kind+4, budget)
		if !ok || eq >= len(query) || query[eq] != '=' {
			continue
		}
		value, ok := letHeaderTrivia(query, eq+1, budget)
		if !ok {
			continue
		}
		end := value
		for end < len(query) && !isKQLSpaceByte(query[end]) && query[end] != '(' && query[end] != '[' && !strings.HasPrefix(query[end:], "//") && !strings.HasPrefix(query[end:], "/*") {
			budget.step()
			end++
		}
		replacement := ""
		switch query[value:end] {
		case "leftantisemi":
			replacement = "leftanti"
		case "rightantisemi":
			replacement = "rightanti"
		case "leftsemijoin":
			replacement = "leftsemi"
		case "rightsemijoin":
			replacement = "rightsemi"
		}
		if replacement == "" {
			continue
		}
		out.WriteString(query[last:value])
		out.WriteString(replacement)
		if recorder != nil {
			recorder.Replace(value, end, replacement, "normalizeJoinKindAliases")
		}
		last = end
	}
	if last == 0 {
		return query
	}
	out.WriteString(query[last:])
	return finishKQLRecorded(query, out.String(), recorder)
}

// normalizeMaterializeCalls removes the built-in tabular wrapper while retaining
// parentheses and trivia. A different function or quoted identifier must retain
// its complete name, including a suffix spelled materialize.
func normalizeMaterializeCalls(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	budget.step()
	// Most queries have no wrapper. Avoid rebuilding a protected syntax view
	// (and charging irrelevant literal/comment bytes) for this common case.
	if !strings.Contains(query, "materialize") {
		return query
	}
	syntax := kqlSyntaxView(query, recorders...)
	var b strings.Builder
	last, from := 0, 0
	const name = "materialize"
	for from < len(query) {
		relative := strings.Index(syntax[from:], name)
		if relative < 0 {
			break
		}
		budget.step()
		at := from + relative
		end := at + len(name)
		from = end
		// KQL built-in function spelling is case-sensitive. Include Unicode bytes
		// in the boundary guard even when the generated lexer cannot model a name.
		if query[at:end] != name || at > 0 && (isKQLIdentifierByte(query[at-1]) || query[at-1] == '.') || end < len(query) && isKQLIdentifierByte(query[end]) {
			continue
		}
		open, ok := letHeaderTrivia(query, end, budget)
		if !ok || open >= len(query) || query[open] != '(' {
			continue
		}
		b.WriteString(query[last:at])
		if recorder != nil {
			recorder.Replace(at, end, "", "normalizeMaterializeCalls")
		}
		last = end
	}
	if last == 0 {
		return query
	}
	b.WriteString(query[last:])
	return finishKQLRecorded(query, b.String(), recorder)
}

func replaceAllOutsideStrings(query, old, new string, recorders ...*kqlSourceRecorder) string {
	if old == "" || !strings.Contains(query, old) {
		return query
	}
	// Use the same literal/comment protection as the other normalizers. Keep a
	// monotonic cursor over protected bytes so overlapping candidate matches do
	// not rescan long spans.
	protected := protectedKQLBytes(query, nil)
	protectedAt := 0
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0
	var matches []kqlByteSpan
	for {
		relative := strings.Index(query[searchFrom:], old)
		if relative == -1 {
			break
		}
		idx := searchFrom + relative
		for protectedAt < len(query) && (protectedAt < idx || !protected[protectedAt]) {
			protectedAt++
		}
		if protectedAt < idx+len(old) {
			searchFrom = idx + 1
			continue
		}
		b.WriteString(query[lastCopied:idx])
		b.WriteString(new)
		if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
			matches = append(matches, kqlByteSpan{idx, idx + len(old)})
		}
		lastCopied = idx + len(old)
		searchFrom = lastCopied
		changed = true
	}
	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	if len(matches) > 0 {
		recorder := recorders[0]
		recordKQLLiteralEdits(recorder.Source, matches, old, new, recorder.Budget)
		if recorder.Source.Text != b.String() {
			sourceAbort("literal edit output mismatch")
		}
	}
	return b.String()
}

func replaceGenericParametersOutsideStrings(query string, recorders ...*kqlSourceRecorder) string {
	result := query
	searchFrom := 0
	for {
		start := indexByteOutsideStrings(result, '{', searchFrom)
		if start == -1 {
			break
		}
		end := indexByteOutsideStrings(result, '}', start+1)
		if end == -1 {
			break
		}

		inner := result[start+1 : end]
		if !isValidParamName(inner) {
			searchFrom = start + 1
			continue
		}

		replacement := "DummyParam"
		lowerInner := strings.ToLower(inner)
		if strings.Contains(lowerInner, "time") || strings.Contains(lowerInner, "timer") ||
			strings.Contains(lowerInner, "date") || strings.Contains(lowerInner, "range") {
			beforeParam := strings.TrimSpace(result[:start])
			lastWord := getLastWord(beforeParam)
			if strings.Contains(strings.ToLower(lastWord), "time") ||
				strings.Contains(strings.ToLower(lastWord), "timestamp") ||
				strings.Contains(strings.ToLower(lastWord), "date") {
				replacement = "> ago(1d)"
			}
		}

		entry := result
		result = result[:start] + replacement + result[end+1:]
		if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == entry {
			// The scanner has already selected the current placeholder span.
			recorder := recorders[0]
			recorder.Replace(start, end+1, replacement, "")
			*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
			recorder.Edits = nil
			if recorder.Source.Text != result {
				sourceAbort("generic parameter edit mismatch")
			}
		}
		searchFrom = start + len(replacement)
	}
	return result
}

// replaceTimeRangeParams handles {TimeRange} and similar time placeholders with context
func replaceTimeRangeParams(query string, recorders ...*kqlSourceRecorder) string {
	result := query
	timeParams := []string{"{TimeRange}", "{timerange}", "{Timerange}", "{timeRange}"}

	for _, param := range timeParams {
		entry := result
		var recorder *kqlSourceRecorder
		if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == entry {
			recorder = recorders[0]
		}
		var b strings.Builder
		b.Grow(len(result))
		lastCopied := 0
		changed := false
		searchFrom := 0

		for {
			idx := indexOutsideStrings(result, param, searchFrom, false)
			if idx == -1 {
				break
			}

			// Check context - what's before the parameter?
			beforeParam := strings.TrimSpace(result[:idx])
			lastWord := getLastWord(beforeParam)
			lowerLastWord := strings.ToLower(lastWord)

			// If preceded by a time-related field name, use comparison operator
			var replacement string
			if strings.Contains(lowerLastWord, "time") ||
				strings.Contains(lowerLastWord, "timestamp") ||
				strings.Contains(lowerLastWord, "date") ||
				strings.HasSuffix(lowerLastWord, "generated") {
				replacement = "> ago(1d)"
			} else {
				// Generic replacement
				replacement = "1d"
			}

			b.WriteString(result[lastCopied:idx])
			b.WriteString(replacement)
			if recorder != nil {
				recorder.Replace(idx, idx+len(param), replacement, "")
			}
			lastCopied = idx + len(param)
			searchFrom = lastCopied
			changed = true
		}

		if changed {
			b.WriteString(result[lastCopied:])
			result = b.String()
			if recorder != nil {
				*recorder.Source = *applyKQLSourceEdits(recorder.Source, recorder.Edits, recorder.Budget)
				recorder.Edits = nil
				if recorder.Source.Text != result {
					sourceAbort("time-range parameter edit mismatch")
				}
			}
		}
	}

	return result
}

// renameReservedFieldNames replaces reserved keywords used as field names with safe alternatives
func renameReservedFieldNames(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	// Reserved words that are sometimes used as field names
	reserved := map[string]string{
		"pattern": "_pattern_",
		"nodes":   "_nodes_",
	}

	result := query
	for word, replacement := range reserved {
		// Match word when preceded by whitespace, comma, ( and followed by operators or whitespace
		result = renameFieldWord(result, word, replacement, recorder)
	}
	return result
}

// renameFieldWord replaces a word when used as a field name (not as a keyword)
func renameFieldWord(query, word, replacement string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	wordLen := len(word)
	var b strings.Builder
	b.Grow(len(query) + 32) // allow some growth for replacements
	lastCopied := 0
	changed := false
	var syntax string

	// Scan through the query looking for the word
	i := 0
	for i < len(query)-wordLen {
		// Check if we have the word at position i (case-insensitive)
		if strings.EqualFold(query[i:i+wordLen], word) {
			// Check preceding character - should be whitespace, comma, or operator
			prevOk := i == 0 || query[i-1] == ' ' || query[i-1] == '\t' || query[i-1] == '\n' ||
				query[i-1] == ',' || query[i-1] == '(' || query[i-1] == '|'

			// Check following character - should be whitespace or operator (not alphanumeric)
			afterIdx := i + wordLen
			afterOk := afterIdx >= len(query) ||
				query[afterIdx] == ' ' || query[afterIdx] == '\t' || query[afterIdx] == '\n' ||
				query[afterIdx] == '!' || query[afterIdx] == '=' || query[afterIdx] == ',' ||
				query[afterIdx] == ')' || query[afterIdx] == '|' || query[afterIdx] == '.' ||
				query[afterIdx] == '[' || query[afterIdx] == '<' || query[afterIdx] == '>'

			if prevOk && afterOk {
				// Build the shared lexical view only when a possible field was
				// found. Literals, quoted identities and comments are data, not
				// reserved identifiers, even when they contain whole words.
				if syntax == "" {
					syntax = kqlSyntaxView(query, recorders...)
				}
				if syntax[i] == 0 {
					i = afterIdx
					continue
				}
				b.WriteString(query[lastCopied:i])
				b.WriteString(replacement)
				if recorder != nil {
					recorder.Replace(i, afterIdx, replacement, "")
				}
				lastCopied = afterIdx
				i = afterIdx
				changed = true
				continue
			}
		}
		i++
	}
	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// getLastWord extracts the last identifier/word from a string
func getLastWord(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 0 {
		return ""
	}
	// Find the start of the last word
	end := len(s)
	for end > 0 && (s[end-1] >= 'a' && s[end-1] <= 'z' || s[end-1] >= 'A' && s[end-1] <= 'Z' ||
		s[end-1] >= '0' && s[end-1] <= '9' || s[end-1] == '_') {
		end--
	}
	return s[end:]
}

// normalizeFindOperator converts find statements to standard where clauses
// find in (T1, T2, ...) where condition | ... -> DummyTable | where condition | ...
// find in (T1, T2) where SHA1 == "x" -> DummyTable | where SHA1 == "x"
// find in (T1) where x project a, b -> DummyTable | where x | project a, b
func normalizeFindOperator(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := strings.ToLower(strings.TrimSpace(query))

	// Check if query starts with "find"
	if !strings.HasPrefix(lowerQuery, "find") {
		return query
	}

	// The input list can itself contain where clauses. Only the authored
	// top-level where belongs to find's result predicate.
	var findBudget *parseBudget
	if recorder != nil {
		findBudget = recorder.Budget
	}
	whereIdx := findOuterWhere(query, findBudget)

	if whereIdx == -1 {
		// No where clause, the find statement is just table searching
		// Convert to DummyTable with no conditions
		if recorder != nil {
			recorder.Replace(0, len(query), "DummyTable", "normalizeFindOperator")
		}
		return finishKQLRecorded(query, "DummyTable", recorder)
	}

	// Extract everything from "where" onwards
	afterWhere := query[whereIdx:]

	// Handle "project" clause in find operator (no pipe needed in original)
	// find ... where condition project columns -> ... where condition | project columns
	afterWhereLower := strings.ToLower(afterWhere)
	projectIdx := strings.Index(afterWhereLower, " project ")
	if projectIdx == -1 {
		projectIdx = strings.Index(afterWhereLower, "\nproject ")
	}
	if projectIdx == -1 {
		projectIdx = strings.Index(afterWhereLower, "\tproject ")
	}

	// Check that project is not already preceded by a pipe
	if projectIdx != -1 {
		// Look back from projectIdx to see if there's a pipe
		hasPipe := false
		for i := projectIdx - 1; i >= 0; i-- {
			if afterWhere[i] == '|' {
				hasPipe = true
				break
			}
			if afterWhere[i] != ' ' && afterWhere[i] != '\t' && afterWhere[i] != '\n' {
				break
			}
		}
		if !hasPipe {
			// Insert a pipe before project
			recordKQLInsertion(recorder, whereIdx+projectIdx, " |", "normalizeFindOperator")
			afterWhere = afterWhere[:projectIdx] + " |" + afterWhere[projectIdx:]
		}
	}

	if recorder != nil {
		recorder.Replace(0, whereIdx, "DummyTable | ", "normalizeFindOperator")
	}
	return finishKQLRecorded(query, "DummyTable | "+afterWhere, recorder)
}

// normalizeTopNested converts top-nested clauses to simpler summarize form
// The top-nested operator has complex hierarchical semantics that aren't needed for condition extraction
// Replace each authored top-nested stage with summarize count(); comma-separated
// hierarchy clauses belong to that stage, while a pipe always starts another.
func normalizeTopNested(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) > 0 && recorders[0] != nil && recorders[0].Source.Text == query {
		recorder = recorders[0]
	}
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	// Mask once and collect disjoint edits against the same source. Rebuilding
	// the whole mapped query for each stage exhausts work on ordinary pipelines.
	syntax := kqlSyntaxView(query, recorders...)
	var result strings.Builder
	lastCopied, searchFrom := 0, 0
	pieceIndex, pieceStart := 0, 0
	stageOwner := func(position int) int {
		for pieceIndex < len(recorder.Source.Pieces) && pieceStart+len(recorder.Source.Pieces[pieceIndex].Text) <= position {
			budget.step()
			pieceStart += len(recorder.Source.Pieces[pieceIndex].Text)
			pieceIndex++
		}
		if pieceIndex >= len(recorder.Source.Pieces) {
			return -1
		}
		owner := recorder.Source.Pieces[pieceIndex].OccurrenceID
		for owner >= 0 && recorder.Source.Occurrences[owner].Kind != "stage" {
			budget.step()
			owner = recorder.Source.Occurrences[owner].ParentID
		}
		return owner
	}
	for searchFrom < len(query) {
		budget.step()
		relative := strings.Index(syntax[searchFrom:], "top-nested")
		if relative < 0 {
			break
		}
		idx := searchFrom + relative
		after := idx + len("top-nested")
		j := after
		for j < len(query) && (syntax[j] == ' ' || syntax[j] == '\t' || syntax[j] >= '0' && syntax[j] <= '9') {
			budget.step()
			j++
		}
		if !strings.HasPrefix(syntax[j:], "of ") {
			break
		}
		endIdx, depth := after, 0
		for endIdx < len(query) {
			budget.step()
			ch := syntax[endIdx]
			if ch == '\'' || ch == '"' || ch == '`' {
				sourceAbort("top-nested has an unterminated literal")
			} else if ch == '(' {
				depth++
			} else if ch == ')' {
				if depth == 0 {
					break
				}
				depth--
			} else if ch == '|' && depth == 0 {
				break
			}
			endIdx++
		}
		if depth != 0 {
			sourceAbort("top-nested has an unmatched parenthesis")
		}
		const replacement = "summarize count()"
		if lastCopied == 0 {
			budget.reserveWork(len(query))
			result.Grow(len(query))
		}
		result.WriteString(query[lastCopied:idx])
		result.WriteString(replacement)
		if recorder != nil {
			owner := stageOwner(idx)
			if owner < 0 {
				sourceAbort("top-nested rewrite lacks stage owner")
			}
			recorder.ReplaceOwned(idx, endIdx, replacement, "normalizeTopNested", owner)
		}
		lastCopied, searchFrom = endIdx, endIdx
	}
	if lastCopied == 0 {
		return query
	}
	result.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, result.String(), recorder)
}

func normalizePartitionOperator(query string, recorders ...*kqlSourceRecorder) string {
	var recorder *kqlSourceRecorder
	if len(recorders) != 0 {
		recorder = recorders[0]
	}
	lowerQuery := kqlSyntaxView(query, recorders...)
	var budget *parseBudget
	if recorder != nil {
		budget = recorder.Budget
	}
	var b strings.Builder
	b.Grow(len(query))
	lastCopied := 0
	changed := false
	searchFrom := 0

	for {
		budget.step()
		rel := strings.IndexByte(lowerQuery[searchFrom:], '|')
		if rel == -1 {
			break
		}
		idx := searchFrom + rel
		commandStart := partitionScopeTriviaEnd(query, idx+1, len(query), budget)
		searchFrom = idx + 1
		if !hasKeywordPrefix(lowerQuery[commandStart:], "partition") {
			continue
		}
		partitionStart := commandStart + len("partition")
		i := partitionStart
		i = partitionScopeTriviaEnd(query, i, len(query), budget)

		if !hasKeywordPrefix(lowerQuery[i:], "by") {
			searchFrom = partitionStart
			continue
		}
		i += len("by")
		i = partitionScopeTriviaEnd(query, i, len(query), budget)

		keyStart := i
		for i < len(query) && lowerQuery[i] != '(' && lowerQuery[i] != '|' {
			budget.step()
			i++
		}
		if i >= len(query) || lowerQuery[i] != '(' {
			searchFrom = partitionStart
			continue
		}

		key := strings.TrimSpace(query[keyStart:i])
		if key == "" {
			searchFrom = partitionStart
			continue
		}

		close := findMatchingParen(lowerQuery, i)
		if close <= i {
			searchFrom = partitionStart
			continue
		}

		b.WriteString(query[lastCopied:commandStart])
		b.WriteString("summarize count() by ")
		b.WriteString(key)
		if recorder != nil {
			// The pipe stays; the partition stage after it owns the rewrite,
			// so the parsed summarize keeps an authored stage.
			start := commandStart
			owner := kqlOccurrenceAt(recorder.Source, start, recorder.Budget)
			for owner >= 0 && recorder.Source.Occurrences[owner].Kind != "stage" {
				owner = recorder.Source.Occurrences[owner].ParentID
			}
			if owner < 0 {
				sourceAbort("partition rewrite lacks stage owner")
			}
			recorder.ReplaceOwned(start, close+1, "summarize count() by "+key, "normalizePartitionOperator", owner)
		}
		lastCopied = close + 1
		searchFrom = close + 1
		changed = true
	}

	if !changed {
		return query
	}
	b.WriteString(query[lastCopied:])
	return finishKQLRecorded(query, b.String(), recorder)
}

// partitionBodyHasOpaqueFilters detects row-filter operators in authored
// partition bodies before normalizePartitionOperator replaces those bodies
// with a summarize placeholder. Partition filters are scoped to each key and
// cannot be flattened into the surrounding query's Boolean expression.
func partitionBodyHasOpaqueFilters(tokens []antlr.Token, rootStart int, budget *parseBudget) bool {
	for i := 0; i < len(tokens); i++ {
		budget.step()
		if tokens[i].GetStart() < rootStart {
			continue
		}
		if tokens[i].GetTokenType() != KQLLexerPARTITION {
			continue
		}

		by := -1
		for j := i + 1; j < len(tokens); j++ {
			budget.step()
			tokenType := tokens[j].GetTokenType()
			switch tokenType {
			case antlr.TokenEOF, KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE:
				// Braced partition forms have distinct explicit-source semantics;
				// do not mistake them for the parenthesized body handled here.
				by = -2
				j = len(tokens)
			case KQLLexerBY:
				by = j
				j = len(tokens)
			}
		}
		if by == -2 {
			continue
		}
		if by < 0 {
			// A partition operator without a delimited parenthesized body cannot
			// be classified safely after normalization.
			return true
		}
		open := -1
		for j := by + 1; j < len(tokens); j++ {
			budget.step()
			tokenType := tokens[j].GetTokenType()
			switch tokenType {
			case antlr.TokenEOF, KQLLexerPIPE, KQLLexerSEMICOLON, KQLLexerLBRACE:
				// Do not classify the distinct explicit-source brace form here.
				open = -2
				j = len(tokens)
			case KQLLexerLPAREN:
				open = j
				j = len(tokens)
			}
		}
		if open == -2 {
			continue
		}
		if open < 0 {
			return true
		}

		depth := 1
		operatorStart, mvApplyHeader, mvApplyBody := true, false, false
		for j := open + 1; j < len(tokens); j++ {
			budget.step()
			if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			tokenType := tokens[j].GetTokenType()
			// filter is lexed as an identifier, so recognize it only where a
			// tabular operator may start, never as a projected or scalar field.
			if operatorStart && (tokenType == KQLLexerPARSE_WHERE || (tokenType == KQLLexerIDENTIFIER && tokens[j].GetText() == "filter")) {
				return true
			}
			if operatorStart && tokenType == KQLLexerMV_APPLY {
				mvApplyHeader = true
			}
			if tokenType == KQLLexerON && mvApplyHeader {
				mvApplyBody, mvApplyHeader = true, false
			}
			switch tokenType {
			case KQLLexerWHERE, KQLLexerSEARCH:
				return true
			case KQLLexerPIPE:
				operatorStart, mvApplyHeader = true, false
			case KQLLexerLPAREN:
				depth++
				if mvApplyBody {
					operatorStart, mvApplyBody = true, false
				}
			case KQLLexerRPAREN:
				depth--
				operatorStart = false
				if depth == 0 {
					j = len(tokens)
				}
			case antlr.TokenEOF:
				return true
			default:
				operatorStart = false
			}
		}
		if depth != 0 {
			return true
		}
	}
	return false
}

// normalizeSearchOperator converts search statements to standard where clauses
// search in (T1, T2) "pattern" -> DummyTable | where * contains "pattern"
// search kind=case_sensitive in (T) "pattern" -> DummyTable | where * contains "pattern"
// search "pattern" -> DummyTable | where * contains "pattern"
func normalizeSearchOperator(query string) string { return query }

// isValidParamName checks if a string looks like a valid parameter name
// Allows alphanumeric, underscore, colon (for workbook params like {_TimeRange:value})
func isValidParamName(s string) bool {
	if len(s) == 0 || len(s) > 50 {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != ':' {
			return false
		}
	}
	return true
}

// NormalizeQueryForDebug returns the normalized query for debugging purposes
func NormalizeQueryForDebug(query string) string {
	return normalizeQuery(query)
}

// ExtractConditions parses a KQL query and extracts all field conditions.
// Applies bounded input, syntax nesting and cooperative work limits.
func ExtractConditions(query string) *ParseResult {
	return ExtractConditionsContext(context.Background(), query)
}

// ExtractConditionsContext applies caller cancellation and MaxParseTime at
// cooperative boundaries. No parsing goroutine outlives this call.
func ExtractConditionsContext(ctx context.Context, query string) *ParseResult {
	return extractConditionsContext(ctx, query, defaultParseLimits())
}

// ExtractConditionsWithDeclarations opts into bounded declaration-local analysis.
// Unsupported RHSs retain an explicit diagnostic; dependency composition is not
// implied. Additional work and metadata share this call's normal parser limits.
func ExtractConditionsWithDeclarations(query string) *ParseResult {
	return ExtractConditionsWithDeclarationsContext(context.Background(), query)
}

// ExtractConditionsWithDeclarationsContext also applies caller cancellation.
func ExtractConditionsWithDeclarationsContext(ctx context.Context, query string) *ParseResult {
	return extractConditionsContextOptions(ctx, query, defaultParseLimits(), true)
}

func extractConditionsContext(ctx context.Context, query string, limits parseLimits) *ParseResult {
	return extractConditionsContextOptions(ctx, query, limits, false)
}

func extractConditionsContextOptions(ctx context.Context, query string, limits parseLimits, declarations bool) (result *ParseResult) {
	defer func() {
		if value := recover(); value != nil {
			err := parseFailure(value)
			result = &ParseResult{Conditions: []Condition{}, Commands: []string{}, Errors: []string{err.Error()}, ExpressionIncomplete: errors.Is(err, errInvalidUTF8) || isPredicateSyntaxError(err)}
		}
	}()
	budget, cancel := newParseBudget(ctx, limits)
	defer cancel()
	budget.includeLetDeclarations = declarations
	return extractConditionsInternal(query, budget)
}

func extractConditionsInternal(query string, budget *parseBudget) (result *ParseResult) {
	return extractConditionsSource(kqlExtractionSource{Authored: query}, budget)
}

func extractConditionsSource(source kqlExtractionSource, budget *parseBudget) (result *ParseResult) {
	query := source.Authored
	rejectInvalidUTF8(query, budget)
	selectorInventory := &kqlSelectorPreflight{}
	rawStream := preflight(query, budget, false, nil, selectorInventory)
	if !validEntityGroupDeclarations(rawStream.GetAllTokens(), budget) {
		budget.reserveOutput(1)
		return &ParseResult{Conditions: []Condition{}, Errors: []string{"invalid entity_group declaration"}}
	}
	if selectorInventory.emptyIndex {
		budget.reserveOutput(1)
		return &ParseResult{Conditions: []Condition{}, Errors: []string{"empty index expression"}}
	}
	if selectorInventory.malformedIndex {
		budget.reserveOutput(1)
		return &ParseResult{Conditions: []Condition{}, Errors: []string{"invalid index expression"}}
	}
	unionHeaderScan := &kqlSourceRecorder{Budget: budget}
	if hasMalformedUnionParameters(scanUnionParameterSpans(query, unionHeaderScan)) {
		budget.reserveOutput(1)
		return &ParseResult{Conditions: []Condition{}, Errors: []string{"invalid union parameter assignment: expected a value adjacent to '='"}}
	}
	if source.Mapped == nil && hasSingleBareNonIdentifierKeyword(rawStream.GetAllTokens(), budget) {
		budget.reserveOutput(1)
		return &ParseResult{Conditions: []Condition{}, Errors: []string{"invalid bare table source: keyword cannot be used as an unquoted identifier"}}
	}
	mappedSource := source.Mapped
	if mappedSource == nil {
		mappedSource = newKQLMappedSource(query, budget)
	} else {
		restoreChildMembershipMarkers(mappedSource, budget)
	}
	if source.Binding == nil {
		significant := significantKQLTokens(rawStream.GetAllTokens(), budget)
		if bindingSessionSourceCandidate(significant, budget) {
			rawStream.Seek(0)
			source.Binding = newKQLBindingSession(query, analyzeKQLAuthoredDeclarations(query, rawStream, significant, budget), budget)
		}
	}
	if source.Binding != nil {
		mappedSource = source.Binding.normalizeCalls(mappedSource, significantKQLTokens(rawStream.GetAllTokens(), budget))
	}
	mvApplyCandidates := authoredMvApplyScopeCandidates(mappedSource, budget)
	normalization := &kqlNormalizationMetadata{selectorPreflight: selectorInventory}
	normalization.mapped = mappedSource
	if source.Binding != nil && source.OmitLetDeclarations {
		normalization.capturedConstants = source.Binding.capturedConstants(query, rawStream.GetAllTokens())
	}
	if len(source.Inherited) > 0 {
		normalization.typed = &typedProtection{markers: source.Inherited}
	}
	rootStart := skipLetStatements(query)
	normalization.partitionExpressionIncomplete = partitionBodyHasOpaqueFilters(rawStream.GetAllTokens(), utf8.RuneCountInString(query[:rootStart]), budget)
	normalizedQuery := normalizeBudgetedMetadata(mappedSource.Text, false, budget, normalization)
	if mappedSource.Text != normalizedQuery {
		sourceAbort("normalization source edits incomplete")
	}
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(normalizedQuery, budget, true, lexerErrors)
	if len(source.DeclarationNames) > 0 && !normalizedLetIndependenceProven(stream.GetAllTokens(), source.DeclarationNames, source.DeclarationSource, mappedSource, budget) {
		sourceAbort("normalized let RHS has unresolved lexical dependencies")
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})

	// Remove default error listener and add our own
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{budget: budget}
	parser.AddErrorListener(parserErrors)

	// Parse the query
	tree := parser.Query()
	if normalization.membership != nil {
		normalization.membership.bind(tree, normalizedQuery, budget)
	}
	if len(normalization.membership.entries) > 0 && (len(lexerErrors.errors) > 0 || len(parserErrors.errors) > 0) {
		return &ParseResult{Conditions: []Condition{}, ExpressionIncomplete: true, Errors: append(lexerErrors.errors, parserErrors.errors...)}
	}
	searchCount, searchError := validateKQLSearches(tree, budget)
	if (normalization.searchCount > 0 || searchCount > 0) && (searchCount != normalization.searchCount || searchError != "" || len(lexerErrors.errors) > 0 || len(parserErrors.errors) > 0) {
		if searchError == "" {
			searchError = "malformed or unsupported search syntax"
		}
		return &ParseResult{Conditions: []Condition{}, ExpressionIncomplete: true, Errors: []string{searchError}}
	}

	// Walk the tree to extract conditions
	owners := associateKQLSource(tree, mappedSource, budget)
	if source.DeclarationSource != nil && (len(lexerErrors.errors) > 0 || len(parserErrors.errors) > 0 || !authenticatedLetTableSource(tree, owners, source.DeclarationSource, budget)) {
		sourceAbort("let source does not own the authored leading table")
	}
	if diagnostic := validateKQLProjectReorders(tree, mappedSource, owners, stream.GetAllTokens(), len(lexerErrors.errors)+len(parserErrors.errors) > 0, budget); diagnostic != "" {
		budget.reserveOutput(1)
		errors := appendTemporary([]string(nil), budget, lexerErrors.errors...)
		errors = appendTemporary(errors, budget, parserErrors.errors...)
		return &ParseResult{Conditions: []Condition{}, Errors: appendTemporary(errors, budget, diagnostic)}
	}
	if diagnostic := validateAggregateTuples(tree, mappedSource, owners, len(lexerErrors.errors)+len(parserErrors.errors) > 0, budget); diagnostic != "" {
		budget.reserveOutput(1)
		return &ParseResult{Errors: appendTemporary([]string(nil), budget, diagnostic)}
	}
	var emptyColumns map[*TabularOperatorContext]bool
	if !columnNamesAbsent(rawStream, stream, query, normalizedQuery, budget) {
		var diagnostic string
		emptyColumns, diagnostic = validateKQLColumnNames(tree, mappedSource, owners, budget)
		if diagnostic != "" {
			budget.reserveOutput(1)
			return &ParseResult{Conditions: []Condition{}, Errors: appendTemporary([]string(nil), budget, diagnostic)}
		}
	}

	selectors := authoredDataSourcePatternsWithAliases(query, budget, source.SourceAliases, rawStream.GetAllTokens())
	extractor := &conditionExtractor{
		budget:              budget,
		emptyColumnStages:   emptyColumns,
		sourceOwners:        owners,
		authoredStream:      rawStream,
		sourceSelectors:     selectors,
		conditions:          make([]Condition, 0),
		computedFields:      make(map[string]string), // computed field -> source field
		computedExpressions: make(map[string]string), // computed field -> expression
		commands:            make([]string, 0),
		joins:               make([]JoinInfo, 0),
		queryPipeline:       -1,
		lastLogicalOp:       "AND", // default
		originalQuery:       normalizedQuery,
		expressionLeaves:    make(map[IComparisonExpressionContext]*ConditionExpression),
		letNames:            make(map[string]bool),
		membership:          normalization.membership,
		typed:               normalization.typed,
		subqueryMarkers:     normalization.subqueryOffsets,
	}
	extractor.declarationNames = source.DeclarationNames
	letStatements := extractLetStatements(query, budget)
	extractor.ambiguousLets = ambiguousLetBindings(letStatements, source.AmbiguousLets, budget)
	var partitionPredicateCandidates []kqlPartitionPredicateCandidate
	if source.Mapped == nil {
		partitionPredicateCandidates = authoredPartitionPredicateCandidates(query, rawStream.GetAllTokens(), budget)
	}
	var usedTabularFunctions *tabularUDFUsage
	allDefinitionTokens := rawStream.GetAllTokens()
	extractor.roleTokens = allDefinitionTokens
	rawTokens, hasFunctionCandidate := tabularUDFDefinitionTokens(allDefinitionTokens, budget)
	hasToScalarCandidate := false
	for _, token := range allDefinitionTokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() == KQLLexerTOSCALAR {
			hasToScalarCandidate = true
			break
		}
	}
	if hasToScalarCandidate && !hasFunctionCandidate {
		rawTokens = significantKQLTokens(allDefinitionTokens, budget)
	}
	if hasFunctionCandidate || hasToScalarCandidate {
		// Normalization removes leading let statements. Reuse the original token
		// stream only when a lambda-shaped let needs classification. The lexer
		// also recognizes quoted declaration names and ignores comments.
		if source.Binding == nil {
			rawStream.Seek(0)
			source.Binding = newKQLBindingSession(query, analyzeKQLAuthoredDeclarations(query, rawStream, rawTokens, budget), budget)
		}
		usedTabularFunctions = usedTabularUDFsAnalysis(source.Binding.session.analysis, tree, rawTokens, budget)
	}
	if source.Binding == nil && len(letStatements) > 0 && bindingSessionSourceCandidate(significantKQLTokens(allDefinitionTokens, budget), budget) {
		rawTokens = significantKQLTokens(allDefinitionTokens, budget)
		rawStream.Seek(0)
		source.Binding = newKQLBindingSession(query, analyzeKQLAuthoredDeclarations(query, rawStream, rawTokens, budget), budget)
	}
	extractor.bindingContext = source.Binding
	if source.Binding != nil {
		for name := range source.Binding.names() {
			extractor.letNames[name] = true
		}
	}
	budget.reserveWork(len(source.LexicalLets))
	for name := range source.LexicalLets {
		budget.step()
		budget.reserveMetadataStrings(1, name)
		extractor.letNames[name] = true
	}
	for _, binding := range letStatements {
		budget.step()
		extractor.letNames[binding.Name] = true
	}
	if tree.TabularExpression() != nil {
		walkKQLQuery(extractor, tree)
	}
	budget.check()
	extractor.checkOutput()
	if extractor.unsupportedSubquery {
		return &ParseResult{
			Conditions: []Condition{},
			Errors:     []string{"unsupported scalar predicate: unresolved IN subquery"},
		}
	}

	// Combine errors
	allErrors := append(lexerErrors.errors, parserErrors.errors...)
	allErrors = append(allErrors, extractor.errors...)
	if source.Binding == nil {
		allErrors = tabularUDFDiagnostic(allErrors, usedTabularFunctions, budget)
	} else if usedTabularFunctions != nil {
		scalarOnly := *usedTabularFunctions
		scalarOnly.functions = nil
		allErrors = tabularUDFDiagnostic(allErrors, &scalarOnly, budget)
	}
	if tree.TabularExpression() == nil && len(allErrors) == 0 {
		budget.reserveOutput(1)
		allErrors = append(allErrors, "query must contain at least one tabular expression statement")
	}
	var dataflow *QueryDataflow
	var dataflowWarnings []string
	if len(allErrors) == 0 && tree.TabularExpression() != nil {
		dataflow = buildKQLDataflow(tree, owners, extractor, budget)
		for _, diagnostic := range dataflow.Diagnostics {
			budget.step()
			budget.reserveMetadataStrings(1, "dataflow:", diagnostic.Code, ": ", diagnostic.Message)
			warning := fmt.Sprintf("dataflow:%s: %s", diagnostic.Code, diagnostic.Message)
			dataflowWarnings = append(dataflowWarnings, warning)
		}
	}

	if source.Binding != nil {
		function, ordinary := source.Binding.unhandledTabular(significantKQLTokens(allDefinitionTokens, budget), query)
		if function || ordinary {
			source.Binding.session.graph.Complete = false
			if dataflow != nil {
				dataflow.Complete = false
			}
		}
		if function {
			message := "unsupported tabular user-defined function dataflow: a reachable authored occurrence has no invocation ownership"
			budget.reserveMetadataStrings(1, message)
			budget.reserveOutput(1)
			allErrors = append(allErrors, message)
			if len(source.Binding.session.graph.Invocations) == 0 {
				dataflow = nil
			}
		}
		if ordinary && dataflow != nil {
			message := "reachable tabular let occurrence has no owned dataflow"
			budget.reserveMetadataStrings(1, "unsupported_binding_dataflow", message)
			dataflow.Diagnostics = append(dataflow.Diagnostics, DataflowDiagnostic{Code: "unsupported_binding_dataflow", Message: message})
			budget.reserveMetadataStrings(1, message)
			dataflowWarnings = append(dataflowWarnings, message)
		}
	}

	// Post-process to group OR conditions on same field. The expression tree
	// knows the grouping; the flat operator sequence cannot tell
	// "x and (a or b)" from "(x and a) or b", so it is only a fallback.
	rawConditions := append([]Condition(nil), extractor.conditions...)
	rawExpression, rawExpressionFragments := buildConditionExpressionWithFragments(tree, rawConditions, budget, extractor)
	conditions, conditionIndexMap, grouped := groupORConditionsByExpression(rawConditions, rawExpression, budget)
	if !grouped {
		conditions, conditionIndexMap = groupORConditionsWithIndexMap(extractor.conditions)
	}
	expression := remapConditionExpression(rawExpression, conditionIndexMap, budget)
	authenticatedRootSource := ""
	portableKeywordIncomplete := false
	if !containsScalarExpression(expression, budget) && !hasPortableFieldConditions(conditions) {
		var note string
		var extracted []Condition
		// A join child (source.Mapped set) parsed as a tabular expression in
		// its parent, so a lone name there is a table, not a bare term.
		rootBareTable := hasRootBareTableExpression(tree, budget)
		if source.Mapped == nil && rootBareTable && !bindingOwnsSource(dataflow, budget) && len(letStatements) == 0 && len(lexerErrors.errors) == 0 && len(parserErrors.errors) == 0 && !hasGeneratedRootSource(tree, extractor, budget) {
			authenticatedRootSource = authenticatedRootBareTableSource(tree, owners, rawStream.GetAllTokens(), budget)
			if source.LexicalLets[authenticatedRootSource] {
				authenticatedRootSource = ""
			} else if authenticatedRootSource == "" {
				budget.reserveOutput(1)
				return &ParseResult{Conditions: []Condition{}, Errors: []string{"invalid bare table source: expected a nonempty authored table name"}}
			}
		}
		allowGenericKeyword := source.Mapped == nil && (extractor.typed == nil || !extractor.typed.invalidSourceInterval) && (len(lexerErrors.errors) != 0 || len(parserErrors.errors) != 0 ||
			(!hasStructuredKQLQuery(tree, budget) && len(letStatements) == 0 && !hasGeneratedRootSource(tree, extractor, budget) && !rootBareTable))
		rootQuery := query[skipLetStatements(query):]
		normalizedRootQuery := normalizedQuery[skipLetStatements(normalizedQuery):]
		extracted, note = extractPortableConditionsWithBindings(rootQuery, normalizedRootQuery, allowGenericKeyword, query)
		portableStart := len(conditions)
		for _, condition := range extracted {
			// The tree walker already captured conditions on computed
			// columns, marked as computed; the text fallback cannot tell
			// them from raw columns. Default summarize outputs such as
			// count_ and unaliased group keys have no computedFields entry,
			// so a computed native condition on the same column counts too.
			if _, computed := extractor.computedFields[condition.Field]; computed {
				continue
			}
			covered := false
			for _, native := range conditions {
				budget.step()
				if native.IsComputed && native.Field == condition.Field ||
					native.Operator == condition.Operator && native.Value == condition.Value && normalization.typed.normalizesField(native.Field, condition.Field) {
					covered = true
					break
				}
			}
			if covered {
				continue
			}
			condition.Pipeline = extractor.queryPipeline
			if !containsCondition(conditions, condition) {
				budget.reserveOutput(1 + len(condition.Alternatives) + operandOutputCost(condition.RHS, budget))
				conditions = append(conditions, condition)
				if condition.Field == "_keyword_" && (len(lexerErrors.errors) != 0 || len(parserErrors.errors) != 0) {
					portableKeywordIncomplete = true
				}
			}
		}
		if expression != nil && len(conditions) > portableStart {
			expression = appendConditionRangeExpression(expression, portableStart, len(conditions), budget)
		}
		if note != "" && len(conditions) > portableStart {
			allErrors = append(allErrors, note)
		}
	}
	findInputExpressionIncomplete := hasFindInputFilters(rawStream.GetAllTokens(), utf8.RuneCountInString(query[:rootStart]), letStatements, len(letStatements), budget)
	parseWhereExpressionIncomplete, forkFacetExpressionIncomplete := scanParseWhereAndForkFacetFilters(rawStream.GetAllTokens(), utf8.RuneCountInString(query[:rootStart]), budget)
	partitionExpressionIncomplete := normalization.partitionExpressionIncomplete
	letExpressionIncomplete := false
	mvApplyExpressionIncomplete := hasMvApplySubqueryFilters(rawStream.GetAllTokens(), utf8.RuneCountInString(query[:rootStart]), budget)
	if len(letStatements) > 0 {
		var represented map[int]bool
		if source.Binding != nil {
			represented = source.Binding.representedLetDeclarations()
		}
		var bindingAnalysis *kqlDeclarationAnalysis
		if source.Binding != nil {
			bindingAnalysis = source.Binding.session.analysis
		}
		referencedLets, unresolvedLetReferences := rootReferencedLetBindings(tree, letStatements, usedTabularFunctions, budget, represented, bindingAnalysis)
		// Opaque filtering operators remain relevant after their body acquires
		// ownership; only portable fallback candidates are removed below.
		budget.reserveWork(len(referencedLets))
		reachableLets := make(map[int]bool, len(referencedLets))
		for index, referenced := range referencedLets {
			budget.step()
			reachableLets[index] = referenced
		}
		if source.Binding != nil {
			source.Binding.omitOwnedLetCandidates(referencedLets)

		}

		for index, binding := range letStatements {
			budget.step()
			if reachableLets[index] {
				stream := preflight(binding.Expression, budget, false, &errorListener{budget: budget})
				if hasFindInputFilters(stream.GetAllTokens(), 0, letStatements, index, budget) {
					findInputExpressionIncomplete = true
				}
				hasParseWhere, hasBranchFilters := scanParseWhereAndForkFacetFilters(stream.GetAllTokens(), 0, budget)
				if hasParseWhere {
					parseWhereExpressionIncomplete = true
				}
				if hasBranchFilters {
					forkFacetExpressionIncomplete = true
				}
			}
		}
		if referencedLetHasMvApplySubqueryFilters(letStatements, reachableLets, budget) {
			mvApplyExpressionIncomplete = true
		}
		if referencedLetHasOpaquePartitionFilters(letStatements, reachableLets, budget) {
			partitionExpressionIncomplete = true
		}
		letPortablePredicates := portableLetPredicates(letStatements, query, referencedLets, budget)
		appendedLetPredicate := false
		for _, condition := range letPortablePredicates {
			if containsCondition(conditions, condition) {
				continue
			}
			// A referenced let may contribute a real filter, but without an
			// authored pipeline mapping it must not become a leaf of the root
			// boolean expression. Keep the candidate explicitly unowned.
			condition.Pipeline = -1
			budget.reserveOutput(1 + len(condition.Alternatives) + operandOutputCost(condition.RHS, budget))
			conditions = append(conditions, condition)
			appendedLetPredicate = true
		}
		if appendedLetPredicate {
			allErrors = append(allErrors, portablePredicateExtractionNote, portableLetPredicateScopeNote)
			letExpressionIncomplete = true
		} else if rootReferencesAnyLetBinding(referencedLets) &&
			portableLetPredicatesHaveUnscopedEntries(letPortablePredicates, rawConditions) {
			// A let chain may make predicates reachable even when the root only
			// names an intermediate binding. Report the incomplete ownership
			// rather than guessing which nested binding contributes it.
			allErrors = append(allErrors, portableLetPredicateScopeNote)
			letExpressionIncomplete = true
		} else if rootReferencesAnyLetBinding(referencedLets) && referencedLetContainsFilter(letStatements, referencedLets, budget) {
			// Even when the portable predicate scanner cannot translate a let
			// filter, its reachable presence prevents publishing a complete root
			// expression based only on downstream filters.
			allErrors = append(allErrors, portableLetPredicateScopeNote)
			letExpressionIncomplete = true
		}
		if unresolvedLetReferences && source.Binding != nil {
			source.Binding.session.graph.Complete = false
		}
		if unresolvedLetReferences {
			hasScopeNote := false
			for _, message := range allErrors {
				budget.step()
				if message == portableLetPredicateScopeNote {
					hasScopeNote = true
					break
				}
			}
			if !hasScopeNote {
				allErrors = append(allErrors, portableLetPredicateScopeNote)
			}
			letExpressionIncomplete = true
		}
	}
	keyword := ""
	if searchCount == 0 {
		keyword = extractLeadingSearchKeyword(query[skipLetStatements(query):])
	}
	if keyword == "" {
		if searchCount == 0 {
			keyword = extractParsedKQLSearchKeyword(tree, budget)
		}
	}
	if keyword != "" {
		condition := portableKeywordCondition(keyword)
		condition.Pipeline = extractor.queryPipeline
		if !containsCondition(conditions, condition) {
			budget.reserveOutput(1 + len(condition.Alternatives))
			portableStart := len(conditions)
			conditions = append(conditions, condition)
			if expression != nil {
				expression = appendConditionRangeExpression(expression, portableStart, len(conditions), budget)
			}
			allErrors = append(allErrors, portableKeywordExtractionNote)
		}
	}
	unionExpressionIncomplete := len(lexerErrors.errors) == 0 && len(parserErrors.errors) == 0 && hasUnionBranchFilters(tree, budget)
	syntaxExpressionIncomplete := syntaxErrorsAffectPredicate(stream.GetAllTokens(), lexerErrors, parserErrors, budget)
	bindingExpressionIncomplete := source.Binding != nil && source.Binding.scopedFilters()
	expressionIncomplete := bindingExpressionIncomplete || syntaxExpressionIncomplete || extractor.scalarScopedFilter || findInputExpressionIncomplete || partitionExpressionIncomplete || parseWhereExpressionIncomplete || mvApplyExpressionIncomplete || forkFacetExpressionIncomplete || portableKeywordIncomplete || len(lexerErrors.errors) == 0 && len(parserErrors.errors) == 0 && (unionExpressionIncomplete || letExpressionIncomplete)
	if !expressionIncomplete {
		synchronizeFlatConditionConnectors(expression, conditions, budget)
	}
	var expressionFragments []*ConditionExpression
	if expressionIncomplete {
		expression = nil
		for _, fragment := range rawExpressionFragments {
			budget.step()
			if remapped := remapConditionExpression(fragment, conditionIndexMap, budget); remapped != nil {
				budget.reserveOutput(1)
				expressionFragments = append(expressionFragments, remapped)
			}
		}
		seen := make(map[int]struct{})
		var visitConditions func(*ConditionExpression)
		visitConditions = func(fragment *ConditionExpression) {
			budget.step()
			if fragment == nil {
				return
			}
			if fragment.Operator == BooleanCondition {
				seen[fragment.ConditionIndex] = struct{}{}
			}
			for _, child := range fragment.Children {
				visitConditions(child)
			}
		}
		for _, fragment := range expressionFragments {
			visitConditions(fragment)
		}
		for index := range conditions {
			budget.step()
			if _, ok := seen[index]; ok {
				continue
			}
			budget.reserveOutput(1)
			expressionFragments = append(expressionFragments, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: index})
		}
		warning := ""
		if syntaxExpressionIncomplete {
			warning = "boolean-expression: syntax recovery affects predicate ownership, so no complete expression can be published"
		}
		if letExpressionIncomplete {
			warning = "boolean-expression: reachable let-scoped filters have unknown source ownership, so no complete expression can be published"
		}
		if unionExpressionIncomplete {
			warning = "boolean-expression: union input filters cannot be represented by one complete expression"
		}
		if partitionExpressionIncomplete {
			warning = partitionExpressionIncompleteNote
		}
		if forkFacetExpressionIncomplete {
			warning = forkFacetExpressionIncompleteNote
		}
		if warning == "" {
			switch {
			case parseWhereExpressionIncomplete:
				warning = parseWhereExpressionIncompleteNote
			case mvApplyExpressionIncomplete:
				warning = mvApplyExpressionIncompleteNote
			}
		}
		if warning == "" && extractor.scalarScopedFilter {
			warning = scalarScopedFilterNote
		}
		if warning == "" && findInputExpressionIncomplete {
			warning = findInputExpressionIncompleteNote
		}
		if warning == "" && bindingExpressionIncomplete {
			warning = "scoped binding predicates are owned by invocation body or argument results"
		}
		budget.reserveMetadataStrings(1, warning)
		dataflowWarnings = append(dataflowWarnings, warning)
		if extractor.scalarScopedFilter && warning != scalarScopedFilterNote {
			budget.reserveMetadataStrings(1, scalarScopedFilterNote)
			dataflowWarnings = append(dataflowWarnings, scalarScopedFilterNote)
		}
		if findInputExpressionIncomplete && warning != findInputExpressionIncompleteNote {
			budget.reserveMetadataStrings(1, findInputExpressionIncompleteNote)
			dataflowWarnings = append(dataflowWarnings, findInputExpressionIncompleteNote)
		}
		if parseWhereExpressionIncomplete && warning != parseWhereExpressionIncompleteNote {
			budget.reserveMetadataStrings(1, parseWhereExpressionIncompleteNote)
			dataflowWarnings = append(dataflowWarnings, parseWhereExpressionIncompleteNote)
		}
		if mvApplyExpressionIncomplete && warning != mvApplyExpressionIncompleteNote {
			budget.reserveMetadataStrings(1, mvApplyExpressionIncompleteNote)
			dataflowWarnings = append(dataflowWarnings, mvApplyExpressionIncompleteNote)
		}
	}

	dataSources, dataSourcePatterns, protectedSourceInventory := extractPortableSourceInventory(query, normalizedQuery, source.LexicalLets, budget, sourceInventoryContext{mapped: mappedSource, tokens: rawStream.GetAllTokens(), selectedTokens: rawTokens, selectors: selectors, scalarFunctionDecls: scalarFunctionDecls(usedTabularFunctions)})
	dataSources = removeUsedUDFSourceNames(dataSources, usedTabularFunctions, budget)
	if usedTabularFunctions != nil {
		for _, source := range usedTabularFunctions.scalar.formalSources {
			found := false
			for _, existing := range dataSources {
				budget.step()
				if existing == source {
					found = true
					break
				}
			}
			if !found {
				budget.reserveMetadataStrings(1, source)
				budget.reserveOutput(1)
				dataSources = append(dataSources, source)
			}
		}
		for _, pattern := range usedTabularFunctions.scalar.formalPatterns {
			found := false
			for _, existing := range dataSourcePatterns {
				budget.step()
				if existing == pattern {
					found = true
					break
				}
			}
			if !found {
				budget.reserveMetadataStrings(1, pattern)
				budget.reserveOutput(1)
				dataSourcePatterns = append(dataSourcePatterns, pattern)
			}
		}
	}
	if authenticatedRootSource != "" {
		dataSources = appendUnique(dataSources, authenticatedRootSource)
	}
	if searchCount > 0 && !protectedSourceInventory {
		dataSources = searchSources(extractor, budget)
	}
	// With authored wildcard sources, the native pipeline inventory contains
	// grammar placeholders. Keep the guarded authored/normalized inventory
	// instead of replacing it with those fabricated exact table names.
	budget.outputSize(len(conditions))
	budget.check()
	if len(allErrors) != 0 || len(lexerErrors.errors) != 0 || len(parserErrors.errors) != 0 {
		for i := range partitionPredicateCandidates {
			budget.step()
			partitionPredicateCandidates[i].contextIncomplete = true
		}
	}
	partitionPredicateScopes := extractPartitionPredicateScopes(partitionPredicateCandidates, mappedSource, extractor.partitionStageIDs, budget, source.DeclarationNames)
	mvApplyScopes := extractMvApplyPredicateScopes(mvApplyCandidates, extractor, source, budget)

	result = &ParseResult{
		Dataflow:                 dataflow,
		Warnings:                 dataflowWarnings,
		Conditions:               conditions,
		Expression:               expression,
		ExpressionFragments:      expressionFragments,
		ExpressionIncomplete:     expressionIncomplete,
		PartitionPredicateScopes: partitionPredicateScopes,
		MvApplyPredicateScopes:   mvApplyScopes,
		DataSources:              dataSources,
		DataSourcePatterns:       dataSourcePatterns,
		LetStatements:            letStatements,
		ComputedFields:           extractor.computedFields,
		ComputedExpressions:      extractor.computedExpressions,
		GroupByFields:            extractor.groupByFields,
		GroupByExpressions:       extractor.groupByExpressions,
		Aggregations:             extractor.aggregations,
		Pipelines:                extractor.pipelines,
		Commands:                 extractor.commands,
		ProjectedFields:          extractor.projectedFields,
		Joins:                    extractor.joins,
		Errors:                   allErrors,
	}
	if source.Binding != nil {
		source.Binding.finishResult(result)
		if source.Binding.path == "/" {
			if len(source.Binding.session.graph.Invocations) > 0 || bindingEnvironmentPublished(result, budget) {
				if result.Dataflow == nil {
					source.Binding.session.graph.Complete = false
				}
				result.BindingGraph = source.Binding.session.graph
			}
			finalizeDataflow(result, budget)
		}
	} else {
		finalizeDataflow(result, budget)
	}
	parseTreeComplete := len(lexerErrors.errors) == 0 && len(parserErrors.errors) == 0 && parser.GetCurrentToken() != nil && parser.GetCurrentToken().GetTokenType() == antlr.TokenEOF
	parameterStructuresWithheld := flagUnresolvedQueryParameterReferences(result, query, tree, normalization.typed, parseTreeComplete, rawStream.GetAllTokens(), budget)
	if budget != nil && budget.includeLetDeclarations && !source.OmitLetDeclarations && !parameterStructuresWithheld {
		result.LetDeclarations = extractLetDeclarations(letStatements, source.LexicalLets, budget)
	}
	return result
}

// flagUnresolvedQueryParameterReferences withholds semantic output whenever a
// declared query parameter is referenced. Without a schema, column-over-variable
// precedence cannot be resolved and publishing field ownership would be unsound.
func flagUnresolvedQueryParameterReferences(result *ParseResult, query string, normalizedTree antlr.Tree, typed *typedProtection, treeComplete bool, tokens []antlr.Token, budget *parseBudget) bool {
	if result == nil || !hasKQLDeclareKeywordCandidate(query, budget) {
		return false
	}
	parameters := make(map[string]bool)
	exactParameters := make(map[string]bool)
	malformedDelimiter := false
	// The raw stream includes hidden-channel comments and whitespace. Declaration
	// recognition is structural, so adjacency must be evaluated over parser-visible
	// tokens just as it is in the grammar and declaration stripping paths.
	visible := make([]antlr.Token, 0, len(tokens))
	if budget != nil {
		budget.reserveWork(len(tokens))
	}
	for _, token := range tokens {
		if budget != nil {
			budget.step()
		}
		if token.GetChannel() == antlr.TokenDefaultChannel {
			visible = append(visible, token)
		}
	}
	for i := 0; i+2 < len(visible); i++ {
		if budget != nil {
			budget.step()
		}
		if visible[i].GetTokenType() != KQLLexerDECLARE || visible[i+1].GetText() != "query_parameters" || visible[i+2].GetTokenType() != KQLLexerLPAREN {
			continue
		}
		depth, closing := 1, -1
		for j := i + 3; j < len(visible) && depth > 0; j++ {
			if budget != nil {
				budget.step()
			}
			switch visible[j].GetTokenType() {
			case KQLLexerLPAREN:
				depth++
			case KQLLexerRPAREN:
				depth--
				if depth == 0 {
					closing = j
				}
			}
			if depth > 0 && (visible[j].GetTokenType() == KQLLexerIDENTIFIER || visible[j].GetTokenType() == KQLLexerQUOTED_IDENTIFIER) && j+1 < len(visible) && visible[j+1].GetTokenType() == KQLLexerCOLON {
				name := strings.Trim(visible[j].GetText(), "[]")
				name = strings.Trim(name, "'\"")
				parameters[strings.ToLower(name)] = true
				exactParameters[name] = true
			}
		}
		if closing < 0 {
			continue
		}
		end := closing
		if end+1 < len(visible) && visible[end+1].GetTokenType() == KQLLexerSEMICOLON {
			end++
		} else if end+1 < len(visible) && visible[end+1].GetTokenType() != antlr.TokenEOF {
			malformedDelimiter = true
		}
		i = end
	}
	if len(parameters) == 0 && !malformedDelimiter {
		return false
	}
	used := malformedDelimiter || parseResultReferencesParameters(result, parameters, budget) || bindingGraphReferencesParameters(result.BindingGraph, parameters, exactParameters, budget)
	if !used && treeComplete && len(exactParameters) > 0 {
		used = normalizedInvokeArgumentsReferenceParameters(normalizedTree, typed, exactParameters, result.LetStatements, budget)
	}
	if !used {
		return false
	}
	message := "query parameter references are unresolved without input schema; affected semantic structures were withheld"
	result.Errors = appendTemporary(result.Errors, budget, message)
	result.Conditions, _ = conditionsWithoutParameters(result.Conditions, safeConditionIndexes(result.Expression, result.Conditions, parameters, budget), budget)
	clearConditionReferences(result.Conditions, budget)
	result.Expression = nil
	result.ExpressionFragments = nil
	result.ExpressionIncomplete = true
	// These root scopes reference stage IDs in Dataflow. With that graph
	// withheld, retaining them would publish dangling owners even if their local
	// predicates were independent of the parameter.
	result.PartitionPredicateScopes = nil
	result.MvApplyPredicateScopes = nil
	result.Dataflow = nil
	result.BindingGraph = nil
	result.LetStatements = nil
	result.LetDeclarations = nil
	result.ComputedFields = map[string]string{}
	result.ComputedExpressions = map[string]string{}
	result.GroupByFields = nil
	result.GroupByExpressions = nil
	result.Aggregations = nil
	// Pipeline indexes remain valid for retained independent conditions; this
	// structural inventory does not claim column ownership.
	result.Commands = nil
	result.ProjectedFields = nil
	result.Joins = nil
	return true
}

func conditionsWithoutParameters(conditions []Condition, safe map[int]bool, budget *parseBudget) ([]Condition, bool) {
	if budget != nil {
		budget.reserveWork(len(conditions))
		budget.reserveOutput(len(conditions))
	}
	filtered := make([]Condition, 0, len(conditions))
	removed := false
	for i, condition := range conditions {
		budget.step()
		if safe[i] {
			filtered = append(filtered, condition)
		} else {
			removed = true
		}
	}
	return filtered, removed
}

func safeConditionIndexes(expression *ConditionExpression, conditions []Condition, parameters map[string]bool, budget *parseBudget) map[int]bool {
	empty := func() map[int]bool {
		if budget != nil {
			budget.reserveMetadata(1, 0)
		}
		return make(map[int]bool)
	}
	for _, condition := range conditions {
		budget.step()
		if condition.Negated {
			// The legacy condition model does not retain enough authored NOT
			// grouping to prove standalone entailment, so keep none in this scope.
			return empty()
		}
	}
	var necessary func(*ConditionExpression) map[int]bool
	necessary = func(node *ConditionExpression) map[int]bool {
		if node == nil {
			return empty()
		}
		if budget != nil {
			budget.step()
		}
		if node.Operator == BooleanCondition {
			index := node.ConditionIndex
			if index < 0 || index >= len(conditions) || conditionReferencesParameters(conditions[index], parameters, budget) {
				return empty()
			}
			result := empty()
			if budget != nil {
				budget.reserveMetadata(1, 0)
			}
			result[index] = true
			return result
		}
		if node.Operator != BooleanAnd && node.Operator != BooleanOr || len(node.Children) == 0 {
			return empty()
		}
		result := necessary(node.Children[0])
		for _, child := range node.Children[1:] {
			budget.step()
			next := necessary(child)
			if node.Operator == BooleanAnd {
				for index := range next {
					if budget != nil {
						budget.step()
					}
					if !result[index] {
						if budget != nil {
							budget.reserveMetadata(1, 0)
						}
						result[index] = true
					}
				}
			} else {
				for index := range result {
					if budget != nil {
						budget.step()
					}
					if !next[index] {
						delete(result, index)
					}
				}
			}
		}
		return result
	}
	return necessary(expression)
}

func clearConditionReferences(conditions []Condition, budget *parseBudget) {
	for i := range conditions {
		budget.step()
		conditions[i].StageID = ""
		conditions[i].InputScopeID = ""
		conditions[i].FieldBinding = nil
		clearOperandReferences(conditions[i].RHS, budget)
	}
}

func clearOperandReferences(operand *Operand, budget *parseBudget) {
	budget.step()
	if operand == nil {
		return
	}
	operand.FieldBinding = nil
	for i := range operand.Items {
		clearOperandReferences(&operand.Items[i], budget)
	}
}

func parseResultReferencesParameters(result *ParseResult, parameters map[string]bool, budget *parseBudget) bool {
	if result == nil {
		return false
	}
	check := func(value string) bool { return expressionReferencesAnyParameter(value, parameters, budget) }
	scopeParameters := queryParameterLocalScope(parameters, result.LetStatements, budget)

	for _, scope := range result.PartitionPredicateScopes {
		budget.step()
		if queryParameterBodyReferences(scope.Body, scopeParameters, budget) {
			return true
		}
		if conditionsReferenceParameters(scope.Conditions, parameters, budget) || expressionTreeReferencesParameters(scope.Expression, parameters, budget) {
			return true
		}
		for _, expression := range scope.ExpressionFragments {
			budget.step()
			if expressionTreeReferencesParameters(expression, parameters, budget) {
				return true
			}
		}
	}
	for _, scope := range result.MvApplyPredicateScopes {
		budget.step()
		if mvApplyScopeReferencesParameters(scope, parameters, budget) {
			return true
		}
	}
	if expressionTreeReferencesParameters(result.Expression, parameters, budget) {
		return true
	}
	for _, expression := range result.ExpressionFragments {
		budget.step()
		if expressionTreeReferencesParameters(expression, parameters, budget) {
			return true
		}
	}
	if conditionsReferenceParameters(result.Conditions, parameters, budget) {
		return true
	}

	for _, expression := range result.ComputedExpressions {
		budget.step()
		if check(expression) {
			return true
		}
	}
	for _, expression := range result.GroupByExpressions {
		budget.step()
		if check(expression) {
			return true
		}
	}
	for _, field := range result.GroupByFields {
		budget.step()
		if parameters[strings.ToLower(field)] {
			return true
		}
	}
	for _, field := range result.ProjectedFields {
		budget.step()
		if parameters[strings.ToLower(field)] {
			if _, isDefinition := result.ComputedExpressions[field]; !isDefinition {
				return true
			}
		}
	}
	visibleLets := make([]LetStatement, 0, len(result.LetStatements))
	for _, statement := range result.LetStatements {
		budget.step()
		found, complete := functionExpressionReferencesParameters(statement.Expression, parameters, budget, visibleLets...)
		if found {
			return true
		}
		if !complete && check(statement.Expression) {
			return true
		}
		visibleLets = append(visibleLets, statement)
	}
	for _, aggregation := range result.Aggregations {
		budget.step()
		if parameters[strings.ToLower(aggregation.Field)] || check(aggregation.Function) {
			return true
		}
	}
	for _, join := range result.Joins {
		budget.step()
		// Join key names are parsed from Kusto's column-selector grammar
		// (`on ColumnName` or `$left.Column == $right.Column`), so matching a
		// declared parameter name here does not indicate a scalar reference.
		if join.Subsearch != nil && parseResultReferencesParameters(join.Subsearch, parameters, budget) {
			return true
		}
	}
	if result.Dataflow != nil {
		for _, stage := range result.Dataflow.Stages {
			budget.step()
			if (stage.Command == "mv-apply" && queryParameterMvApplyReferences(stage.Source, scopeParameters, budget)) || (stage.Command == "partition" && queryParameterPartitionReferences(stage.Source, scopeParameters, budget)) {
				return true
			}
		}
		for _, binding := range result.Dataflow.Bindings {
			budget.step()
			if check(binding.Expression) {
				return true
			}
		}
	}
	return false
}

func conditionsReferenceParameters(conditions []Condition, parameters map[string]bool, budget *parseBudget) bool {
	for _, condition := range conditions {
		budget.step()
		if conditionReferencesParameters(condition, parameters, budget) {
			return true
		}
	}
	return false
}

func conditionReferencesParameters(condition Condition, parameters map[string]bool, budget *parseBudget) bool {
	if budget != nil {
		budget.step()
	}
	if parameters[strings.ToLower(condition.Field)] || parameters[strings.ToLower(condition.ValueReference)] {
		return true
	}
	return condition.RHS != nil && expressionReferencesAnyParameter(condition.RHS.Source, parameters, budget)
}

func mvApplyScopeReferencesParameters(scope MvApplyPredicateScope, parameters map[string]bool, budget *parseBudget) bool {
	if conditionsReferenceParameters(scope.Conditions, parameters, budget) || expressionTreeReferencesParameters(scope.Expression, parameters, budget) {
		return true
	}
	for _, column := range scope.ExpandedColumns {
		budget.step()
		if expressionReferencesAnyParameter(column.Expression, parameters, budget) {
			return true
		}
	}
	for _, expression := range scope.ExpressionFragments {
		budget.step()
		if expressionTreeReferencesParameters(expression, parameters, budget) {
			return true
		}
	}
	for _, stage := range scope.Stages {
		budget.step()
		if mvApplyStageReferencesParameters(stage, parameters, budget) {
			return true
		}
	}
	for _, nested := range scope.Scopes {
		budget.step()
		if mvApplyScopeReferencesParameters(nested, parameters, budget) {
			return true
		}
	}
	return false
}

func mvApplyStageReferencesParameters(stage MvApplyLocalStage, parameters map[string]bool, budget *parseBudget) bool {
	if stage.Source == "" || len(parameters) == 0 {
		return false
	}
	switch strings.ToLower(stage.Command) {
	case "project-away", "project-keep", "project-reorder", "project-rename":
		// These commands consume field selectors and rename mappings, not scalar
		// expressions, so matching a parameter-shaped column name is insufficient.
		return false
	}
	if budget != nil {
		budget.reserveWork(len(stage.Source))
	}
	lexer := NewKQLLexer(antlr.NewInputStream(stage.Source))
	lexer.RemoveErrorListeners()
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	stream.Fill()
	tokens := stream.GetAllTokens()
	if budget != nil {
		budget.reserveWork(len(tokens))
	}
	visible := make([]antlr.Token, 0, len(tokens))
	for _, token := range tokens {
		if budget != nil {
			budget.step()
		}
		if token.GetChannel() == antlr.TokenDefaultChannel {
			visible = append(visible, token)
		}
	}
	for i, token := range visible {
		if budget != nil {
			budget.step()
		}
		if token.GetTokenType() != KQLLexerIDENTIFIER && token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
			continue
		}
		name := strings.Trim(strings.Trim(token.GetText(), "[]"), "'\"")
		if !parameters[strings.ToLower(name)] {
			continue
		}
		// A dotted member name is a property selector, not a scalar variable
		// reference (`Payload.p`). Quoted bracket keys are string tokens and
		// therefore never reach this identifier branch.
		if i > 0 && visible[i-1].GetTokenType() == KQLLexerDOT {
			continue
		}
		if strings.HasPrefix(token.GetText(), "['") || strings.HasPrefix(token.GetText(), "[\"") {
			// Bracket-quoted names are valid escaped identifiers when used as
			// values, but are literal property keys after a receiver (Payload['p']).
			// The lexer preserves each complete bracket-quoted form as one token.
			if i > 0 && (visible[i-1].GetTokenType() == KQLLexerIDENTIFIER || visible[i-1].GetTokenType() == KQLLexerQUOTED_IDENTIFIER || visible[i-1].GetTokenType() == KQLLexerRPAREN || visible[i-1].GetTokenType() == KQLLexerRBRACKET) {
				continue
			}
		}
		// In assignment-bearing local stages, the name immediately before a
		// single '=' defines the output column. Its RHS remains scanned as a
		// reference-bearing expression.
		if i+1 < len(visible) && visible[i+1].GetTokenType() == KQLLexerASSIGN {
			continue
		}
		return true
	}
	return false
}

func expressionTreeReferencesParameters(expression *ConditionExpression, parameters map[string]bool, budget *parseBudget) bool {
	if expression == nil {
		return false
	}
	if budget != nil {
		budget.step()
	}
	if expression.Scalar != nil && expressionReferencesAnyParameter(expression.Scalar.Text, parameters, budget) {
		return true
	}
	for _, child := range expression.Children {
		budget.step()
		if expressionTreeReferencesParameters(child, parameters, budget) {
			return true
		}
	}
	return false
}

func expressionReferencesAnyParameter(expression string, parameters map[string]bool, budget *parseBudget) bool {
	if expression == "" || len(parameters) == 0 {
		return false
	}
	if budget != nil {
		budget.reserveWork(len(expression))
	}
	lexer := NewKQLLexer(antlr.NewInputStream(expression))
	lexer.RemoveErrorListeners()
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	stream.Fill()
	previousDefaultType := antlr.TokenInvalidType
	for _, token := range stream.GetAllTokens() {
		if budget != nil {
			budget.step()
		}
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if token.GetTokenType() != KQLLexerIDENTIFIER && token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
			previousDefaultType = token.GetTokenType()
			continue
		}
		name := strings.Trim(strings.Trim(token.GetText(), "[]"), "'\"")
		if previousDefaultType != KQLLexerDOT && previousDefaultType != KQLLexerQUESTIONDOT && parameters[strings.ToLower(name)] {
			return true
		}
		previousDefaultType = token.GetTokenType()
	}
	return false
}

func looksLikeFunctionExpression(expression string) bool {
	return strings.Contains(expression, "{") && strings.Contains(expression, "}")
}

// Function let bodies need lexical binding: a formal named p shadows a query
// parameter p inside the body, while a free p remains a query-parameter use.
// A complete parse of the normalized function expression is used with typed
// source provenance for rewritten selectors. Unsupported forms fall back to
// the conservative token scan at the call site.
func functionExpressionReferencesParameters(expression string, parameters map[string]bool, budget *parseBudget, lexicalLets ...LetStatement) (bool, bool) {
	if !looksLikeFunctionExpression(expression) || len(parameters) == 0 {
		return false, false
	}
	metadata := newKQLNormalizationMetadata(expression, budget)
	normalizedExpression := normalizeBudgetedMetadata(expression, false, budget, metadata)
	const wrapperPrefix = "let __query_parameter_probe="
	query := wrapperPrefix + normalizedExpression + "; T"
	typed := shiftTypedProtection(metadata.typed, len(wrapperPrefix), budget)
	if budget != nil {
		budget.reserveWork(len(query))
	}
	lexerErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	stream := preflight(query, budget, false, lexerErrors)
	if len(lexerErrors.errors) != 0 {
		return false, false
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parseErrors := &errorListener{DefaultErrorListener: antlr.NewDefaultErrorListener(), budget: budget}
	parser.AddErrorListener(parseErrors)
	tree := parser.Query()
	if len(parseErrors.errors) != 0 || parser.GetCurrentToken() == nil || parser.GetCurrentToken().GetTokenType() != antlr.TokenEOF {
		return false, false
	}
	shadowed := make(map[string]bool, len(lexicalLets))
	if budget != nil {
		budget.reserveMetadata(len(lexicalLets), 0)
	}
	for _, statement := range lexicalLets {
		if budget != nil {
			budget.step()
		}
		shadowed[statement.Name] = true
	}
	walker := invokeParameterReferenceWalker{parameters: parameters, shadowed: shadowed, typed: typed, budget: budget}
	return walker.functionBodyReferences(tree), true
}

func shiftTypedProtection(source *typedProtection, offset int, budget *parseBudget) *typedProtection {
	if source == nil || len(source.starts) == 0 {
		return source
	}
	if budget != nil {
		budget.reserveWork(len(source.starts))
	}
	shifted := *source
	shifted.starts = make([]int, len(source.starts))
	shifted.byStart = make(map[int]letOrigin, len(source.byStart))
	shifted.markerByStart = make(map[int]string, len(source.markerByStart))
	for i, start := range source.starts {
		if budget != nil {
			budget.step()
		}
		shifted.starts[i] = start + offset
		if origin, ok := source.byStart[start]; ok {
			shifted.byStart[start+offset] = origin
		}
		if marker, ok := source.markerByStart[start]; ok {
			shifted.markerByStart[start+offset] = marker
		}
	}
	return &shifted
}

// EnterJoinOperator extracts join metadata and recursively parses the right side
func (e *conditionExtractor) EnterJoinOperator(ctx *JoinOperatorContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	e.commands = append(e.commands, "join")

	info := JoinInfo{
		Type:      "innerunique", // KQL default
		PipeStage: e.currentStage,
	}

	// Extract join kind (e.g., kind=inner, kind=leftouter)
	if ctx.JoinKind() != nil {
		kindCtx := ctx.JoinKind()
		if kindCtx.JoinFlavor() != nil {
			info.Type = strings.ToLower(kindCtx.JoinFlavor().GetText())
		}
	}

	// Publish key roles only when the entire ON condition is a recognized
	// conjunction. Generic expression fallbacks must not certify partial keys.
	if keys, ok := collectJoinConditionKeys(ctx.JoinCondition(), e.budget, e.joinKeyIdentity); ok && joinConditionSyntaxIntact(ctx.JoinCondition(), e.budget) {
		info.JoinFields, info.LeftFields, info.RightFields = keys.common, keys.left, keys.right
	} else {
		const diagnostic = "join condition key roles are unsupported; no complete join metadata can be published"
		e.budget.reserveMetadataStrings(1, diagnostic)
		e.errors = append(e.errors, diagnostic)
	}

	// Extract right-side table or subquery
	if ctx.TableName() != nil && ctx.LPAREN() == nil {
		// Simple table reference: join kind=inner TableName on field
		info.RightTable = ctx.TableName().GetText()
	} else if ctx.TabularExpression() != nil {
		// Subquery: join kind=inner (SubQuery | where ...) on field
		subsource, ok := e.extractTabularExpressionSource(ctx.TabularExpression())
		if !ok || subsource.Authored == "" {
			sourceAbort("join child has no authored owner")
		}
		info.Subsearch = extractConditionsSource(subsource, e.budget)
		info.ExposedFields = deriveExposedFields(info.Subsearch, info.Type, e.budget)
	}

	e.joins = append(e.joins, info)

	// Increment inSubquery so the tree walker skips conditions inside the join's right side
	// (they are already captured via recursive ExtractConditions in the Subsearch field)
	if ctx.TabularExpression() != nil {
		e.inSubquery++
	}
}

func (e *conditionExtractor) extractTabularExpressionSource(ctx ITabularExpressionContext) (kqlExtractionSource, bool) {
	if ctx == nil {
		return kqlExtractionSource{}, false
	}
	if e.sourceOwners == nil {
		sourceAbort("missing source owners for child")
	}
	if child, ok := e.sourceOwners.childSource(ctx, e.budget); ok {
		if e.typed != nil {
			reinserted, inherited := e.typed.reinsert(ctx)
			child.Inherited = inherited
			if len(inherited) != 0 {
				if child.Mapped.Text != kqlSourceText(ctx, e.budget) {
					sourceAbort("child typed reinsertion input mismatch")
				}
				positions := newKQLRuneByteIndex(child.Mapped.Text, e.budget)
				recorder := &kqlEditSink{Source: child.Mapped, Budget: e.budget}
				start, stop := ctx.GetStart().GetStart(), ctx.GetStop().GetStop()
				for i := sort.SearchInts(e.typed.starts, start); i < len(e.typed.starts) && e.typed.starts[i] <= stop; i++ {
					marker := e.typed.markerByStart[e.typed.starts[i]]
					if marker == "" {
						continue
					}
					relative := e.typed.starts[i] - start
					if relative < 0 || relative >= len(positions) {
						sourceAbort("child typed reinsertion offset invalid")
					}
					recordKQLInsertion(recorder, positions[relative], marker+" ", "")
				}
				finishKQLRecorded(child.Mapped.Text, reinserted, recorder)
			}
		}
		// Retain the outer lexical inventory using authored byte coordinates.
		// Child-local aliases are rescanned locally; only bindings already in
		// scope at the child boundary must cross this recursive extraction.
		if e.sourceSelectors != nil {
			id, exists := e.sourceOwners.ownerFor(ctx, "query", e.budget)
			if !exists {
				sourceAbort("child aliases have no authored owner")
			}
			span := e.sourceOwners.source.Occurrences[id].Span
			child.SourceAliases = inheritedSourceAliases(e.sourceSelectors.aliases, span, e.budget)
		}
		if e.bindingContext != nil {
			context := *e.bindingContext
			id := e.sourceOwners.Queries[ctx]
			context.base += e.sourceOwners.source.Occurrences[id].Span.Start
			context.path = strings.TrimSuffix(context.path, "/") + fmt.Sprintf("/joins/%d", len(e.joins))
			context.session.registerChildResult(e.bindingContext.path, context.path, context.base, len(child.Authored))
			child.Binding = &context
		}
		child.DeclarationNames = e.declarationNames
		child.LexicalLets = e.letNames
		child.AmbiguousLets = e.ambiguousLets
		return child, true
	}
	return kqlExtractionSource{}, false
}

// ExitJoinOperator decrements subquery depth when leaving a join with a subquery
func (e *conditionExtractor) ExitJoinOperator(ctx *JoinOperatorContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	if ctx.TabularExpression() != nil {
		e.inSubquery--
	}
}

// EnterLookupOperator marks a lookup's right side: a dimension table whose
// filters select its own rows, not rows of the enclosing pipeline.
func (e *conditionExtractor) EnterLookupOperator(*LookupOperatorContext) {
	e.inLookup++
}

// ExitLookupOperator leaves a lookup.
func (e *conditionExtractor) ExitLookupOperator(*LookupOperatorContext) {
	e.inLookup--
}

// extractTabularExpressionText extracts the original query text for a tabular expression
func (e *conditionExtractor) extractTabularExpressionText(ctx ITabularExpressionContext) string {
	text, _ := e.extractTabularExpressionWithOrigins(ctx)
	return text
}

func (e *conditionExtractor) extractTabularExpressionWithOrigins(ctx ITabularExpressionContext) (string, map[string]letOrigin) {
	if ctx == nil {
		return "", nil
	}
	// Token offsets are runes. Prefer the normalized query for both production
	// and synthetic contexts so a missing token stream does not drop text.
	if start, stop := ctx.GetStart(), ctx.GetStop(); start != nil && stop != nil {
		positions := searchRuneBytes(e.originalQuery, e.budget)
		if start.GetStart() >= 0 && stop.GetStop() >= start.GetStart() && stop.GetStop()+1 < len(positions) {
			text := e.originalQuery[positions[start.GetStart()]:positions[stop.GetStop()+1]]
			var inherited map[string]letOrigin
			if e.typed != nil {
				text, inherited = e.typed.reinsert(ctx)
			}
			if e.membership != nil {
				return e.membership.originalSubquery(text, e.budget), inherited
			}
			return text, inherited
		}
	}
	return kqlSourceText(ctx, e.budget), nil
}

// ClassifyFieldProvenance determines where a field originates relative to joins in the result.
// Field names use Kusto's case-sensitive column identity. Unknown schemas,
// collisions, malformed graphs and unsupported transformations are ambiguous.
func ClassifyFieldProvenance(result *ParseResult, field string) FieldProvenance {
	return classifyJoinField(result, field)
}

// EnterTabularOperator records the stage of the operator, which pipelines
// nested in it, such as union inputs, are fed into.
func (e *conditionExtractor) EnterTabularOperator(ctx *TabularOperatorContext) {
	if e.inSearch > 0 {
		return
	}
	if e.dataflowOperators == nil {
		e.dataflowOperators = make(map[*TabularOperatorContext]dataflowOperatorInfo)
	}
	if e.ownsDataflow(ctx) {
		e.dataflowOperators[ctx] = dataflowOperatorInfo{PipeStage: e.currentStage, Pipeline: e.currentPipeline()}
	}
	e.operatorStages = append(e.operatorStages, e.currentStage)
}

// ExitTabularOperator increments the stage counter after processing each operator
func (e *conditionExtractor) ExitTabularOperator(ctx *TabularOperatorContext) {
	if e.inSearch > 0 {
		return
	}
	e.operatorStages = e.operatorStages[:len(e.operatorStages)-1]
	// find's inline project is parsed via an injected pipe, but both parser
	// operators have the same authored find owner. Its projection metadata is
	// still collected; it must not advance authored ordinals/operator counts.
	if ctx.ProjectOperator() != nil && e.sourceOwners != nil {
		e.budget.step()
		if owner, ok := e.sourceOwners.Stages[ctx]; ok && e.sourceOwners.source.Occurrences[owner].Command == "find" {
			return
		}
	}
	e.currentStage++
	if pipeline := e.currentPipeline(); pipeline >= 0 {
		e.pipelines[pipeline].Operators++
	}
}

// EnterTabularExpression starts a pipeline: the query, or one nested in the
// current pipeline.
func (e *conditionExtractor) EnterTabularExpression(ctx *TabularExpressionContext) {
	if e.inSearch > 0 {
		return
	}
	operator := "subquery"
	switch ctx.GetParent().(type) {
	case *QueryContext, *TabularSourceContext, *MaterializeExpressionContext:
		operator = ""
	case *UnionTableContext:
		operator = "union"
	case *JoinOperatorContext:
		operator = "join"
	case *LookupOperatorContext:
		operator = "lookup"
	}
	source, effectiveSource := "", ""
	if ctx.TabularSource() != nil && ctx.TabularSource().TableName() != nil {
		source = e.authoredPipelineSource(ctx.TabularSource().TableName())
		effectiveSource = ctx.TabularSource().TableName().GetText()
	}
	if input := ctx.TabularSource(); input != nil && len(input.AllPostfixOperator()) > 0 {
		source = e.authoredPipelineSource(input)
		effectiveSource = ""
	}
	e.pushPipeline(operator, source, effectiveSource)
	if e.dataflowPipelines == nil {
		e.dataflowPipelines = make(map[*TabularExpressionContext]int)
	}
	e.dataflowPipelines[ctx] = e.currentPipeline()
	if ctx.ImplicitInputOperators() != nil {
		if e.implicitInputStages == nil {
			e.implicitInputStages = make(map[*TabularExpressionContext]int)
		}
		e.budget.reserveWork(1)
		e.implicitInputStages[ctx] = e.currentStage
		e.currentStage = 0
		// Preserve the conservative flat-condition contract: branch predicates
		// are scoped to separate rowsets, while native stages remain inventoried.
		e.inSubquery++
	}
	e.enterDataflowOwner(ctx)
	if _, ok := ctx.GetParent().(*QueryContext); ok {
		e.queryPipeline = e.currentPipeline()
	}
}

// ExitTabularExpression ends the current pipeline.
func (e *conditionExtractor) ExitTabularExpression(ctx *TabularExpressionContext) {
	if e.inSearch > 0 {
		return
	}
	e.leaveDataflowOwner()
	if stage, implicit := e.implicitInputStages[ctx]; implicit {
		e.currentStage = stage
		e.inSubquery--
	}
	e.pipelineStack = e.pipelineStack[:len(e.pipelineStack)-1]
}

// EnterUnionTable records a union input that names a table as a pipeline
// without operators; a parenthesized input starts its own pipeline.
func (e *conditionExtractor) EnterUnionTable(ctx *UnionTableContext) {
	if e.inSearch > 0 {
		return
	}
	if ctx.TableName() != nil {
		source := e.authoredPipelineSource(ctx.TableName())
		if len(ctx.AllPostfixOperator()) > 0 {
			source = e.authoredPipelineSource(ctx)
		}
		e.pushPipeline("union", source, ctx.TableName().GetText())
		if e.dataflowUnionTables == nil {
			e.dataflowUnionTables = make(map[*UnionTableContext]int)
		}
		e.budget.reserveMetadata(1, 0)
		e.dataflowUnionTables[ctx] = e.currentPipeline()
		if len(ctx.AllPostfixOperator()) == 0 && e.isAuthoredAsSource(ctx.TableName()) {
			if e.sourceAliasPipelines == nil {
				e.sourceAliasPipelines = make(map[int]bool)
			}
			e.budget.reserveMetadata(1, 0)
			e.sourceAliasPipelines[e.currentPipeline()] = true
		}
		e.pipelineStack = e.pipelineStack[:len(e.pipelineStack)-1]
	}
}

// isAuthoredAsSource authenticates a named source's identity and lexical byte
// position before classifying it as an unresolved pipeline alias.
func (e *conditionExtractor) isAuthoredAsSource(ctx antlr.ParserRuleContext) bool {
	if e.sourceSelectors == nil || ctx == nil {
		return false
	}
	if span, valid := e.sourceOwners.contextSpan(ctx); valid {
		if origin, exact := e.sourceOwners.authoredOrigin(span, e.budget); exact {
			text := e.sourceOwners.source.Original[origin.Start:origin.End]
			end, alias := e.sourceSelectors.aliasSelector(text, origin.Start)
			return alias && end == len(text)
		}
	}
	return false
}

// authoredPipelineSource accepts only the mapped occurrence of a named source.
// Generated table placeholders have no authored occurrence and remain empty;
// a same-spelled table explicitly present in the input is retained.
func (e *conditionExtractor) authoredPipelineSource(ctx antlr.ParserRuleContext) string {
	e.budget.step()
	if ctx == nil || e.sourceOwners == nil {
		return ""
	}
	source, ok := e.sourceOwners.authoredContext(ctx, e.budget)
	if !ok {
		return ""
	}
	// A generated table token can map to the entire authored operator that
	// required it. Ownership alone does not make that operator a named input.
	if source != ctx.GetText() && (strings.HasPrefix(strings.TrimSpace(source), "|") || isKQLLeadingOperator(source, 0, len(source))) {
		return ""
	}
	// Deleting a wildcard can leave the surviving table token narrower than
	// its authored selector. Restore only a verified containing occurrence.
	if selectors := e.sourceSelectors; selectors != nil && selectors.original == e.sourceOwners.source.Original {
		if span, valid := e.sourceOwners.contextSpan(ctx); valid {
			if origin, owned := e.sourceOwners.authoredOrigin(span, e.budget); owned {
				source = selectors.fullSourceSelector(origin, source)
			}
		}
	}
	e.budget.reserveMetadataStrings(1, source)
	return source
}

func (e *conditionExtractor) pushPipeline(operator, source, effectiveSource string) {
	// A synthetic or expression input has no effective physical source either.
	// Actual named inputs retain the native inventory spelling independently
	// of graph text (for example, workbook template replacement tables).
	if source == "" {
		effectiveSource = ""
	}
	e.budget.reserveMetadataStrings(1, effectiveSource)
	e.inventorySources = append(e.inventorySources, effectiveSource)
	// A source feeds its pipeline before the first operator; other nested
	// pipelines feed the operator that contains them.
	stage := e.currentStage
	if n := len(e.operatorStages); operator != "" && n > 0 {
		stage = e.operatorStages[n-1]
	}
	e.pipelines = append(e.pipelines, Pipeline{Parent: e.currentPipeline(), Operator: operator, PipeStage: stage, Source: source})
	e.pipelineStack = append(e.pipelineStack, len(e.pipelines)-1)
}

// currentPipeline is the innermost pipeline at the current tree position, or
// -1 outside any.
func (e *conditionExtractor) currentPipeline() int {
	if len(e.pipelineStack) == 0 {
		return -1
	}
	return e.pipelineStack[len(e.pipelineStack)-1]
}

// EnterFunctionCall balances every function entry, including predicate calls.
// Predicate leaves are emitted at their containing filter comparison instead.
func (e *conditionExtractor) EnterFunctionCall(ctx *FunctionCallContext) {
	e.inFunctionCall++
}

// ExitFunctionCall tracks when we exit a function call
func (e *conditionExtractor) ExitFunctionCall(ctx *FunctionCallContext) {
	e.inFunctionCall--
}

// EnterLetStatement tracks computed fields from let statements
func (e *conditionExtractor) EnterLetStatement(*LetStatementContext) {}

// EnterAggregationItem tracks computed fields from summarize aggregation aliases.
// e.g., summarize FailedAttempts=count() registers "failedattempts" as computed.
// This prevents post-aggregation filters (| where FailedAttempts > 5) from being
// treated as required raw data fields in test validation.
type aggregateListProgress struct {
	next    int
	results bool
}

func (e *conditionExtractor) EnterAggregationList(ctx *AggregationListContext) {
	if e.inSearch > 0 || e.inSubquery > 0 || len(e.dataflowFrames) == 0 || e.dataflowFrames[len(e.dataflowFrames)-1].ExternalChild {
		return
	}
	if e.aggregateLists == nil {
		e.budget.reserveWork(1)
		e.aggregateLists = make(map[antlr.Tree]*aggregateListProgress)
	}
	state := &aggregateListProgress{}
	for _, child := range ctx.GetChildren() {
		e.budget.step()
		if item, ok := child.(IAggregationItemContext); ok && resultAggregate(item, e.budget) {
			state.results = true
		}
	}
	e.budget.reserveWork(1)
	e.aggregateLists[ctx] = state
}

func (e *conditionExtractor) EnterAggregationItem(ctx *AggregationItemContext) {
	if e.inSearch > 0 || e.inSubquery > 0 {
		return
	}
	state := e.aggregateLists[ctx.GetParent()]
	ordinal := 0
	if state != nil {
		ordinal = state.next
		state.next++
	}
	owned := e.ownsDataflow(ctx)
	// Empty-name stages containing the new carriers retain detached call records,
	// while legacy-only empty stages keep their existing suppression boundary.
	if !owned && (state == nil || !state.results) {
		return
	}

	// Two grammar forms:
	//   identifier ASSIGN aggregationFunction   (e.g., EventCount = count())
	//   aggregationFunction AS identifier        (e.g., count() as EventCount)
	alias := ""
	if ctx.ColumnName() != nil && (ctx.ASSIGN() != nil || ctx.AS() != nil) {
		alias = e.authoredIdentifier(ctx.ColumnName())
		sourceField := ""
		if ctx.AggregationFunction() != nil {
			sourceField = aggregationFunctionText(ctx.AggregationFunction())
		}
		if owned {
			e.computedFields[alias] = sourceField
		}
	}

	if e.inSubquery > 0 {
		return
	}
	aggregation := newAggregation(ctx.AggregationFunction(), alias, e.currentStage, e.budget, e)
	aggregation.Pipeline = e.currentPipeline()
	if resultAggregate(ctx, e.budget) {
		expression, ok := e.sourceOwners.authoredContext(ctx.AggregationFunction(), e.budget)
		if !ok {
			sourceAbort("aggregate result lacks authored expression")
		}
		e.budget.reserveMetadataStrings(1, expression)
		aggregation.Result = &AggregationResult{CallOrdinal: ordinal, Expression: expression}
		if ctx.AggregationNameList() != nil {
			aggregation.Column = ""
		}
	}
	// The summary owns the decoded input identity and generated output name.
	// The dataflow pairing temporary does not retain a second summary.
	e.budget.reserveMetadataStrings(0, aggregation.Field)
	if alias == "" {
		e.budget.reserveMetadataStrings(0, aggregation.Column)
	}
	e.budget.reserveOutput(1)
	e.aggregations = append(e.aggregations, aggregation)
	e.aggregationContexts = append(e.aggregationContexts, ctx)
}

func aggregationFunctionText(ctx IAggregationFunctionContext) string {
	if ctx == nil || ctx.FunctionCall() == nil {
		return ""
	}
	return ctx.FunctionCall().GetText()
}

// newAggregation describes one summarize aggregation and the column it outputs.
func newAggregation(ctx IAggregationFunctionContext, alias string, stage int, budget *parseBudget, owner *conditionExtractor) Aggregation {
	aggregation := Aggregation{Column: alias, PipeStage: stage}
	if ctx == nil || ctx.FunctionCall() == nil {
		return aggregation
	}
	call := ctx.FunctionCall()
	if call.QUOTED_IDENTIFIER() != nil {
		// Preserve the local call and explicit alias without builtin naming
		// or schema inference for an opaque quoted function.
		aggregation.Function = functionCallBindingName(call, budget)
		return aggregation
	}
	if call.Identifier() == nil {
		return aggregation
	}
	aggregation.Function = call.Identifier().GetText()
	// normalizeQuery rewrites make_set and make_list to their legacy spellings.
	switch aggregation.Function {
	case "makeset":
		aggregation.Function = "make_set"
	case "makelist":
		aggregation.Function = "make_list"
	}
	if identifier := call.Identifier().IDENTIFIER(); aggregation.Function == "take_any" && identifier != nil {
		token := identifier.GetSymbol()
		budget.reserveWork(token.GetStop() - token.GetStart() + 1)
		if token.GetText() == "take_any" {
			if argument, valid := takeAnySingleArgument(call.ArgumentList(), budget); valid {
				aggregation.Field = owner.aggregateFieldIdentity(argument.Expression(), budget)
			}
		}
	}
	if call.ArgumentList() != nil {
		if arguments := call.ArgumentList().AllArgument(); len(arguments) > 0 && arguments[0].ASSIGN() == nil && arguments[0].Expression() != nil {
			aggregation.Field = owner.aggregateFieldIdentity(arguments[0].Expression(), budget)
		}
	}
	if aggregation.Column == "" {
		// Function symbols are case-sensitive. A differently cased name is
		// not a builtin and its generated result schema is unavailable here.
		// Preserve the call identity without publishing a fabricated output.
		budget.reserveWork(len(aggregation.Function))
		if aggregation.Function != strings.ToLower(aggregation.Function) {
			return aggregation
		}
		if prefix, name, handled, known := owner.documentedAggregateOutput(call, budget); handled && known {
			if prefix == "" {
				budget.reserveWork(len(name))
				aggregation.Column = name
			} else {
				budget.reserveWork(len(prefix) + len(name) + 1)
				aggregation.Column = prefix + "_" + name
			}
			return aggregation
		}
		function := aggregation.Function
		if function == "make_bag" {
			if owner.makeBagDirectOutput(call, budget) {
				function = "bag"
			}
		}
		// Charge construction work before the temporary output-name allocation.
		budget.reserveWork(len(function) + len(aggregation.Field) + 1)
		aggregation.Column = defaultAggregationColumn(function, aggregation.Field)
	}
	return aggregation
}

// aggregateResultName distinguishes an unnamed expression from a name whose
// spelling requires schema/function metadata absent from this graph.
type aggregateResultNameKind uint8

const (
	aggregateNameUnknown aggregateResultNameKind = iota
	aggregateNameKnown
	aggregateNameUnnamed
)

// documentedAggregateOutput shares eligibility and typed naming between legacy
// summaries and the whole-summarize preflight. Empty prefix means FirstArgument.
// Unknown names retain their legacy summary but must not claim a graph binding.
func (e *conditionExtractor) documentedAggregateOutput(call IFunctionCallContext, budget *parseBudget) (prefix, name string, handled, known bool) {
	if call == nil || call.Identifier() == nil || call.Identifier().IDENTIFIER() == nil {
		return
	}
	token := call.Identifier().IDENTIFIER().GetSymbol()
	budget.reserveWork(token.GetStop() - token.GetStart() + 1)
	function := token.GetText()
	min, max := 1, 1
	switch function {
	case "buildschema":
		prefix = "schema"
	case "make_list_if":
		prefix = "list"
		min, max = 2, 3
	case "make_set_if":
		prefix = "set"
		min, max = 2, 3
	case "make_bag_if":
		prefix = "bag"
		min, max = 2, 3
	case "make_list_with_nulls":
		prefix = "list"
	case "tdigest_merge", "merge_tdigest":
		prefix = "merge_tdigests"
	case "binary_all_and", "binary_all_or", "binary_all_xor":
	case "take_any":
		handled = true
		argument, valid := takeAnySingleArgument(call.ArgumentList(), budget)
		if !valid {
			return
		}
		if argument.ASSIGN() != nil {
			authored, owned := namedArgumentSource(argument, e.sourceOwners, budget)
			if !owned {
				sourceAbort("named argument declaration source ownership unavailable")
			}
			name = authored
			if strings.HasPrefix(authored, "[") {
				var valid bool
				name, valid = decodedColumnName(authored, budget)
				if !valid {
					sourceAbort("invalid quoted named argument declaration")
				}
			}
			known = name != ""
			return
		}
		var kind aggregateResultNameKind
		name, kind = e.aggregateExpressionResultName(argument.Expression(), budget)
		switch kind {
		case aggregateNameKnown:
			known = name != ""
		case aggregateNameUnnamed:
			name = "any_arg0"
			known = true
		}
		return
	case "take_anyif":
		min, max = 2, 2
	default:
		return
	}
	handled = true
	first, valid := aggregatePositionalFirst(call.ArgumentList(), min, max, budget)
	if !valid {
		return
	}
	name, kind := e.aggregateExpressionResultName(first, budget)
	known = kind == aggregateNameKnown || prefix != "" && kind == aggregateNameUnnamed
	if prefix == "" && name == "" {
		known = false
	}
	return
}

// take_any's one tuple column can come from a positional expression or an
// inner named expression. A typed star or any additional argument stays opaque.
func takeAnySingleArgument(list IArgumentListContext, budget *parseBudget) (IArgumentContext, bool) {
	if list == nil {
		return nil, false
	}
	var first IArgumentContext
	for _, child := range list.GetChildren() {
		budget.step()
		argument, ok := child.(IArgumentContext)
		if !ok {
			continue
		}
		if first != nil || argument.Expression() == nil || argument.ASSIGN() != nil && argument.Identifier() == nil && argument.QUOTED_IDENTIFIER() == nil {
			return nil, false
		}
		if standaloneAggregateWildcard(argument, budget) {
			return nil, false
		}
		first = argument
	}
	return first, first != nil
}

// Inspect typed children directly; generated AllArgument would allocate a list
// even for the preflight that only needs arity and the first expression.
func aggregatePositionalFirst(list IArgumentListContext, min, max int, budget *parseBudget) (IExpressionContext, bool) {
	if list == nil {
		return nil, false
	}
	var first IExpressionContext
	count := 0
	for _, child := range list.GetChildren() {
		budget.step()
		argument, ok := child.(IArgumentContext)
		if !ok {
			continue
		}
		count++
		if count > max || argument.ASSIGN() != nil || argument.Expression() == nil {
			return nil, false
		}
		if count == 1 {
			first = argument.Expression()
		}
	}
	return first, count >= min
}

func (e *conditionExtractor) aggregateExpressionResultName(tree antlr.Tree, budget *parseBudget) (string, aggregateResultNameKind) {
	for tree != nil {
		budget.step()
		// Match an entire transformed occurrence, not merely an origin somewhere
		// inside arithmetic. A scalar let remains an authored NameReference even
		// when normalization replaces it with a literal or parenthesized expression.
		if ctx, ok := tree.(antlr.ParserRuleContext); ok && e.typed != nil && ctx.GetStart() != nil && ctx.GetStop() != nil {
			if origin, present := e.typed.byStart[ctx.GetStart().GetStart()]; present {
				budget.reserveWork(len(origin.normalized))
				if utf8.RuneCountInString(origin.normalized) == ctx.GetStop().GetStop()-ctx.GetStart().GetStart()+1 {
					if origin.bracketReference || origin.opaqueReference {
						return "", aggregateNameUnknown
					}
					if origin.binding != "" {
						return origin.binding, aggregateNameKnown
					}
					if origin.referenceValue != "" {
						return origin.referenceValue, aggregateNameKnown
					}
				}
			}
		}
		switch ctx := tree.(type) {
		case ILiteralContext:
			return "", aggregateNameUnnamed
		case IIdentifierContext:
			budget.reserveWork(ctx.GetStop().GetStop() - ctx.GetStart().GetStart() + 1)
			text := ctx.GetText()
			if numericToken.MatchString(text) || text == "true" || text == "false" {
				return "", aggregateNameUnnamed
			}
			return e.authoredIdentifier(ctx), aggregateNameKnown
		case IPrimaryExpressionContext:
			if ctx.QUOTED_IDENTIFIER() != nil {
				return e.authoredIdentifier(ctx), aggregateNameKnown
			}
		case IPostfixExpressionContext:
			for _, child := range ctx.GetChildren() {
				budget.step()
				if _, postfix := child.(IPostfixOperatorContext); postfix {
					return "", aggregateNameUnknown
				}
			}
		case IFunctionCallContext:
			if builtin := ctx.BuiltinFunction(); builtin != nil {
				if builtin.BAG_PACK() != nil || builtin.PACK() != nil || builtin.PACK_ALL() != nil {
					return "", aggregateNameUnnamed
				}
				return "", aggregateNameUnknown
			}
			if ctx.Identifier() == nil || ctx.Identifier().IDENTIFIER() == nil {
				return "", aggregateNameUnknown
			}
			token := ctx.Identifier().IDENTIFIER().GetSymbol()
			budget.reserveWork(token.GetStop() - token.GetStart() + 1)
			function := token.GetText()
			if function != "tostring" && function != "tolower" {
				return "", aggregateNameUnknown
			}
			first, valid := aggregatePositionalFirst(ctx.ArgumentList(), 1, 1, budget)
			if !valid {
				return "", aggregateNameUnknown
			}
			if function == "tolower" {
				return "", aggregateNameUnnamed
			}
			tree = first
			continue
		}
		next := kqlTransparentScalarChild(tree, budget)
		if next == nil {
			switch tree.(type) {
			case IOrExpressionContext, IAndExpressionContext, INotExpressionContext, IComparisonExpressionContext, IAdditiveExpressionContext, IMultiplicativeExpressionContext, IUnaryExpressionContext:
				return "", aggregateNameUnnamed
			}
			return "", aggregateNameUnknown
		}
		tree = next
	}
	return "", aggregateNameUnknown
}

// makeBagDirectOutput recognizes only the documented lowercase function and the
// proven one/two-positional-argument shape with an ordinary original column.
// A decoded field string alone cannot distinguish a path from a quoted name or
// a normalized scalar. Callers share this check before naming or binding output.
func (e *conditionExtractor) makeBagDirectOutput(call IFunctionCallContext, budget *parseBudget) bool {
	if call == nil || call.Identifier() == nil || call.Identifier().IDENTIFIER() == nil {
		return false
	}
	token := call.Identifier().IDENTIFIER().GetSymbol()
	budget.reserveWork(token.GetStop() - token.GetStart() + 1)
	if token.GetText() != "make_bag" {
		return false
	}
	list := call.ArgumentList()
	if list == nil {
		return false
	}
	var first IArgumentContext
	count := 0
	for _, child := range list.GetChildren() {
		budget.step()
		argument, ok := child.(IArgumentContext)
		if !ok {
			continue
		}
		count++
		if argument.ASSIGN() != nil || count > 2 {
			return false
		}
		if first == nil {
			first = argument
		}
	}
	if first == nil || first.Expression() == nil {
		return false
	}
	budget.step()
	if e.typed != nil && e.typed.hasOrigin(first.Expression()) {
		return false
	}
	var tree antlr.Tree = first.Expression()
	for tree != nil {
		budget.step()
		if identifier, ok := tree.(IIdentifierContext); ok {
			// IDENTIFIER's grammar is [a-zA-Z_][a-zA-Z0-9_]*. Keywords,
			// quoted/numeric identifiers and postfix operators are not this token.
			return identifier.IDENTIFIER() != nil
		}
		tree = kqlTransparentScalarChild(tree, budget)
	}
	return false
}

// aggregateFieldIdentity accepts one grammar-proven reference, not a value or
// computed argument. Authored ownership restores normalized digit-leading names;
// an index access normalized into a dotted reference is not a direct column.
func (e *conditionExtractor) aggregateFieldIdentity(tree antlr.Tree, budget *parseBudget) string {
	if ctx, ok := tree.(antlr.ParserRuleContext); ok && e.typed != nil && ctx.GetStart() != nil && ctx.GetStop() != nil {
		start, stop := ctx.GetStart().GetStart(), ctx.GetStop().GetStop()
		for i := sort.SearchInts(e.typed.starts, start); i < len(e.typed.starts) && e.typed.starts[i] <= stop; i++ {
			budget.step()
			origin := e.typed.byStart[e.typed.starts[i]]
			if origin.opaqueReference || origin.bracketReference {
				return ""
			}
		}
	}
	for tree != nil {
		budget.step()
		switch ctx := tree.(type) {
		case IIdentifierContext:
			text := ctx.GetText()
			budget.reserveWork(len(text))
			if numericToken.MatchString(text) || text == "true" || text == "false" {
				return ""
			}
			return e.authoredIdentifier(ctx)
		case IPrimaryExpressionContext:
			if ctx.QUOTED_IDENTIFIER() != nil {
				return e.authoredIdentifier(ctx)
			}
		case IPostfixExpressionContext:
			if len(ctx.AllPostfixOperator()) > 0 {
				base := ctx.PrimaryExpression()
				if base == nil || base.Identifier() == nil {
					return ""
				}
				for _, op := range ctx.AllPostfixOperator() {
					budget.step()
					if op.DOT() == nil || op.Identifier() == nil {
						return ""
					}
				}
				first := e.aggregateFieldIdentity(base.Identifier(), budget)
				if first == "" {
					return ""
				}
				parts := appendTemporary([]string(nil), budget, first)
				budget.reserveWork(len(first))
				for _, op := range ctx.AllPostfixOperator() {
					budget.step()
					part := e.authoredIdentifier(op.Identifier())
					// Precharge each copied component and separator before Join.
					budget.reserveWork(len(part))
					budget.reserveWork(1)
					parts = appendTemporary(parts, budget, part)
				}
				return strings.Join(parts, ".")
			}
		}
		tree = kqlTransparentScalarChild(tree, budget)
	}
	return ""
}

// defaultAggregationColumn is the column KQL names an aggregation without an
// alias: count_ for count(), set_Field and list_Field for make_set and
// make_list, and function_Field otherwise (function_ when the first argument is
// not a plain column).
func defaultAggregationColumn(function, field string) string {
	switch function {
	case "count":
		return "count_"
	case "make_set":
		function = "set"
	case "make_list":
		function = "list"
	}
	return function + "_" + field
}

// EnterGroupByItem extracts field names from summarize BY clauses.
func (e *conditionExtractor) EnterGroupByItem(ctx *GroupByItemContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	if e.inSubquery > 0 {
		return
	}

	// groupByItem: expression (AS identifier)? | identifier ASSIGN expression
	// Extract the field name — for simple identifiers, take the expression text;
	// for aliased items, take the alias (identifier) name.
	if ctx.ColumnName() != nil && (ctx.ASSIGN() != nil || ctx.AS() != nil) {
		// Aliased: "Count = count()" or "count() AS Count" — the alias is the group-by result name
		alias := e.authoredIdentifier(ctx.ColumnName())
		e.groupByFields = append(e.groupByFields, alias)
		e.computedFields[alias] = ""
	} else if ctx.Expression() != nil {
		if e.typed.hasOpaqueReference(ctx.Expression()) {
			e.groupByExpressions = append(e.groupByExpressions, e.typed.sourceOf(ctx.Expression()))
			return
		}
		text := ctx.Expression().GetText()
		if isValidFieldName(text) || decodeKQLIdentifier(text, e.budget) != text {
			e.groupByFields = append(e.groupByFields, e.authoredIdentifier(ctx.Expression()))
		} else {
			e.groupByExpressions = append(e.groupByExpressions, text)
		}
	}
}

// EnterExtendItem tracks computed fields from extend
func (e *conditionExtractor) EnterExtendItem(ctx *ExtendItemContext) {
	if e.inSearch > 0 || e.inSubquery > 0 || !e.ownsDataflow(ctx) {
		return
	}
	// Track field assignments in extend with source field extraction
	if ctx.ColumnName() != nil {
		field := e.authoredIdentifier(ctx.ColumnName())
		sourceField := ""
		expression := ""

		// Try to extract the source field from the expression
		if ctx.Expression() != nil {
			expression = ctx.Expression().GetText()
			typedSource := e.typed.sourceOf(ctx.Expression())
			hasSelector := e.typed.hasBracketReference(ctx.Expression())
			needsAuthored := hasSelector || e.typed.hasOpaqueReference(ctx.Expression()) || e.typed.hasGeneratedShieldText(typedSource)
			if needsAuthored {
				if authored, ok := e.sourceOwners.authoredContext(ctx.Expression(), e.budget); ok {
					expression = authored
				} else if authored, ok := e.sourceOwners.authoredContextAcrossRewrites(ctx.Expression(), e.budget); ok {
					expression = authored
				} else {
					expression = ""
				}
			} else if e.typed.hasOrigin(ctx.Expression()) {
				expression = typedSource
			}
			sourceField = extractFirstFieldFromExpression(ctx.Expression())
			if sourceField == ctx.Expression().GetText() {
				sourceField = e.typed.sourceOf(ctx.Expression())
			} else if e.typed.opaqueValueIn(ctx.Expression(), sourceField) {
				sourceField = ""
			}
			if hasSelector || e.typed.hasGeneratedShieldText(typedSource) {
				sourceField = firstFieldInSelectorExpression(expression, e.budget)
			}
			sourceField = earlierQuotedColumnField(expression, sourceField, e.budget)
			if sourceField == "" {
				sourceField = e.firstFieldFromExpression(ctx.Expression())
			}
		}

		e.computedFields[field] = sourceField
		e.computedExpressions[field] = expression
	}
}

// extractFirstFieldFromExpression tries to extract the first raw event field name from an expression.
// It handles simple identifiers (AccountName), direct aliases (Account = AccountName), and
// nested function calls (tostring(split(SenderMailFromAddress, "@")[-1])).
func extractFirstFieldFromExpression(ctx IExpressionContext) string {
	if ctx == nil {
		return ""
	}
	return firstFieldInExpressionText(ctx.GetText())
}

// firstFieldFromExpression reads column references from the parsed expression
// in source order. Quoted column names are primary expressions; bracket
// property keys are postfix operators, so this preserves the distinction.
func (e *conditionExtractor) firstFieldFromExpression(ctx IExpressionContext) string {
	if ctx == nil {
		return ""
	}
	var visit func(antlr.Tree) string
	visit = func(tree antlr.Tree) string {
		e.budget.step()
		if primary, ok := tree.(IPrimaryExpressionContext); ok {
			if identifier := primary.Identifier(); identifier != nil {
				field := e.authoredIdentifier(identifier)
				if isSimpleIdentifier(field) && !kqlKeywords[strings.ToLower(field)] && !e.typed.opaqueValueIn(ctx, field) {
					return field
				}
			} else if primary.QUOTED_IDENTIFIER() != nil {
				if field := e.authoredIdentifier(primary); field != "" {
					if !e.typed.opaqueValueIn(ctx, field) {
						return field
					}
				}
			}
		}
		for i := 0; i < tree.GetChildCount(); i++ {
			e.budget.step()
			if field := visit(tree.GetChild(i)); field != "" {
				return field
			}
		}
		return ""
	}
	field := visit(ctx)
	// Some authored selectors are lexed as a single QUOTED_IDENTIFIER by the
	// grammar (for example dynamic({})[strlen(['P Name'])]). In that case the
	// parser tree cannot expose the nested primary expression. Recover only a
	// quoted column that begins a subexpression; property keys remain excluded.
	if e.sourceOwners != nil {
		if authored, ok := e.sourceOwners.authoredContext(ctx, e.budget); ok {
			return earlierQuotedColumnField(authored, field, e.budget)
		}
	}
	return field
}

func firstQuotedColumnInExpressionText(expr string, budget *parseBudget) string {
	name, _ := firstQuotedColumnPosition(expr, budget)
	return name
}

func firstQuotedColumnPosition(expr string, budget *parseBudget) (string, int) {
	lastValue := false
	for i := 0; i+1 < len(expr); i++ {
		budget.step()
		if next, lexical := skipKQLLexicalRegion(expr, i, len(expr), budget); lexical {
			if !isKQLCommentStart(expr, i, len(expr)) {
				lastValue = true
			}
			i = next - 1
			continue
		}
		if isKQLSpaceByte(expr[i]) {
			continue
		}
		if isIdentStart(expr[i]) || (expr[i] >= '0' && expr[i] <= '9') {
			for i+1 < len(expr) && (isIdentChar(expr[i+1]) || expr[i+1] == '.') {
				budget.step()
				i++
			}
			lastValue = true
			continue
		}
		if expr[i] == '[' && (expr[i+1] == '\'' || expr[i+1] == '"') {
			quote := expr[i+1]
			if !lastValue {
				for end := i + 2; end < len(expr); end++ {
					budget.step()
					if expr[end] == '\\' {
						end++
						continue
					}
					if expr[end] == quote && end+1 < len(expr) && expr[end+1] == ']' {
						if name, ok := decodedColumnName(expr[i:end+2], budget); ok {
							return name, i
						}
						break
					}
				}
			}
			lastValue = false
			continue
		}
		switch expr[i] {
		case ')', ']', '}':
			lastValue = true
		default:
			lastValue = false
		}
	}
	return "", -1
}

func earlierQuotedColumnField(expr, field string, budget *parseBudget) string {
	quoted, quotedAt := firstQuotedColumnPosition(expr, budget)
	if quoted == "" {
		return field
	}
	ordinary, ordinaryAt := firstFieldInExpressionTextAtBudgeted(expr, budget)
	if ordinary != "" && ordinaryAt < quotedAt {
		return ordinary
	}
	return quoted
}

// firstFieldInExpressionText returns the first raw field argument inside an expression,
// skipping function names, string literals, and numeric literals.
func firstFieldInExpressionText(expr string) string {
	return firstFieldInExpressionTextBudgeted(expr, nil)
}

func firstFieldInExpressionTextBudgeted(expr string, budget *parseBudget) string {
	field, _ := firstFieldInExpressionTextAtBudgeted(expr, budget)
	return field
}

func firstFieldInExpressionTextAtBudgeted(expr string, budget *parseBudget) (string, int) {
	leading := len(expr) - len(strings.TrimLeft(expr, " \t\r\n"))
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", -1
	}

	// Simple identifier by itself (e.g., the right-hand side of "extend Account = AccountName").
	if isSimpleIdentifier(expr) && !kqlKeywords[strings.ToLower(expr)] {
		return expr, leading
	}

	parenDepth := 0
	inString := byte(0)
	identStart := -1

	flushIdent := func(end int) (string, int) {
		if identStart < 0 {
			return "", -1
		}
		field := expr[identStart:end]
		start := identStart
		identStart = -1
		if isSimpleIdentifier(field) && !kqlKeywords[strings.ToLower(field)] {
			return field, start + leading
		}
		return "", -1
	}

	for i := 0; i < len(expr); {
		if budget != nil {
			budget.step()
			if next, lexical := skipKQLLexicalRegion(expr, i, len(expr), budget); lexical {
				if isKQLCommentStart(expr, i, len(expr)) {
					if identStart >= 0 {
						if kqlTriviaFollowedByCall(expr, next, budget) {
							identStart = -1
						} else if field, at := flushIdent(i); field != "" {
							return field, at
						}
					}
				} else {
					// Quoted literals are opaque values; comments are whitespace
					// but cannot contribute identifiers.
					identStart = -1
				}
				i = next
				continue
			}
		}
		ch := expr[i]
		if budget != nil && identStart >= 0 && isKQLSpaceByte(ch) {
			if kqlTriviaFollowedByCall(expr, i, budget) {
				identStart = -1
			} else if field, at := flushIdent(i); field != "" {
				return field, at
			}
		}

		if inString != 0 {
			if ch == '\\' && i+1 < len(expr) {
				i += 2
				continue
			}
			if ch == inString {
				inString = 0
			}
			i++
			continue
		}

		switch ch {
		case '"', '\'', '`':
			inString = ch
			identStart = -1
		case '(':
			// Any identifier immediately before '(' is a function name, not a raw
			// event field, so discard it rather than returning it.
			parenDepth++
			identStart = -1
		case ')':
			if field, at := flushIdent(i); field != "" {
				return field, at
			}
			parenDepth--
			identStart = -1
		case ',':
			if field, at := flushIdent(i); field != "" {
				return field, at
			}
			identStart = -1
		default:
			if !isIdentChar(ch) {
				if field, at := flushIdent(i); field != "" {
					return field, at
				}
				identStart = -1
			} else if identStart < 0 && isIdentStart(ch) {
				identStart = i
			}
		}
		i++
	}

	if field, at := flushIdent(len(expr)); field != "" {
		return field, at
	}

	return "", -1
}

func kqlTriviaFollowedByCall(text string, at int, budget *parseBudget) bool {
	for at < len(text) {
		budget.step()
		if isKQLSpaceByte(text[at]) {
			at++
			continue
		}
		if isKQLCommentStart(text, at, len(text)) {
			next, lexical := skipKQLLexicalRegion(text, at, len(text), budget)
			if !lexical {
				return false
			}
			at = next
			continue
		}
		return text[at] == '('
	}
	return false
}

func firstFieldInSelectorExpression(expr string, budget *parseBudget) string {
	// This is one lexical pass over the authored expression. It preserves the
	// ordinary first-column ordering while excluding comments and quoted
	// literals, and avoids rescanning every prefix for chained selectors.
	return firstFieldInExpressionTextBudgeted(expr, budget)
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

// EnterProjectItem tracks renamed fields from project
func (e *conditionExtractor) EnterProjectItem(ctx *ProjectItemContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	if e.inSubquery > 0 {
		return
	}
	if ctx.ColumnName() != nil && (ctx.ASSIGN() != nil || ctx.AS() != nil) {
		// Aliased project item: project NewName = expr or project expr AS NewName
		field := e.authoredIdentifier(ctx.ColumnName())
		sourceField, expression := "", ""
		if ctx.Expression() != nil {
			expression = ctx.Expression().GetText()
			typedSource := e.typed.sourceOf(ctx.Expression())
			hasSelector := e.typed.hasBracketReference(ctx.Expression())
			needsAuthored := hasSelector || e.typed.hasOpaqueReference(ctx.Expression()) || e.typed.hasGeneratedShieldText(typedSource)
			if needsAuthored {
				if authored, ok := e.sourceOwners.authoredContext(ctx.Expression(), e.budget); ok {
					expression = authored
				} else if authored, ok := e.sourceOwners.authoredContextAcrossRewrites(ctx.Expression(), e.budget); ok {
					expression = authored
				} else {
					expression = ""
				}
			} else if e.typed.hasOrigin(ctx.Expression()) {
				expression = typedSource
			}
			sourceField = extractFirstFieldFromExpression(ctx.Expression())
			if sourceField == ctx.Expression().GetText() {
				sourceField = e.typed.sourceOf(ctx.Expression())
			} else if e.typed.opaqueValueIn(ctx.Expression(), sourceField) {
				sourceField = ""
			}
			if hasSelector || e.typed.hasGeneratedShieldText(typedSource) {
				sourceField = firstFieldInSelectorExpression(expression, e.budget)
			}
			sourceField = earlierQuotedColumnField(expression, sourceField, e.budget)
			if sourceField == "" {
				sourceField = e.firstFieldFromExpression(ctx.Expression())
			}
		}
		e.computedFields[field] = sourceField
		e.computedExpressions[field] = expression
		e.projectedFields = append(e.projectedFields, field)
	} else if ctx.Expression() != nil {
		// Simple project item: project FieldName
		// The field name is the expression text (for simple identifiers)
		if e.typed.hasOpaqueReference(ctx.Expression()) {
			return // The expression has no representable column identity.
		}
		text := ctx.Expression().GetText()
		if isValidFieldName(text) || decodeKQLIdentifier(text, e.budget) != text {
			e.projectedFields = append(e.projectedFields, e.authoredIdentifier(ctx.Expression()))
		}
	}
}

// EnterRenameItem tracks project-rename columns as computed from the column
// they rename.
func (e *conditionExtractor) EnterRenameItem(ctx *RenameItemContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	if e.inSubquery > 0 {
		return
	}
	identifiers := ctx.AllColumnName()
	if len(identifiers) != 2 {
		return
	}
	field, source := e.authoredIdentifier(identifiers[0]), e.authoredIdentifier(identifiers[1])
	e.computedFields[field] = source
	e.computedExpressions[field] = source
}

// EnterComparisonExpression extracts field comparisons
func (e *conditionExtractor) EnterComparisonExpression(ctx *ComparisonExpressionContext) {
	if e.inSearch > 0 || !e.ownsDataflow(ctx) {
		return
	}
	if e.inSubquery > 0 || e.inLookup > 0 || e.inFunctionCall > 0 {
		return
	}
	if !isKQLFilterContext(ctx, e.budget) {
		return
	}
	for parent := ctx.GetParent(); parent != nil; parent = parent.GetParent() {
		e.budget.step()
		if comparison, ok := parent.(IComparisonExpressionContext); ok {
			if _, recorded := e.expressionLeaves[comparison]; recorded {
				return
			}
		}
	}
	if e.membership != nil {
		if entry := e.membership.byContext[ctx]; entry != nil {
			e.budget.reserveOutput(1)
			e.expressionLeaves[ctx] = &ConditionExpression{Operator: BooleanScalar, Scalar: &ScalarPredicate{EnvironmentID: e.bindingEnvironment(), Text: entry.source, PipeStage: e.currentStage, Pipeline: e.currentPipeline()}}
			return
		}
	}
	// A generated legacy placeholder in a row filter is never a literal
	// membership value. If early source protection missed an enclosing path,
	// fail the entire result instead of lowering a fabricated condition.
	for _, offset := range e.subqueryMarkers {
		e.budget.step()
		if ctx.GetStart().GetStart() <= offset && offset <= ctx.GetStop().GetStop() {
			e.unsupportedSubquery = true
			return
		}
	}
	if e.expressionLeaves == nil {
		e.expressionLeaves = make(map[IComparisonExpressionContext]*ConditionExpression)
	}
	scalar := func() {
		e.budget.step()
		e.budget.reserveOutput(1)
		e.expressionLeaves[ctx] = &ConditionExpression{Operator: BooleanScalar, Scalar: &ScalarPredicate{EnvironmentID: e.bindingEnvironment(), Text: kqlSourceText(ctx, e.budget), PipeStage: e.currentStage, Pipeline: e.currentPipeline()}}
		if e.typed.hasSelectorTrivia(ctx) && e.sourceOwners != nil {
			authored, ok := e.sourceOwners.authoredContext(ctx, e.budget)
			if !ok {
				sourceAbort("selector predicate lacks authored occurrence")
			}
			e.expressionLeaves[ctx].Scalar.Text = authored
		}
	}
	start := len(e.conditions)
	defer func() {
		if len(e.conditions) > start {
			var leaf *ConditionExpression
			op := BooleanAnd
			if ctx.HAS_ANY() != nil || ctx.NOT_BETWEEN() != nil {
				op = BooleanOr
			}
			for index := start; index < len(e.conditions); index++ {
				e.conditions[index].Field = e.authoredComparisonField(ctx, e.conditions[index].Field)
				leaf = combineConditionExpressions(op, leaf, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: index}, e.budget)
			}
			e.expressionLeaves[ctx] = leaf
		} else if _, represented := e.expressionLeaves[ctx]; !represented && groupedKQLExpression(ctx, e.budget) == nil {
			scalar()
		}
	}()

	if groupedKQLExpression(ctx, e.budget) == nil && kqlContainsLetReferenceWithIdentity(ctx, e.letNames, e.budget, e.authoredIdentifier) {
		scalar()
		if e.sourceOwners != nil {
			authored, ok := e.sourceOwners.authoredContext(ctx, e.budget)
			if !ok {
				sourceAbort("let predicate lacks authored occurrence")
			}
			e.expressionLeaves[ctx].Scalar.Text = authored
		} else if e.typed != nil {
			e.expressionLeaves[ctx].Scalar.Text = e.typed.sourceOf(ctx)
		}
		return
	}
	if groupedKQLExpression(ctx, e.budget) == nil && e.typed.hasOpaqueReference(ctx) {
		scalar()
		if e.sourceOwners != nil {
			authored, ok := e.sourceOwners.authoredContext(ctx, e.budget)
			if !ok {
				sourceAbort("opaque predicate lacks authored occurrence")
			}
			e.expressionLeaves[ctx].Scalar.Text = authored
		} else {
			e.expressionLeaves[ctx].Scalar.Text = e.typed.sourceOf(ctx)
		}
		return
	}
	if predicate, ok := kqlFilterFunctionPredicate(ctx, e.budget); ok {
		sourceField, isComputed := e.computedFields[predicate.field]
		e.appendCondition(Condition{
			Field:       predicate.field,
			Operator:    predicate.operator,
			Negated:     e.negated != predicate.negated,
			PipeStage:   e.currentStage,
			Pipeline:    e.currentPipeline(),
			LogicalOp:   e.lastLogicalOp,
			IsComputed:  isComputed,
			SourceField: sourceField,
		})
		e.lastLogicalOp = "AND"
		return
	}
	if ctx.ComparisonOperator() != nil || ctx.StringOperator() != nil {
		left, op, right, ok := kqlComparisonOperands(ctx, e.budget)
		if !ok {
			scalar()
			return
		}
		if expressions := ctx.AllAdditiveExpression(); len(expressions) == 2 {
			leftTree, rhsTree := expressions[0], expressions[1]
			if first, second := recognizeKQLOperand(expressions[0], e.budget), recognizeKQLOperand(expressions[1], e.budget); first.literal && second.reference {
				leftTree, rhsTree = expressions[1], expressions[0]
			}
			left = e.applyAuthoredKQLOperand(left, leftTree)
			right = e.applyAuthoredKQLOperand(right, rhsTree)
		}
		source, computed := e.computedFields[left.text]
		condition := Condition{Field: left.text, Operator: normalizeOperator(op), RHS: right.rhs, Negated: e.negated, PipeStage: e.currentStage, Pipeline: e.currentPipeline(), LogicalOp: e.lastLogicalOp, IsComputed: computed, SourceField: source}
		if right.reference {
			condition.ValueReference = right.text
		} else {
			condition.Value = extractValue(right.text)
		}
		e.appendCondition(condition)
		e.lastLogicalOp = "AND"
		return
	}
	if !isKQLPredicateComparison(ctx, e.budget) {
		if _, ok := kqlFilterFunctionPredicate(ctx, e.budget); !ok {
			if nested := groupedKQLExpression(ctx, e.budget); nested == nil || kqlTransparentScalarChild(ctx, e.budget) == nil {
				scalar()
				return
			}
		}
	}

	if isKQLPredicateComparison(ctx, e.budget) {
		values := ctx.AllAdditiveExpression()
		if len(values) == 0 || !recognizeKQLOperand(values[0], e.budget).reference {
			scalar()
			return
		}
		for _, value := range values[1:] {
			operand := recognizeKQLOperand(value, e.budget)
			if !operand.literal && !operand.reference {
				scalar()
				return
			}
		}
		if list := ctx.ExpressionList(); list != nil {
			if (ctx.HAS_ANY() != nil || ctx.HAS_ALL() != nil) && !kqlHasListWithinDistinctLimit(list, ctx.HAS_ALL() != nil, e.budget) {
				scalar()
				if e.sourceOwners != nil {
					authored, ok := e.sourceOwners.authoredContext(ctx, e.budget)
					if !ok {
						sourceAbort("has-list predicate lacks authored occurrence")
					}
					e.expressionLeaves[ctx].Scalar.Text = authored
				}
				return
			}
			// Alternatives have no per-value reference metadata. Only proven
			// literals can be lowered; computed or tabular/list expressions
			// must remain one unevaluated scalar predicate. A dynamic value
			// lowers only as an array of literals, which Kusto flattens.
			for _, expression := range list.AllExpression() {
				operand := recognizeKQLOperand(expression, e.budget)
				if items, dynamic := dynamicArrayItems(operand.rhs, e.budget); !operand.literal || dynamic && items == nil {
					scalar()
					return
				}
			}
		}
	}

	// Handle IN operator: field in (values) - including case-insensitive variants (in~, !in~)
	// Note: IN_CS (in~) and NOT_IN_CS (!in~) tokens exist but generated parser doesn't have methods
	// So we check using GetToken directly for both regular and case-sensitive IN operators
	hasIN := ctx.IN() != nil
	hasNOT_IN := ctx.NOT_IN() != nil
	hasIN_CS := ctx.GetToken(KQLParserIN_CS, 0) != nil
	hasNOT_IN_CS := ctx.GetToken(KQLParserNOT_IN_CS, 0) != nil

	if hasIN || hasNOT_IN || hasIN_CS || hasNOT_IN_CS {
		addExprs := ctx.AllAdditiveExpression()
		if len(addExprs) >= 1 && ctx.ExpressionList() != nil {
			leftText := e.applyAuthoredKQLOperand(recognizeKQLOperand(addExprs[0], e.budget), addExprs[0]).text
			isNegated := (hasNOT_IN || hasNOT_IN_CS) != e.negated
			operator := "in"
			if hasIN_CS || hasNOT_IN_CS {
				operator = "in~"
			}
			e.handleInOperator(leftText, ctx.ExpressionList(), operator, isNegated, ctx)
		}
		return
	}

	// Handle BETWEEN operator: field between (low .. high)
	if ctx.BETWEEN() != nil || ctx.NOT_BETWEEN() != nil {
		addExprs := ctx.AllAdditiveExpression()
		if len(addExprs) >= 3 {
			leftText := e.applyAuthoredKQLOperand(recognizeKQLOperand(addExprs[0], e.budget), addExprs[0]).text
			low := e.applyAuthoredKQLOperand(recognizeKQLOperand(addExprs[1], e.budget), addExprs[1])
			high := e.applyAuthoredKQLOperand(recognizeKQLOperand(addExprs[2], e.budget), addExprs[2])
			// A datetime start and timespan end use start+duration as the
			// upper bound. Unknown column types can select this overload;
			// independent >= and <= conditions cannot preserve its meaning.
			if kqlBetweenMayUseDurationEnd(low, high) {
				scalar()
				return
			}
			isNegated := (ctx.NOT_BETWEEN() != nil) != e.negated
			start := len(e.conditions)
			e.handleBetweenOperator(leftText, low.text, high.text, isNegated, addExprs[0])
			if len(e.conditions) == start+2 {
				for index, bound := range []kqlOperand{low, high} {
					rhs := bound.rhs
					e.budget.reserveOutput(operandOutputCost(rhs, e.budget))
					e.conditions[start+index].RHS = rhs
					if bound.reference {
						e.conditions[start+index].ValueReference = bound.text
						e.conditions[start+index].Value = ""
					}
				}
			}
		}
		return
	}

	// Handle HAS_ANY and HAS_ALL operators
	if ctx.HAS_ANY() != nil || ctx.HAS_ALL() != nil {
		addExprs := ctx.AllAdditiveExpression()
		if len(addExprs) >= 1 && ctx.ExpressionList() != nil {
			leftText := e.applyAuthoredKQLOperand(recognizeKQLOperand(addExprs[0], e.budget), addExprs[0]).text
			opName := "has_any"
			if ctx.HAS_ALL() != nil {
				opName = "has_all"
			}
			e.handleHasAnyAllOperator(leftText, opName, ctx.ExpressionList(), addExprs[0])
		}
		return
	}
}

// handleComparison processes a simple comparison (field op value)
func (e *conditionExtractor) handleComparison(left, op, right string) {
	// Check if left side looks like a field name
	if !isValidFieldName(left) {
		return
	}

	fieldLower := strings.ToLower(left)

	// Skip KQL keywords
	if kqlKeywords[fieldLower] {
		return
	}

	// Mark if this is a computed field (created by extend/project)
	sourceField, isComputed := e.computedFields[left]

	// Normalize the operator
	normalizedOp := normalizeOperator(op)

	// Extract value (remove quotes if present)
	value := extractValue(right)
	valueReference := ""
	if kqlValueIsFieldReference(right, value) {
		valueReference = value
		value = ""
	}

	cond := Condition{
		Field:          left,
		Operator:       normalizedOp,
		Value:          value,
		ValueReference: valueReference,
		Negated:        e.negated,
		PipeStage:      e.currentStage,
		Pipeline:       e.currentPipeline(),
		LogicalOp:      e.lastLogicalOp,
		IsComputed:     isComputed,
		SourceField:    sourceField,
	}
	e.appendCondition(cond)
	e.lastLogicalOp = "AND" // reset to default
}

// handleInOperator processes IN operator conditions
func (e *conditionExtractor) handleInOperator(field string, exprList IExpressionListContext, operator string, negated bool, contexts ...IComparisonExpressionContext) {
	var left antlr.ParserRuleContext
	if len(contexts) > 0 && len(contexts[0].AllAdditiveExpression()) > 0 {
		left = contexts[0].AllAdditiveExpression()[0]
	}
	if !isValidFieldName(field) && !e.typed.provesReferenceIn(left, field) {
		return
	}

	fieldLower := strings.ToLower(field)
	if kqlKeywords[fieldLower] {
		return
	}

	// Mark if this is a computed field (created by extend/project)
	sourceField, isComputed := e.computedFields[field]

	values := extractExpressionListValues(exprList, e.budget)
	if len(values) == 0 {
		return
	}
	cond := Condition{
		Field:        field,
		Operator:     operator,
		Value:        values[0],
		Negated:      negated,
		PipeStage:    e.currentStage,
		Pipeline:     e.currentPipeline(),
		LogicalOp:    e.lastLogicalOp,
		Alternatives: values,
		IsComputed:   isComputed,
		SourceField:  sourceField,
	}
	items := make([]Operand, 0, len(values))
	for _, expression := range exprList.AllExpression() {
		operand := recognizeKQLOperand(expression, e.budget)
		if operand.rhs != nil {
			items = append(items, *e.applyAuthoredOperand(operand.rhs, expression))
		}
	}
	listSource := "(" + kqlSourceText(exprList, e.budget) + ")"
	if len(contexts) > 0 {
		listSource = e.originalListSource(contexts[0], exprList, items)
	}
	cond.RHS = &Operand{Kind: OperandList, Source: listSource, Items: flattenDynamicArrays(items, e.budget)}
	if source, binding := e.typed.listOrigin(items); binding != "" {
		cond.RHS.Source, cond.RHS.Binding = source, binding
	}
	cond.ValueReference = e.typed.wholeListBinding(exprList)
	if expressions := exprList.AllExpression(); len(expressions) == 1 {
		if operand := e.applyAuthoredKQLOperand(recognizeKQLOperand(expressions[0], e.budget), expressions[0]); operand.reference {
			cond.ValueReference = operand.text
		}
	}
	e.appendCondition(cond)
	e.lastLogicalOp = "AND"
}

func (e *conditionExtractor) originalListSource(ctx IComparisonExpressionContext, list IExpressionListContext, items []Operand) string {
	e.budget.step()
	if ctx.LPAREN() == nil || ctx.RPAREN() == nil || e.originalQuery == "" {
		return "(" + kqlSourceText(list, e.budget) + ")"
	}
	positions := searchRuneBytes(e.originalQuery, e.budget)
	start, end := ctx.LPAREN().GetSymbol().GetStart(), ctx.RPAREN().GetSymbol().GetStop()+1
	if start < 0 || end >= len(positions) || start >= end {
		return "(" + kqlSourceText(list, e.budget) + ")"
	}
	var out strings.Builder
	last := positions[start]
	for i, expression := range list.AllExpression() {
		e.budget.step()
		if i >= len(items) {
			break
		}
		itemStart, itemEnd := expression.GetStart().GetStart(), expression.GetStop().GetStop()+1
		if itemStart < 0 || itemEnd >= len(positions) || positions[itemStart] < last {
			continue
		}
		out.WriteString(e.originalQuery[last:positions[itemStart]])
		out.WriteString(items[i].Source)
		last = positions[itemEnd]
	}
	out.WriteString(e.originalQuery[last:positions[end]])
	return out.String()
}

// handleBetweenOperator processes BETWEEN operator conditions
func (e *conditionExtractor) handleBetweenOperator(field, lowValue, highValue string, negated bool, left ...antlr.ParserRuleContext) {
	if !isValidFieldName(field) && (len(left) == 0 || !e.typed.provesReferenceIn(left[0], field)) {
		return
	}

	fieldLower := strings.ToLower(field)
	if kqlKeywords[fieldLower] {
		return
	}

	// Mark if this is a computed field (created by extend/project)
	sourceField, isComputed := e.computedFields[field]

	// Add lower bound condition
	cond1 := Condition{
		Field:       field,
		Operator:    ">=",
		Value:       extractValue(lowValue),
		Negated:     negated,
		PipeStage:   e.currentStage,
		Pipeline:    e.currentPipeline(),
		LogicalOp:   e.lastLogicalOp,
		IsComputed:  isComputed,
		SourceField: sourceField,
	}
	e.appendCondition(cond1)

	// Add upper bound condition
	cond2 := Condition{
		Field:       field,
		Operator:    "<=",
		Value:       extractValue(highValue),
		Negated:     negated,
		PipeStage:   e.currentStage,
		Pipeline:    e.currentPipeline(),
		LogicalOp:   "AND",
		IsComputed:  isComputed,
		SourceField: sourceField,
	}
	e.appendCondition(cond2)
	e.lastLogicalOp = "AND"
}

// kqlHasListWithinDistinctLimit proves an upper bound on the number of
// distinct inputs considered by Kusto. Exact decoded string equality is safe;
// case folding and non-string coercion are deliberately not used to prove
// equality. Unknown values count separately. The whole predicate stays scalar
// when the bound exceeds the operator cap; choosing a truncation would invent
// runtime semantics.
func kqlHasListWithinDistinctLimit(list IExpressionListContext, all bool, budget *parseBudget) bool {
	limit := 10000
	if all {
		limit = 256
	}
	type identity struct{ value, source string }
	seen := make(map[identity]bool)
	count := 0
	add := func(operand *Operand) bool {
		budget.step()
		if operand != nil && operand.Kind == OperandString {
			budget.reserveWork(len(operand.Value))
			key := identity{value: operand.Value}
			// The portable decoder replaces isolated UTF-16 surrogates. That
			// lossy representation cannot prove two different spellings equal.
			if strings.ContainsRune(operand.Value, '\uFFFD') {
				budget.reserveWork(len(operand.Source))
				key.source = operand.Source
			}
			if seen[key] {
				return true
			}
			budget.reserveWork(1)
			seen[key] = true
		}
		count++
		return count <= limit
	}
	for _, expression := range list.AllExpression() {
		budget.step()
		operand := recognizeKQLOperand(expression, budget)
		if !operand.literal {
			return false
		}
		if items, dynamic := dynamicArrayItems(operand.rhs, budget); dynamic {
			if items == nil {
				return false
			}
			for i := range items {
				if !add(&items[i]) {
					return false
				}
			}
		} else if !add(operand.rhs) {
			return false
		}
	}
	return true
}

// handleHasAnyAllOperator processes has_any and has_all operators
func (e *conditionExtractor) handleHasAnyAllOperator(field, op string, exprList IExpressionListContext, left ...antlr.ParserRuleContext) {
	if !isValidFieldName(field) && (len(left) == 0 || !e.typed.provesReferenceIn(left[0], field)) {
		return
	}

	fieldLower := strings.ToLower(field)
	if kqlKeywords[fieldLower] {
		return
	}

	// Mark if this is a computed field (created by extend/project)
	sourceField, isComputed := e.computedFields[field]

	values := extractExpressionListValues(exprList, e.budget)
	logicalConnector := "OR"
	if op == "has_all" {
		logicalConnector = "AND"
	}

	// One right operand per value, aligned with the flattened values.
	var operands []*Operand
	for _, expression := range exprList.AllExpression() {
		operand := e.applyAuthoredOperand(recognizeKQLOperand(expression, e.budget).rhs, expression)
		if elements, _ := dynamicArrayItems(operand, e.budget); elements != nil {
			for i := range elements {
				operands = appendTemporary(operands, e.budget, &elements[i])
			}
			continue
		}
		operands = appendTemporary(operands, e.budget, operand)
	}
	for i, value := range values {
		logOp := e.lastLogicalOp
		if i > 0 {
			logOp = logicalConnector
		}
		cond := Condition{
			Field:       field,
			Operator:    "has",
			Value:       value,
			Negated:     e.negated,
			PipeStage:   e.currentStage,
			Pipeline:    e.currentPipeline(),
			LogicalOp:   logOp,
			IsComputed:  isComputed,
			SourceField: sourceField,
		}
		if i < len(operands) {
			cond.RHS = operands[i]
		}
		e.appendCondition(cond)
	}
	e.lastLogicalOp = "AND"
}

// EnterNotExpression tracks negation
func (e *conditionExtractor) EnterNotExpression(ctx *NotExpressionContext) {
	if e.ownsDataflow(ctx) && ctx.NOT() != nil && isKQLFilterContext(ctx, e.budget) {
		e.negated = !e.negated
	}
}

// ExitNotExpression resets negation
func (e *conditionExtractor) ExitNotExpression(ctx *NotExpressionContext) {
	if e.ownsDataflow(ctx) && ctx.NOT() != nil && isKQLFilterContext(ctx, e.budget) {
		e.negated = !e.negated
	}
}

// EnterOrExpression handles OR in expressions
func (e *conditionExtractor) EnterOrExpression(_ *OrExpressionContext) {}

// ExitAndExpression links the next condition with OR when another OR branch
// follows this one. After the last branch the operator around the whole OR
// expression applies: in (a or b) and c, c is ANDed.
func (e *conditionExtractor) ExitAndExpression(ctx *AndExpressionContext) {
	// Boolean expressions inside scalar/aggregation arguments or a lookup's
	// right side do not connect the surrounding row filters.
	if e.inFunctionCall > 0 || e.inLookup > 0 || e.inSearch > 0 || !e.ownsDataflow(ctx) || !isKQLFilterContext(ctx, e.budget) {
		return
	}
	orCtx, ok := ctx.GetParent().(*OrExpressionContext)
	if !ok {
		return
	}
	branches := orCtx.AllAndExpression()
	if len(branches) > 1 && branches[len(branches)-1] != ctx {
		e.lastLogicalOp = "OR"
	}
}

// isValidFieldName checks if a string could be a valid field name
func isValidFieldName(s string) bool {
	if len(s) == 0 {
		return false
	}

	// Allow purely numeric field names (e.g., Sysmon-style "1", "3", "22")
	// The grammar supports this via INT_NUMBER in the identifier rule.
	allDigits := true
	for _, c := range s {
		if c < '0' || c > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}

	// Must start with letter or underscore
	first := s[0]
	if (first < 'a' || first > 'z') && (first < 'A' || first > 'Z') && first != '_' {
		return false
	}

	// Check for nested field access (e.g., Properties.Result)
	for _, c := range s[1:] {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '.' {
			return false
		}
	}

	return true
}

// normalizeOperator converts KQL operators to standard form
func normalizeOperator(op string) string {
	switch op {
	case "==":
		return "=="
	case "!=":
		return "!="
	case "=~": // case-insensitive equal
		return "=~"
	case "!~": // case-insensitive not equal
		return "!~"
	case "<":
		return "<"
	case ">":
		return ">"
	case "<=":
		return "<="
	case ">=":
		return ">="
	default:
		return op
	}
}

// extractValue extracts the value, removing quotes if present
func extractValue(s string) string {
	s = trimObfuscationPrefix(strings.TrimSpace(s))

	// Remove double quotes
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}

	// Remove single quotes
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1]
	}

	// Remove verbatim string prefix (@"..." or @'...')
	if len(s) >= 3 && s[0] == '@' {
		if s[1] == '"' && s[len(s)-1] == '"' {
			return s[2 : len(s)-1]
		}
		if s[1] == '\'' && s[len(s)-1] == '\'' {
			return s[2 : len(s)-1]
		}
	}

	return s
}

func kqlValueIsFieldReference(raw, value string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, `"`) || strings.HasPrefix(raw, `'`) || strings.HasPrefix(raw, `@"`) || strings.HasPrefix(raw, `@'`) {
		return false
	}
	value = strings.TrimSpace(value)
	if !isSimpleIdentifier(value) {
		return false
	}
	switch strings.ToLower(value) {
	case "true", "false", "null":
		return false
	}
	return true
}

func extractPortableDataSources(originalQuery, normalizedQuery string, budgets ...*parseBudget) []string {
	return extractPortableDataSourcesWithLets(originalQuery, normalizedQuery, nil, suppliedBudget(budgets))
}

func extractPortableDataSourcesWithLets(originalQuery, normalizedQuery string, inherited map[string]bool, budget *parseBudget) []string {
	sources, _, _ := extractPortableSourceInventory(originalQuery, normalizedQuery, inherited, budget)
	return sources
}

func extractPortableSourceInventory(originalQuery, normalizedQuery string, inherited map[string]bool, budget *parseBudget, contexts ...sourceInventoryContext) ([]string, []string, bool) {
	letNames := extractLetNames(originalQuery, budget)
	budget.reserveWork(len(inherited))
	for name := range inherited {
		budget.step()
		budget.reserveMetadataStrings(1, name)
		letNames[name] = true
	}
	for name := range extractLetNames(normalizedQuery, budget) {
		letNames[name] = true
	}

	// Query parameters are metadata, not sources. Keep the existing root scanner
	// coordinate space and pass the original query separately for selected-body
	// slicing, where the reachability token stream was authored.
	authoredQuery := originalQuery
	var removedDeclareSpans []kqlByteSpan
	var trimmedDeclarePrefix int
	originalQuery, removedDeclareSpans, trimmedDeclarePrefix = stripDeclareStatementsMapped(originalQuery, &kqlSourceRecorder{Budget: budget})
	positionMap := newAuthoredPositionMap(removedDeclareSpans, trimmedDeclarePrefix, budget)
	var selectedScalarFunctions map[int]scalarSubquerySelection
	if len(contexts) > 0 {
		selectedScalarFunctions = contexts[0].scalarFunctionDecls
	}
	originalQuery = maskFunctionDeclarations(originalQuery, budget)
	normalizedQuery = maskFunctionDeclarations(normalizedQuery, budget)
	var scan *sourcePatternScan
	if len(contexts) > 0 && contexts[0].selectors != nil && contexts[0].selectors.original == originalQuery {
		scan = contexts[0].selectors
	} else if len(contexts) > 0 && authoredQuery == originalQuery {
		scan = authoredDataSourcePatterns(originalQuery, budget, contexts[0].tokens)
	} else {
		scan = authoredDataSourcePatterns(originalQuery, budget)
	}
	if len(contexts) > 0 {
		appendSelectedFunctionWrappers(scan, authoredQuery, contexts[0].selectedTokens, selectedScalarFunctions, positionMap, letNames, budget)
	}
	sources := scan.wrapperExactSources(letNames)
	authored := extractDataSourcesFromQuery(scan.exactQuery(), letNames, budget)
	budget.reserveWork(len(sources) + len(authored))
	authoredSources := make(map[string]bool, len(sources)+len(authored))
	for _, name := range authored {
		sources = appendUnique(sources, name)
	}
	for _, name := range sources {
		budget.step()
		authoredSources[name] = true
	}
	var mapped *kqlMappedSource
	if len(contexts) > 0 {
		mapped = contexts[0].mapped
	}
	syntheticAliases := kqlMappedSourceAliases(mapped, budget)
	for _, name := range extractDataSourcesFromQuery(scan.normalizedQuery(normalizedQuery, mapped), letNames, budget) {
		// A normalized name can be generated from a bracketed Unicode table
		// identity. Suppress only aliases whose non-exact source-map piece owns
		// that authored selector; other normalized-only sources remain eligible.
		if syntheticAliases[name] && !authoredSources[name] {
			continue
		}
		sources = appendUnique(sources, name)
	}
	return sources, scan.patterns, len(scan.spans) > 0 || len(scan.wrappers) > 0
}

func kqlMappedSourceAliases(mapped *kqlMappedSource, budget *parseBudget) map[string]bool {
	if mapped == nil {
		return nil
	}
	budget.reserveWork(len(mapped.Pieces))
	aliases := make(map[string]bool, len(mapped.Pieces))
	for _, piece := range mapped.Pieces {
		budget.step()
		if piece.Exact || piece.Origin.Start < 0 || piece.Origin.End > len(mapped.Original) || piece.Origin.Start >= piece.Origin.End {
			continue
		}
		authored := strings.TrimSpace(mapped.Original[piece.Origin.Start:piece.Origin.End])
		if !strings.HasPrefix(authored, "[") || !strings.HasSuffix(authored, "]") {
			continue
		}
		authoredName := sourcePositionDataSource(authored, nil, budget)
		if authoredName == "" {
			continue
		}
		normalized := strings.TrimSpace(piece.Text)
		normalized = strings.TrimPrefix(normalized, ".")
		if isSimpleIdentifier(normalized) && normalized != authoredName {
			budget.reserveWork(len(normalized))
			aliases[normalized] = true
		}
	}
	return aliases
}

func extractLetStatements(query string, budgets ...*parseBudget) []LetStatement {
	budget := suppliedBudget(budgets)
	var statements []LetStatement
	for _, statement := range splitStatements(normalizeNewlines(query)) {
		cleaned := trimLeadingComments(statement)
		name, expression, ok := parseLetAssignment(strings.TrimSpace(cleaned), budget)
		if (!ok || expression == "") && quotedLetDeclaration(cleaned, budget) {
			sourceAbort("unsupported quoted let declaration")
		}
		if !ok || expression == "" {
			continue
		}
		statements = append(statements, LetStatement{
			Name:       name,
			Expression: strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(expression), ";")),
		})
	}
	return statements
}

func trimLeadingComments(value string) string {
	value = normalizeNewlines(value)
	for {
		value = strings.TrimLeft(value, " \t\r\n")
		switch {
		case strings.HasPrefix(value, "//"):
			if end := strings.IndexAny(value, "\r\n"); end >= 0 {
				if value[end] == '\r' && end+1 < len(value) && value[end+1] == '\n' {
					end++
				}
				value = value[end+1:]
				continue
			}
			return ""
		case strings.HasPrefix(value, "/*"):
			if end := strings.Index(value[2:], "*/"); end >= 0 {
				value = value[end+4:]
				continue
			}
			return ""
		default:
			return value
		}
	}
}

func hasPortableFieldConditions(conditions []Condition) bool {
	for _, condition := range conditions {
		if condition.IsComputed {
			continue
		}
		if condition.Field == "" {
			continue
		}
		if kqlKeywords[strings.ToLower(condition.Field)] {
			continue
		}
		return true
	}
	return false
}

func extractLetNames(query string, budgets ...*parseBudget) map[string]bool {
	budget := suppliedBudget(budgets)
	names := make(map[string]bool)
	for _, statement := range splitStatements(normalizeNewlines(query)) {
		name, _, ok := parseLetAssignment(strings.TrimSpace(trimLeadingComments(statement)), budget)
		if ok {
			names[name] = true
		}
	}
	for _, line := range strings.Split(normalizeNewlines(query), "\n") {
		name, _, ok := parseLetAssignment(strings.TrimSpace(line), budget)
		if ok {
			names[name] = true
		}
	}
	return names
}

func extractDataSourcesFromQuery(query string, letNames map[string]bool, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	entityGroupBindingsByLine := map[int]map[string]bool{}
	if budget != nil && strings.Contains(query, "entity_group") {
		budget.reserveWork(len(query))
		entityGroupBindingsByLine = entityGroupBindingNames(preflight(query, budget, false, nil).GetAllTokens(), budget)
	}
	query = stripKQLComments(normalizeNewlines(query), budget)
	var sources []string
	lines := strings.Split(query, "\n")
	for lineIndex := 0; lineIndex < len(lines); lineIndex++ {
		line := lines[lineIndex]
		if lineEndsWithMaterializeKeyword(line) {
			for next := lineIndex + 1; next < len(lines); next++ {
				budget.step()
				candidate := strings.TrimSpace(lines[next])
				if candidate == "" {
					continue
				}
				if !strings.HasPrefix(candidate, "(") {
					break
				}
				var continued strings.Builder
				for joined := lineIndex; joined <= next; joined++ {
					if joined != lineIndex {
						continued.WriteByte('\n')
					}
					continued.WriteString(lines[joined])
				}
				line = continued.String()
				lineIndex = next
				break
			}
		}
		name, rhs, ok := parseLetAssignment(strings.TrimSpace(line), budget)
		if !ok {
			continue
		}
		if entityGroupBindingsByLine[lineIndex+1][name] {
			continue
		}
		// The line accommodation must not include later semicolon-separated
		// statements in the binding expression. They are inventoried below.
		rhs = splitStatements(rhs)[0]
		for _, source := range extractDataSourcesFromStatement(rhs, letNames, true, budget) {
			sources = appendUnique(sources, source)
		}
	}
	segments := splitTopLevelPipeSegments(query)
	for i, segment := range segments {
		// The first segment names the data source; later segments are operators,
		// except the trailing one which never introduces a source. Requiring more
		// than one segment here used to discard bare table queries ("SecurityEvent"),
		// and — because a parenthesized join operand recurses through this function
		// as its own single-segment query — it also discarded the right-hand table
		// of every parenthesized join.
		allowLeadingSource := i == 0 || i < len(segments)-1
		for _, statement := range splitStatements(segment) {
			for _, source := range extractDataSourcesFromStatement(statement, letNames, allowLeadingSource, budget) {
				sources = appendUnique(sources, source)
			}
		}
	}
	return sources
}

func entityGroupBindingNames(tokens []antlr.Token, budget *parseBudget) map[int]map[string]bool {
	names := make(map[int]map[string]bool)
	for at, token := range tokens {
		budget.step()
		if token.GetTokenType() != KQLLexerENTITY_GROUP_OPEN {
			continue
		}
		previousDefault := func(index int) int {
			for index >= 0 && tokens[index].GetChannel() != antlr.TokenDefaultChannel {
				budget.step()
				index--
			}
			return index
		}
		entity := previousDefault(at - 1)
		assign := previousDefault(entity - 1)
		binding := previousDefault(assign - 1)
		let := previousDefault(binding - 1)
		if entity < 0 || assign < 0 || binding < 0 || let < 0 || tokens[entity].GetTokenType() != KQLLexerIDENTIFIER || tokens[entity].GetText() != "entity_group" || tokens[assign].GetTokenType() != KQLLexerASSIGN || tokens[let].GetTokenType() != KQLLexerLET {
			continue
		}
		name := tokens[binding].GetText()
		if tokens[binding].GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
			if decoded, ok := decodedColumnName(name, budget); ok {
				name = decoded
			}
		}
		line := tokens[let].GetLine()
		if names[line] == nil {
			names[line] = make(map[string]bool)
		}
		names[line][name] = true
	}
	return names
}

func lineEndsWithMaterializeKeyword(line string) bool {
	const keyword = "materialize"
	line = strings.TrimRight(line, " \t\r\f")
	if !strings.HasSuffix(line, keyword) {
		return false
	}
	start := len(line) - len(keyword)
	if start == 0 {
		return true
	}
	previous, _ := utf8.DecodeLastRuneInString(line[:start])
	return !isKQLIdentifierRune(previous) && previous != '.' && previous != '?'
}

func splitStatements(query string) []string {
	var statements []string
	start := 0
	depth := 0
	var quote byte
	verbatim := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(query) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '/' && i+1 < len(query) {
			switch query[i+1] {
			case '/':
				for i < len(query) && query[i] != '\r' && query[i] != '\n' {
					i++
				}
				continue
			case '*':
				if end := strings.Index(query[i+2:], "*/"); end >= 0 {
					i += end + 3
				} else {
					i = len(query)
				}
				continue
			}
		}
		if ch == '@' && i+1 < len(query) && (query[i+1] == '"' || query[i+1] == '\'') {
			quote = query[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				statements = append(statements, query[start:i])
				start = i + 1
			}
		}
	}
	statements = append(statements, query[start:])
	return statements
}

func extractDataSourcesFromStatement(statement string, letNames map[string]bool, allowLeadingSource bool, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	statement = trimKQLDataSourceStatementEdges(statement, budget)
	if isKQLSetStatement(statement, budget) {
		return nil
	}
	if isEntityGroupLetStatement(statement, budget) {
		return nil
	}
	for depth := 0; depth < 16; depth++ {
		inner, wrapped := parenthesizedQueryExpression(statement, budget)
		if !wrapped {
			break
		}
		statement = trimKQLDataSourceStatementEdges(inner, budget)
	}
	if strings.HasPrefix(statement, "(") {
		if _, indexed := indexedSource(statement, budget); indexed {
			return indexedSourceDependencies(statement, letNames, budget)
		}
	}
	statement = strings.TrimLeft(statement, " \t\r\n(),")
	statement = stripOuterParens(statement)
	if statement == "" {
		return nil
	}

	if _, rhs, ok := parseLetAssignment(statement, budget); ok {
		return extractDataSourcesFromStatement(rhs, letNames, true, budget)
	}

	lower := strings.ToLower(statement)
	switch {
	case hasKQLSourceOperatorPrefix(statement, "search", budget):
		selectors, recognized := parsedSearchTableSelectors(statement, budget)
		if !recognized {
			return nil
		}
		var sources []string
		for _, selector := range selectors {
			budget.step()
			if source := extractDataSourcesFromStatement(selector.text, letNames, true, budget); source != nil {
				for _, name := range source {
					budget.reserveOutput(1)
					sources = appendUnique(sources, name)
				}
			} else {
				budget.reserveOutput(1)
				sources = appendUnique(sources, strings.TrimSpace(selector.text))
			}
		}
		return sources
	case strings.HasPrefix(lower, "find in"):
		return extractParenthesizedSources(statement, "find in", letNames, budget)
	case hasSourceOperatorPrefix(lower, "union"):
		return extractUnionSources(statement, letNames, budget)
	case hasKQLSourceOperatorPrefix(statement, "join", budget):
		return extractJoinSources(statement, letNames, budget)
	case strings.HasPrefix(lower, "lookup "):
		// A lookup's right side has the form of a join's.
		return extractJoinSources("join "+statement[len("lookup "):], letNames, budget)
	}
	if strings.HasPrefix(statement, "(") && len(splitTopLevelPipeSegments(statement)) > 1 {
		// A parenthesized local pipeline is a source query in its own right.
		// Rescan its stages so a leading search operator is never mistaken for a
		// physical table name when the pipeline is nested under toscalar.
		return extractDataSourcesFromQuery(statement, letNames, budget)
	}

	if !allowLeadingSource {
		return nil
	}
	if source := qualifiedDataSource(statement, letNames, budget); source != "" {
		return []string{source}
	}
	if source := leadingDataSource(statement, letNames, budget); source != "" {
		return []string{source}
	}
	return nil
}

func isEntityGroupLetStatement(statement string, budget *parseBudget) bool {
	if budget == nil || !strings.Contains(statement, "entity_group") {
		return false
	}
	start := skipKQLSourceTrivia(statement, 0, len(statement), budget)
	if start >= len(statement) || !strings.EqualFold(statement[start:start+min(3, len(statement)-start)], "let") {
		return false
	}
	stream := preflight(statement, budget, false, nil)
	want := 0
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch want {
		case 0:
			if token.GetTokenType() != KQLLexerLET {
				return false
			}
		case 1:
			if !entityGroupBindingIdentifier(token.GetTokenType()) {
				return false
			}
		case 2:
			if token.GetTokenType() != KQLLexerASSIGN {
				return false
			}
		case 3:
			if token.GetTokenType() != KQLLexerIDENTIFIER || token.GetText() != "entity_group" {
				return false
			}
		case 4:
			return token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN
		}
		want++
	}
	return false
}

func trimKQLDataSourceStatementEdges(statement string, budget *parseBudget) string {
	start := skipKQLSourceTrivia(statement, 0, len(statement), budget)
	end := len(statement)
	for end > start && isKQLSpaceByte(statement[end-1]) {
		budget.step()
		end--
	}
	if end-start >= 2 && statement[end-2:end] == "*/" {
		return trimKQLTriviaEdges(statement[start:end], budget)
	}
	return statement[start:end]
}

func hasKQLSourceOperatorPrefix(text, keyword string, budget *parseBudget) bool {
	if len(text) <= len(keyword) || !strings.EqualFold(text[:len(keyword)], keyword) {
		return false
	}
	budget.step()
	next, _ := utf8.DecodeRuneInString(text[len(keyword):])
	if isKQLIdentifierRune(next) {
		return false
	}
	if next == '(' {
		return true
	}
	return skipKQLSourceTrivia(text, len(keyword), len(text), budget) > len(keyword)
}

// qualifiedDataSource returns the table a statement starts with when it is
// written in another scope, such as workspace("w").T, app("a").T or
// cluster("c").database("d").T, or named by table("T").
func qualifiedDataSource(statement string, _ map[string]bool, budgets ...*parseBudget) string {
	budget := suppliedBudget(budgets)
	rest := strings.TrimSpace(statement)
	scoped := false
	for {
		open := strings.IndexByte(rest, '(')
		if open <= 0 || !isSimpleIdentifier(rest[:open]) {
			break
		}
		tableLiteral := strings.TrimSpace(rest[:open]) == "table"
		close := findMatchingParen(rest, open)
		if close < 0 {
			if tableLiteral {
				sourceAbort("unterminated table identity literal")
			}
			return ""
		}
		if tableLiteral {
			name, tail, ok := identityLiteral(rest[open+1:close], budget)
			if !ok || strings.TrimSpace(tail) != "" || name == "" {
				sourceAbort("unsupported constant table identity literal")
			}
			return name
		}
		if close+1 >= len(rest) || rest[close+1] != '.' {
			return ""
		}
		rest, scoped = rest[close+2:], true
	}
	if !scoped {
		return ""
	}
	// A qualified table followed by a member accessor no longer names that
	// member as a physical table. Explicit table() literals returned above.
	if _, opaque := indexedSource(statement, budget); opaque {
		return ""
	}
	// An explicitly qualified entity is not a local let reference.
	return leadingDataSource(rest, nil, budget)
}

func extractParenthesizedSources(statement, keyword string, letNames map[string]bool, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	rest := strings.TrimSpace(statement[len(keyword):])
	open := strings.Index(rest, "(")
	if open < 0 {
		return nil
	}
	open += len(statement) - len(rest)
	close := findMatchingParen(statement, open)
	if close < 0 {
		return nil
	}
	var sources []string
	for _, part := range splitCommaList(statement[open+1 : close]) {
		if source := sourcePositionDataSource(part, letNames, budget); source != "" {
			sources = appendUnique(sources, source)
		}
	}
	return sources
}

func extractUnionSources(statement string, letNames map[string]bool, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	// Authored input still contains union options. Use the same validated header
	// spans as normalization so comments around an assignment cannot turn its
	// option name or value into a table operand during portable inventory.
	scannerRecorder := &kqlSourceRecorder{Budget: budget}
	spans := scanUnionParameterSpans(statement, scannerRecorder)
	if hasMalformedUnionParameters(spans) {
		return nil
	}
	withoutParameters := removeUnionParameterSpans(statement, spans, nil)
	rest := skipOperatorParameters(strings.TrimSpace(withoutParameters[len("union"):]))
	var sources []string
	for _, part := range splitCommaList(rest) {
		part = strings.TrimSpace(part)
		if inner, ok := parenthesizedQueryExpression(part, budget); ok {
			// A union leg may be a complete query expression. Inventory its
			// authored tables through the same bounded scanner used for a query
			// root, rather than treating the operator word inside the parens as
			// a table name. This also preserves joins, lets, and dynamic markers.
			for depth := 0; depth < 16; depth++ {
				unwrapped, wrapped := parenthesizedQueryExpression(inner, budget)
				if !wrapped {
					break
				}
				inner = unwrapped
			}
			for _, source := range extractDataSourcesFromQuery(inner, letNames, budget) {
				sources = appendUnique(sources, source)
			}
			continue
		}
		if _, _, call := unqualifiedSourceCall(part, budget); call && qualifiedDataSource(part, letNames, budget) == "" {
			continue
		}
		if source := sourcePositionDataSource(part, letNames, budget); source != "" {
			sources = appendUnique(sources, source)
		}
	}
	return sources
}

// parenthesizedQueryExpression returns the contents when statement consists
// of one balanced parenthesized query expression, allowing KQL trivia around
// it. The scan charges for each inspected byte and uses the shared budgeted
// lexical scanner so comments and literals cannot alter the wrapper boundary.
func parenthesizedQueryExpression(statement string, budget *parseBudget) (string, bool) {
	budget = suppliedBudget([]*parseBudget{budget})
	start := skipKQLSourceTrivia(statement, 0, len(statement), budget)
	if start >= len(statement) || statement[start] != '(' {
		return "", false
	}
	depth := 0
	for i := start; i < len(statement); i++ {
		budget.step()
		if next, ok := skipKQLLexicalRegion(statement, i, len(statement), budget); ok {
			i = next - 1
			continue
		}
		switch statement[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if skipKQLSourceTrivia(statement, i+1, len(statement), budget) == len(statement) {
					return statement[start+1 : i], true
				}
				return "", false
			}
		}
	}
	return "", false
}

// operatorParameter matches one leading Name=Value parameter of a join or
// union, such as kind=inner or withsource = SourceTable.
var operatorParameter = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\s*=\s*[^\s(),]+\s*`)

// skipOperatorParameters drops the leading parameters, so that a parameter
// name written with spaces around "=" is never read as a table.
func skipOperatorParameters(text string) string {
	for {
		loc := operatorParameter.FindStringIndex(text)
		if loc == nil {
			return text
		}
		text = text[loc[1]:]
	}
}

func extractJoinSources(statement string, letNames map[string]bool, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	if len(statement) < len("join") || !strings.EqualFold(statement[:len("join")], "join") {
		return nil
	}
	rest := statement[len("join"):]
	rest = rest[skipKQLSourceTrivia(rest, 0, len(rest), budget):]
	rest = skipOperatorParameters(strings.TrimSpace(rest))
	open := skipKQLSourceTrivia(rest, 0, len(rest), budget)
	if open < len(rest) && rest[open] == '(' {
		close := findKQLMatchingParen(rest, open, budget)
		if close > open {
			inner := trimKQLTriviaEdges(rest[open+1:close], budget)
			return extractDataSourcesFromQuery(inner, letNames, budget)
		}
	}
	if source := leadingDataSource(rest[open:], letNames, budget); source != "" {
		if kqlJoinMissingOperandBeforeOn(rest[open:], budget) {
			return nil
		}
		return []string{source}
	}
	return nil
}

func kqlJoinMissingOperandBeforeOn(text string, budget *parseBudget) bool {
	start := skipKQLSourceTrivia(text, 0, len(text), budget)
	if start+2 > len(text) || text[start:start+2] != "on" {
		return false
	}
	after := start + 2
	if after < len(text) {
		r, _ := utf8.DecodeRuneInString(text[after:])
		if isKQLIdentifierRune(r) {
			return false
		}
	}
	// A real table named `on` can still be represented when it is quoted, or
	// when followed by its own ON clause (`join on on Id`). Without that second
	// clause token, a leading unquoted `on` is the join predicate introducer,
	// not an authored table operand.
	next := skipKQLSourceTrivia(text, after, len(text), budget)
	if next+2 <= len(text) && text[next:next+2] == "on" {
		end := next + 2
		if end == len(text) {
			return false
		}
		r, _ := utf8.DecodeRuneInString(text[end:])
		if !isKQLIdentifierRune(r) {
			return false
		}
	}
	return next < len(text)
}

func findKQLMatchingParen(text string, open int, budget *parseBudget) int {
	if open < 0 || open >= len(text) || text[open] != '(' {
		return -1
	}
	depth := 0
	for at := open; at < len(text); {
		budget.step()
		if next, ok := skipKQLLexicalRegion(text, at, len(text), budget); ok {
			at = next
			continue
		}
		switch text[at] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return at
			}
		}
		at++
	}
	return -1
}

func trimKQLTriviaEdges(text string, budget *parseBudget) string {
	start := skipKQLSourceTrivia(text, 0, len(text), budget)
	last := start
	for at := start; at < len(text); {
		budget.step()
		if strings.ContainsRune(" \t\r\n", rune(text[at])) {
			at++
			continue
		}
		if isKQLCommentStart(text, at, len(text)) {
			next, _ := skipKQLLexicalRegion(text, at, len(text), budget)
			at = next
			continue
		}
		if next, ok := skipKQLLexicalRegion(text, at, len(text), budget); ok {
			at = next
			last = at
			continue
		}
		at++
		last = at
	}
	return text[start:last]
}

func sourcePositionDataSource(statement string, letNames map[string]bool, budget *parseBudget) string {
	// Union operands can wrap a source or pipeline in parentheses. Restore the
	// first-source inventory without recursively interpreting the inner query.
	statement = stripOuterParens(strings.TrimSpace(statement))
	if strings.HasPrefix(strings.TrimSpace(statement), "(") && strings.ContainsAny(statement, "[.") {
		if _, indexed := indexedSource(statement, budget); indexed {
			if sources := indexedSourceDependencies(statement, letNames, budget); len(sources) == 1 {
				return sources[0]
			}
			return ""
		}
	}
	statement = skipLeadingKQLComments(statement, budget)
	i := 0
	for i < len(statement) {
		budget.step()
		if statement[i] != '(' && !strings.ContainsRune(" \t\r\n", rune(statement[i])) {
			break
		}
		i++
	}
	statement = statement[i:]
	if source := qualifiedDataSource(statement, letNames, budget); source != "" {
		return source
	}
	return leadingDataSource(statement, letNames, budget)
}

func skipLeadingKQLComments(text string, budget *parseBudget) string {
	at := 0
	for at < len(text) {
		budget.step()
		if text[at] == ' ' || text[at] == '\t' || text[at] == '\r' || text[at] == '\n' || text[at] == '(' {
			at++
			continue
		}
		if at+1 < len(text) && text[at] == '/' && text[at+1] == '/' {
			at += 2
			for at < len(text) && text[at] != '\r' && text[at] != '\n' {
				budget.step()
				at++
			}
			continue
		}
		if at+1 < len(text) && text[at] == '/' && text[at+1] == '*' {
			at += 2
			for at+1 < len(text) && (text[at] != '*' || text[at+1] != '/') {
				budget.step()
				at++
			}
			if at+1 < len(text) {
				at += 2
			}
			continue
		}
		break
	}
	return text[at:]
}

func leadingDataSource(statement string, letNames map[string]bool, budgets ...*parseBudget) string {
	budget := suppliedBudget(budgets)
	statement = strings.TrimSpace(statement)
	if strings.Contains(statement, "[") {
		if _, ok := indexedSource(statement, budget); ok {
			return ""
		}
	}
	if strings.Contains(statement, "[") && strings.Contains(statement, ".") {
		if _, ok := dottedQuotedSource(statement, budget); ok {
			return ""
		}
	}
	if strings.HasPrefix(statement, "[") {
		end, _, valid := columnNameSpan(statement, 0, budget)
		if !valid {
			return ""
		}
		tail, valid := letHeaderTrivia(statement, end, budget)
		if !valid {
			return ""
		}
		if tail < len(statement) && !strings.ContainsRune("|,;)", rune(statement[tail])) && !hasKeywordPrefix(strings.ToLower(statement[tail:]), "on") {
			return ""
		}
		name, valid := decodedColumnName(statement[:end], budget)
		if !valid || name == "" || letNames[name] {
			return ""
		}
		// Quoting makes keywords, dots, spaces and literal-like names explicit
		// identifiers. Keep authored spelling elsewhere; only inventory is decoded.
		return name
	}
	// Calls name computations or table-valued functions, not physical tables.
	// Recognized constant/qualified selectors are handled before this fallback.
	if open := strings.IndexByte(statement, '('); open > 0 {
		name := strings.TrimSpace(statement[:open])
		if isSimpleIdentifier(name) {
			return ""
		}
	}
	lower := strings.ToLower(statement)
	if fields := strings.Fields(lower); len(fields) > 0 {
		for _, command := range []string{
			"where", "project", "project-away", "extend", "summarize", "order", "sort",
			"take", "top", "count", "render", "evaluate", "mv-expand", "mv-apply",
			"parse", "distinct", "lookup", "print", "range", "datatable",
			"externaldata", "dynamic", "pack_array", "pack", "bag_pack",
			"limit", "serialize", "sample", "getschema", "as", "invoke", "consume",
			"facet", "reduce", "fork", "scan", "partition", "filter", "mvexpand",
		} {
			if fields[0] == command || strings.HasPrefix(fields[0], command+"(") {
				return ""
			}
		}
	}
	end := len(statement)
	for i, ch := range statement {
		if ch == '|' || ch == ',' || ch == '(' || ch == ')' || ch == '[' || ch == ']' || ch == ';' || ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			end = i
			break
		}
	}
	return cleanDataSourceToken(statement[:end], letNames)
}

func cleanDataSourceToken(token string, letNames map[string]bool) string {
	token = strings.TrimSpace(token)
	token = strings.Trim(token, " \t\r\n,;()[]")
	if idx := strings.LastIndex(token, "."); idx >= 0 && idx+1 < len(token) {
		token = token[idx+1:]
	}
	if !isPortableDataSourceCandidate(token, letNames) {
		return ""
	}
	return token
}

func isPortableDataSourceCandidate(token string, letNames map[string]bool) bool {
	if token == "" || !isSimpleIdentifier(token) {
		return false
	}
	if letNames[token] {
		return false
	}
	lower := strings.ToLower(token)
	switch lower {
	// This check is used only at source positions. T and t are authored
	// table identifiers, not normalizer placeholders or Boolean literals.
	case "dummytable", "lookuptable", "alltables", "true", "false":
		return false
	}
	if _, err := strconv.ParseFloat(token, 64); err == nil {
		return false
	}
	return true
}

func findMatchingParen(s string, open int) int {
	if open < 0 || open >= len(s) || s[open] != '(' {
		return -1
	}
	depth := 0
	var quote byte
	verbatim := false
	for i := open; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(s) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'') {
			quote = s[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '(' {
			depth++
			continue
		}
		if ch == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// extractPortableConditions extracts translatable conditions from KQL shapes
// that parse successfully but do not produce portable predicates in the tree walker.
const portableLetPredicateScopeNote = "portable predicate extraction skipped let-scoped filters because their source pipeline ownership is unavailable"
const scalarScopedFilterNote = "boolean-expression: scalar subquery filters belong to a separate pipeline, so no complete expression can be published"

const parseWhereExpressionIncompleteNote = "boolean-expression: parse-where can filter rows whose pattern does not match, so no complete expression can be published"
const mvApplyExpressionIncompleteNote = "boolean-expression: mv-apply on-clause filters can remove rows but are not represented, so no complete expression can be published"

func extractPortableConditionsWithBindings(originalQuery, normalizedQuery string, allowGenericKeyword bool, letBindings string) ([]Condition, string) {
	originalQuery = stripKQLComments(originalQuery)
	normalizedQuery = stripKQLComments(normalizedQuery)
	if conditions := extractPortableRootPredicatesWithBindings(originalQuery, letBindings); len(conditions) > 0 {
		return conditions, portablePredicateExtractionNote
	}
	if conditions := extractPortableRootPredicatesWithBindings(normalizedQuery, letBindings); len(conditions) > 0 {
		return conditions, portablePredicateExtractionNote
	}
	if containsExternalDataLet(letBindings) || !allowGenericKeyword {
		return nil, ""
	}
	keyword := extractPortableKeyword(originalQuery)
	if keyword == "" {
		keyword = extractPortableKeyword(normalizedQuery)
	}
	if keyword == "" {
		return nil, ""
	}
	return []Condition{portableKeywordCondition(keyword)}, portableKeywordExtractionNote
}

func stripKQLComments(query string, budgets ...*parseBudget) string {
	var budget *parseBudget
	if len(budgets) > 0 {
		budget = suppliedBudget(budgets)
	}
	// Comment-masked input can pass through this helper more than once. Avoid
	// charging and scanning a second full copy when there are no comment
	// delimiters left to process.
	if !strings.Contains(query, "//") && !strings.Contains(query, "/*") {
		if budget != nil {
			budget.check()
		}
		return query
	}
	var masked []byte
	for i := 0; i < len(query); {
		if budget != nil {
			budget.step()
		}
		if next, ok := materializedBoolHintEnd(query, i, len(query), budget); ok {
			i = next
			continue
		}
		if isStringLiteralStart(query, i) {
			end := stringLiteralEnd(query, i)
			if end < 0 {
				break
			}
			i = end
			continue
		}

		end := i
		switch {
		case strings.HasPrefix(query[i:], "//"):
			end = i + 2
			for end < len(query) && query[end] != '\r' && query[end] != '\n' {
				end++
			}
		case strings.HasPrefix(query[i:], "/*"):
			if close := strings.Index(query[i+2:], "*/"); close >= 0 {
				end = i + 2 + close + 2
			} else {
				end = len(query)
			}
		}
		if end > i {
			if masked == nil {
				masked = []byte(query)
			}
			for j := i; j < end; j++ {
				// The mapped-source inventory has already charged this comment
				// byte by byte. Keep cancellation responsive during this repeated
				// masking pass without charging the same input work again.
				if budget != nil && (j-i)%256 == 0 {
					budget.check()
				}
				if query[j] != '\r' && query[j] != '\n' {
					masked[j] = ' '
				}
			}
			i = end
			continue
		}
		i++
	}
	if masked == nil {
		return query
	}
	return string(masked)
}

// A successfully parsed structured query can legitimately have no row filters.
// Keep generic keyword recovery for bare terms and unparsed input instead of
// inventing a search from computed values, aggregates, or an entire pipeline.
func hasStructuredKQLQuery(query IQueryContext, budget *parseBudget) bool {
	budget.step()
	if len(query.AllStatement()) != 0 {
		return true
	}
	if tabular := query.TabularExpression(); tabular != nil {
		return len(tabular.AllTabularOperator()) != 0 ||
			(tabular.TabularSource() != nil && tabular.TabularSource().TableName() == nil)
	}
	return false
}

// A normalized datatable may look like an ordinary placeholder table in the
// parse tree. Its authored source is still a structured tabular expression,
// even when it has no operators, so it must not enter bare-term recovery.
func hasGeneratedRootSource(query IQueryContext, extractor *conditionExtractor, budget *parseBudget) bool {
	budget.step()
	if query == nil || query.TabularExpression() == nil || query.TabularExpression().TabularSource() == nil {
		return false
	}
	return extractor.constructorSource(query.TabularExpression().TabularSource()).command != ""
}

// A complete root expression containing only a table reference is the shape
// where a single word is ambiguous with generic keyword recovery.
func hasRootBareTableExpression(query IQueryContext, budget *parseBudget) bool {
	budget.step()
	if query == nil || len(query.AllStatement()) != 0 {
		return false
	}
	tabular := query.TabularExpression()
	if tabular == nil || len(tabular.AllTabularOperator()) != 0 || tabular.TabularSource() == nil {
		return false
	}
	return tabular.TabularSource().TableName() != nil
}

// The normalized parse tree is insufficient here: earlier normalization may
// remove wildcard bytes. Authenticate the complete table-name token span back
// to authored input and recover one nonempty exact identity (including
// explicitly quoted literal-like names).
func authenticatedRootBareTableSource(query IQueryContext, owners *kqlSourceOwners, rawTokens []antlr.Token, budget *parseBudget) string {
	budget.step()
	if !hasRootBareTableExpression(query, budget) || owners == nil || owners.source == nil || len(owners.source.Occurrences) == 0 {
		return ""
	}
	tableName := query.TabularExpression().TabularSource().TableName()
	authored, ok := owners.authoredContext(tableName, budget)
	if !ok {
		return ""
	}
	tableSpan, ok := owners.contextSpan(tableName)
	if !ok {
		return ""
	}
	authoredSpan, ok := owners.authoredOrigin(tableSpan, budget)
	if !ok {
		return ""
	}
	rootSpan := owners.source.Occurrences[0].Span
	originalBytes := newKQLRuneByteIndex(owners.source.Original, budget)
	if !isExactRootTableNameSyntax(authored, budget) {
		return ""
	}
	identity := exactRootTableIdentity(authored, budget)
	if identity == "" {
		return ""
	}
	terminatorSeen := false
	for _, token := range rawTokens {
		budget.step()
		if token == nil || token.GetTokenType() == antlr.TokenEOF || token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		start, stop := token.GetStart(), token.GetStop()
		if start < 0 || stop < start || stop+1 >= len(originalBytes) {
			return ""
		}
		span := kqlByteSpan{originalBytes[start], originalBytes[stop+1]}
		if span.Start >= rootSpan.Start && span.End <= rootSpan.End && span.Start >= authoredSpan.Start && span.End <= authoredSpan.End {
			continue
		}
		// Kusto permits one optional statement terminator after a query. It is
		// the only default-channel token allowed outside the authored table name.
		if token.GetText() == ";" && !terminatorSeen && span.Start >= authoredSpan.End && span.Start >= rootSpan.Start {
			terminatorSeen = true
			continue
		}
		return ""
	}
	return identity
}

func isExactRootTableNameSyntax(authored string, budget *parseBudget) bool {
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(authored, budget, true, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{budget: budget}
	parser.AddErrorListener(parserErrors)
	tree := parser.Query()
	return len(lexerErrors.errors) == 0 && len(parserErrors.errors) == 0 && len(tree.AllStatement()) == 0 &&
		tree.TabularExpression() != nil && len(tree.TabularExpression().AllTabularOperator()) == 0 &&
		tree.TabularExpression().TabularSource() != nil && tree.TabularExpression().TabularSource().TableName() != nil
}

// Read explicit piped searches from the parse tree, rather than treating an
// arbitrary string literal (or search-like text in a comment) as a filter.
func extractParsedKQLSearchKeyword(query IQueryContext, budget *parseBudget) string {
	budget.step()
	if tabular := query.TabularExpression(); tabular != nil {
		for _, operator := range tabular.AllTabularOperator() {
			budget.step()
			if search := operator.SearchOperator(); search != nil && search.SearchPredicate() != nil {
				if keyword, _, ok := parseStringLiteral(search.SearchPredicate().GetText()); ok && !looksLikeURL(keyword) {
					return keyword
				}
			}
		}
	}
	return ""
}

func portableKeywordCondition(keyword string) Condition {
	return Condition{
		Field:     "_keyword_",
		Operator:  "contains",
		Value:     keyword,
		PipeStage: 1,
		LogicalOp: "AND",
	}
}

func extractPortableRootPredicatesWithBindings(query, letBindings string) []Condition {
	return extractPortableRootPredicatesWithLists(query, extractLetLists(letBindings))
}

func extractPortablePredicatesWithLists(query string, lists map[string][]string) []Condition {
	var conditions []Condition
	for _, expr := range extractWhereExpressions(query) {
		expr = trimPortablePredicateUnionLegTail(expr)
		for _, part := range splitBooleanConditions(expr) {
			cond, ok := parsePortablePredicate(part, lists)
			if !ok {
				continue
			}
			if !containsCondition(conditions, cond) {
				conditions = append(conditions, cond)
			}
		}
	}
	return conditions
}

// Parenthesized union legs can leave the leg-closing `)` and following union
// operands in the same pipe-delimited segment as a let-local where expression.
// Trim only a close parenthesis that is unmatched within the predicate text;
// balanced grouping and function-call parentheses remain part of the predicate.
func trimPortablePredicateUnionLegTail(expression string) string {
	depth := 0
	for i := 0; i < len(expression); {
		if isStringLiteralStart(expression, i) {
			end := stringLiteralEnd(expression, i)
			if end < 0 {
				return expression
			}
			i = end
			continue
		}
		switch expression[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return strings.TrimSpace(expression[:i])
			}
			depth--
		}
		i++
	}
	return strings.TrimSpace(expression)
}

func extractPortableRootPredicatesWithLists(query string, lists map[string][]string) []Condition {
	var conditions []Condition
	for _, segment := range splitTopLevelPipeSegments(query) {
		segment = strings.TrimSpace(segment)
		if len(segment) < len("where ") || !strings.HasPrefix(strings.ToLower(segment), "where ") {
			continue
		}
		expr := strings.TrimSpace(strings.TrimSuffix(segment[len("where "):], ";"))
		for _, part := range splitBooleanConditions(expr) {
			condition, ok := parsePortablePredicate(part, lists)
			if ok && !containsCondition(conditions, condition) {
				conditions = append(conditions, condition)
			}
		}
	}
	return conditions
}

func portableLetPredicates(bindings []LetStatement, fullQuery string, referenced map[int]bool, budget *parseBudget) []Condition {
	if len(bindings) == 0 {
		return nil
	}
	if referenced != nil && len(referenced) == 0 {
		return nil
	}
	budget.reserveWork(len(fullQuery))
	lists := extractLetLists(fullQuery)
	var conditions []Condition
	for index, binding := range bindings {
		if referenced != nil && !referenced[index] {
			continue
		}
		budget.reserveWork(len(binding.Expression))
		expression := scanPortableLetExpression(binding.Expression, budget)
		for _, condition := range extractPortablePredicatesWithLists(expression, lists) {
			if !containsCondition(conditions, condition) {
				conditions = append(conditions, condition)
			}
		}
	}
	return conditions
}

func referencedLetContainsFilter(bindings []LetStatement, referenced map[int]bool, budget *parseBudget) bool {
	for index, binding := range bindings {
		budget.step()
		if !referenced[index] {
			continue
		}
		expression := scanPortableLetExpression(binding.Expression, budget)
		lexerErrors := &errorListener{budget: budget}
		stream := preflight(expression, budget, true, lexerErrors)
		if len(lexerErrors.errors) > 0 {
			return true
		}
		for _, token := range stream.GetAllTokens() {
			budget.step()
			if token.GetChannel() == antlr.TokenDefaultChannel &&
				(token.GetTokenType() == KQLLexerWHERE || token.GetTokenType() == KQLLexerSEARCH) {
				return true
			}
		}
	}
	return false
}

func referencedLetHasMvApplySubqueryFilters(bindings []LetStatement, referenced map[int]bool, budget *parseBudget) bool {
	for index, binding := range bindings {
		budget.step()
		if !referenced[index] {
			continue
		}
		lexerErrors := &errorListener{budget: budget}
		// Reachable binding tokens were already charged while resolving their
		// let dependencies. This second lexical pass is still charged as work,
		// but must not charge the same token stream to the cumulative token cap.
		stream := preflight(binding.Expression, budget, false, lexerErrors)
		if hasMvApplySubqueryFilters(stream.GetAllTokens(), 0, budget) {
			return true
		}
	}
	return false
}

// hasMvApplySubqueryFilters detects row-filter stages only inside the matched
// on-clause subquery of a pipeline mv-apply operator. A leading where/search/
// filter applies directly to the implicit subquery input; later filters are
// recognized at pipeline boundaries. Lexer tokens exclude comments and strings.
func hasMvApplySubqueryFilters(tokens []antlr.Token, sourceStart int, budget *parseBudget) bool {
	for i := 0; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetStart() < sourceStart || token.GetTokenType() != KQLLexerMV_APPLY {
			continue
		}
		previous := previousDefaultTokenType(tokens, i, budget)
		if previous != KQLLexerPIPE {
			continue
		}
		on := -1
		for j := i + 1; j < len(tokens); j++ {
			budget.step()
			if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			typ := tokens[j].GetTokenType()
			if typ == KQLLexerPIPE || typ == KQLLexerSEMICOLON || typ == antlr.TokenEOF {
				break
			}
			if typ == KQLLexerON {
				on = j
				break
			}
		}
		if on < 0 {
			continue
		}
		open := -1
		for j := on + 1; j < len(tokens); j++ {
			budget.step()
			if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
				continue
			}
			typ := tokens[j].GetTokenType()
			if typ == KQLLexerLPAREN {
				open = j
				break
			}
			if typ == KQLLexerPIPE || typ == KQLLexerSEMICOLON || typ == antlr.TokenEOF {
				break
			}
		}
		if open < 0 {
			continue
		}
		if mvApplyBodyHasFilters(tokens, open, budget) {
			return true
		}
	}
	return false
}

type mvApplyFilterScanFrame struct {
	active                 bool
	operatorStart          bool
	tabularParenAllowed    bool
	mvApplyHeader          bool
	mvApplyBodyParenNeeded bool
}

// mvApplyBodyHasFilters follows tabular subquery parentheses and excludes
// scalar-expression parentheses. In particular, a filter inside toscalar()
// is part of that scalar computation, while a leading filter in a nested
// mv-apply ON body is a row filter for the nested tabular input.
func mvApplyBodyHasFilters(tokens []antlr.Token, open int, budget *parseBudget) bool {
	var frames [128]mvApplyFilterScanFrame
	depth := 1
	frames[0] = mvApplyFilterScanFrame{active: true, operatorStart: true}
	for i := open + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := token.GetTokenType()
		frame := &frames[depth-1]
		if typ == antlr.TokenEOF {
			return false
		}
		if typ == KQLLexerRPAREN {
			depth--
			if depth == 0 {
				return false
			}
			continue
		}
		if typ == KQLLexerLPAREN {
			if depth >= len(frames) {
				// Fail closed if an unusually deep expression exceeds our fixed
				// context stack rather than claiming the outer expression is safe.
				return true
			}
			mvApplyBody := frame.mvApplyBodyParenNeeded
			childActive := frame.active && (frame.operatorStart || frame.tabularParenAllowed || frame.mvApplyBodyParenNeeded)
			frames[depth] = mvApplyFilterScanFrame{active: childActive, operatorStart: childActive}
			frame.operatorStart = false
			frame.mvApplyBodyParenNeeded = false
			if mvApplyBody {
				frame.mvApplyHeader = false
			}
			depth++
			continue
		}
		if typ == KQLLexerPIPE {
			frame.operatorStart = frame.active
			frame.tabularParenAllowed = false
			frame.mvApplyHeader = false
			frame.mvApplyBodyParenNeeded = false
			continue
		}
		if !frame.active {
			continue
		}
		if frame.operatorStart {
			filterAlias := false
			// Kusto's filter alias is lexed as an identifier. A following pipe,
			// close-paren, or EOF instead indicates the table name `filter`.
			if typ == KQLLexerIDENTIFIER && strings.EqualFold(token.GetText(), "filter") {
				nextType := nextDefaultTokenType(tokens, i, budget)
				filterAlias = nextType != KQLLexerPIPE && nextType != KQLLexerRPAREN && nextType != antlr.TokenEOF
			}
			if typ == KQLLexerWHERE || typ == KQLLexerSEARCH || typ == KQLLexerPARSE_WHERE || filterAlias {
				return true
			}
			switch typ {
			case KQLLexerUNION, KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerFORK, KQLLexerFACET, KQLLexerPARTITION:
				frame.tabularParenAllowed = true
			case KQLLexerMV_APPLY:
				frame.mvApplyHeader = true
				frame.tabularParenAllowed = false
			}
			frame.operatorStart = false
			continue
		}
		if frame.mvApplyHeader && typ == KQLLexerON {
			frame.mvApplyBodyParenNeeded = true
		}
	}
	return false
}

const forkFacetExpressionIncompleteNote = "boolean-expression: fork or facet branches have scoped filters, so no complete expression can be published"

// scanParseWhereAndForkFacetFilters examines authored tokens before the grammar can
// interpret a parenthesized branch's where(...) as a source function. Fork
// branches and facet's with-clause return separate result tables, so their
// filters cannot be combined with the surrounding pipeline's expression.
func scanParseWhereAndForkFacetFilters(tokens []antlr.Token, sourceStart int, budget *parseBudget) (bool, bool) {
	previous := -1
	foundBranch := false
	for i := 0; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := token.GetTokenType()
		if token.GetStart() >= sourceStart && previous == KQLLexerPIPE && typ == KQLLexerPARSE_WHERE {
			return true, foundBranch
		}
		if !foundBranch && token.GetStart() >= sourceStart && previous == KQLLexerPIPE && (typ == KQLLexerFORK || typ == KQLLexerFACET) {
			if typ == KQLLexerFORK {
				j := nextDefaultTokenIndex(tokens, i+1, budget)
				lastEnd := i
				for j < len(tokens) {
					// Named branches are allowed by Kusto, even if a particular
					// parser version diagnoses the surrounding syntax.
					if tokens[j].GetTokenType() != KQLLexerLPAREN {
						eq := nextDefaultTokenIndex(tokens, j+1, budget)
						if eq >= len(tokens) || tokens[eq].GetTokenType() != KQLLexerASSIGN {
							break
						}
						j = nextDefaultTokenIndex(tokens, eq+1, budget)
						if j >= len(tokens) || tokens[j].GetTokenType() != KQLLexerLPAREN {
							break
						}
					}
					end, filtered := forkFacetBranchHasFilter(tokens, j, budget)
					if filtered {
						foundBranch = true
						break
					}
					if end >= len(tokens) {
						return false, foundBranch
					}
					lastEnd = end
					j = nextDefaultTokenIndex(tokens, end+1, budget)
				}
				if !foundBranch && lastEnd > i {
					i, previous = lastEnd, KQLLexerRPAREN
					continue
				}
			} else {
				end := i
				for j := i + 1; j < len(tokens); j++ {
					budget.step()
					if tokens[j].GetChannel() != antlr.TokenDefaultChannel {
						continue
					}
					switch tokens[j].GetTokenType() {
					case KQLLexerPIPE, KQLLexerSEMICOLON, antlr.TokenEOF:
						j = len(tokens)
					case KQLLexerWITH:
						open := nextDefaultTokenIndex(tokens, j+1, budget)
						if open < len(tokens) && tokens[open].GetTokenType() == KQLLexerLPAREN {
							branchEnd, filtered := forkFacetBranchHasFilter(tokens, open, budget)
							if filtered {
								foundBranch = true
								break
							}
							end = branchEnd
							j = len(tokens)
						}
					}
				}
				if end >= len(tokens) {
					return false, foundBranch
				}
				if !foundBranch && end > i {
					i, previous = end, KQLLexerRPAREN
					continue
				}
			}
		}
		previous = typ
	}
	return false, foundBranch
}

func nextDefaultTokenIndex(tokens []antlr.Token, start int, budget *parseBudget) int {
	for start < len(tokens) {
		budget.step()
		if tokens[start].GetChannel() == antlr.TokenDefaultChannel {
			break
		}
		start++
	}
	return start
}

// open is the branch's opening parenthesis. Check only operator positions:
// start of the branch or immediately after a pipeline separator. Strings,
// comments and field names inside scalar expressions cannot trigger it.
func forkFacetBranchHasFilter(tokens []antlr.Token, open int, budget *parseBudget) (int, bool) {
	depth := 1
	operatorStart := true
	// Parenthesized inputs to these tabular operators can themselves filter
	// rows. Parentheses in ordinary stage arguments instead contain scalar
	// expressions, including toscalar() and in-subqueries; filters inside
	// those computations are not predicates on the branch's output rows.
	scalarArguments := false
	scalarDepth := 0
	// The preflight nesting limit is lower than this fixed stack; keeping the
	// enclosing stage restores union/join ownership after each nested input.
	var enclosingScalarArguments [128]bool
	for i := open + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		typ := token.GetTokenType()
		if operatorStart && scalarDepth == 0 {
			if typ == KQLLexerWHERE || typ == KQLLexerPARSE_WHERE || typ == KQLLexerIDENTIFIER && token.GetText() == "filter" {
				return i, true
			}
			if typ != KQLLexerLPAREN {
				switch typ {
				case KQLLexerUNION, KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerFORK, KQLLexerFACET, KQLLexerPARTITION, KQLLexerMV_APPLY:
					scalarArguments = false
				default:
					scalarArguments = true
				}
			}
		}
		switch typ {
		case KQLLexerLPAREN:
			if depth >= len(enclosingScalarArguments) {
				return i, true
			}
			enclosingScalarArguments[depth] = scalarArguments
			depth++
			if scalarArguments && scalarDepth == 0 {
				scalarDepth = depth
			}
		case KQLLexerRPAREN:
			if scalarDepth == depth {
				scalarDepth = 0
			}
			depth--
			if depth == 0 {
				return i, false
			}
			scalarArguments = enclosingScalarArguments[depth]
		case antlr.TokenEOF:
			return len(tokens), false
		}
		operatorStart = typ == KQLLexerPIPE || typ == KQLLexerLPAREN && scalarDepth == 0 && !scalarArguments
	}
	return len(tokens), false
}

func previousDefaultTokenType(tokens []antlr.Token, index int, budget *parseBudget) int {
	for index--; index >= 0; index-- {
		budget.step()
		if tokens[index].GetChannel() == antlr.TokenDefaultChannel {
			return tokens[index].GetTokenType()
		}
	}
	return -1
}

func nextDefaultTokenType(tokens []antlr.Token, index int, budget *parseBudget) int {
	for index++; index < len(tokens); index++ {
		budget.step()
		if tokens[index].GetChannel() == antlr.TokenDefaultChannel {
			return tokens[index].GetTokenType()
		}
	}
	return antlr.TokenEOF
}

func referencedLetHasOpaquePartitionFilters(bindings []LetStatement, referenced map[int]bool, budget *parseBudget) bool {
	for index, binding := range bindings {
		budget.step()
		if !referenced[index] {
			continue
		}
		lexerErrors := &errorListener{budget: budget}
		// The reachable declaration has already contributed its tokens. Charge
		// this diagnostic scan as work, without charging them a second time.
		stream := preflight(binding.Expression, budget, false, lexerErrors)
		if partitionBodyHasOpaqueFilters(stream.GetAllTokens(), 0, budget) {
			return true
		}
	}
	return false
}

func scanPortableLetExpression(expression string, budget *parseBudget) string {
	expression = flattenMaterializeCalls(expression, budget)
	for {
		unwrapped := stripFullyWrappedTabularExpression(expression, budget)
		if unwrapped != expression {
			expression = unwrapped
			continue
		}
		return stripKQLComments(expression, budget)
	}
}

// Flatten only lexer-recognized materialize tabular calls in a let expression.
// This exposes the authored tabular pipeline to the portable predicate scanner,
// including calls followed by more pipeline stages, while excluding strings
// and comments and preserving the argument bytes exactly.
func flattenMaterializeCalls(expression string, budget *parseBudget) string {
	for {
		lexerErrors := &errorListener{budget: budget}
		stream := preflight(expression, budget, true, lexerErrors)
		if len(lexerErrors.errors) > 0 {
			return expression
		}
		tokens := stream.GetAllTokens()
		flattened := false
		for i, token := range tokens {
			budget.step()
			if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() != KQLLexerMATERIALIZE {
				continue
			}
			open := i + 1
			for open < len(tokens) && tokens[open].GetChannel() != antlr.TokenDefaultChannel {
				budget.step()
				open++
			}
			if open >= len(tokens) || tokens[open].GetTokenType() != KQLLexerLPAREN {
				continue
			}
			depth, close := 0, -1
			for j := open; j < len(tokens); j++ {
				budget.step()
				nested := tokens[j]
				if nested.GetChannel() != antlr.TokenDefaultChannel {
					continue
				}
				switch nested.GetTokenType() {
				case KQLLexerLPAREN:
					depth++
				case KQLLexerRPAREN:
					depth--
					if depth == 0 {
						close = j
						j = len(tokens)
					}
				}
			}
			if close <= open+1 {
				continue // malformed or zero-argument; leave it to normal diagnostics.
			}
			byteOffsets := newKQLRuneByteIndex(expression, budget)
			start := token.GetStart()
			argStart := tokens[open].GetStop() + 1
			argEnd := tokens[close].GetStart()
			end := tokens[close].GetStop() + 1
			if start < 0 || argStart < start || argEnd < argStart || end < argEnd || end >= len(byteOffsets) {
				sourceAbort("materialize argument source span unavailable")
			}
			startByte, argStartByte := byteOffsets[start], byteOffsets[argStart]
			argEndByte, endByte := byteOffsets[argEnd], byteOffsets[end]
			newLength := len(expression) - (endByte - startByte)
			budget.reserveWork(newLength)
			var builder strings.Builder
			builder.Grow(newLength)
			builder.WriteString(expression[:startByte])
			builder.WriteString(expression[argStartByte:argEndByte])
			builder.WriteString(expression[endByte:])
			expression = builder.String()
			flattened = true
			break
		}
		if !flattened {
			return expression
		}
	}
}

// Remove only parentheses proven by lexer tokens to wrap the complete let RHS.
// This keeps the predicate scanner from including the wrapper's trailing ')'
// in its final comparison while preserving comments, literals, and the exact
// authored bytes inside the wrapper.
func stripFullyWrappedTabularExpression(expression string, budget *parseBudget) string {
	trimmed := strings.TrimSpace(expression)
	if len(trimmed) < 2 || trimmed[0] != '(' || trimmed[len(trimmed)-1] != ')' {
		return expression
	}
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(expression, budget, true, lexerErrors)
	if len(lexerErrors.errors) > 0 {
		return expression
	}
	tokens := stream.GetAllTokens()
	first, last := -1, -1
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 || tokens[first].GetTokenType() != KQLLexerLPAREN || tokens[last].GetTokenType() != KQLLexerRPAREN {
		return expression
	}
	startToken, endToken := first, last
	lastOpen, lastClose := -1, -1
	for startToken < endToken {
		depth := 0
		matchingLast := false
		for i := startToken; i <= endToken; i++ {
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
					matchingLast = i == endToken
					i = endToken + 1
				}
			}
		}
		if !matchingLast {
			break
		}
		lastOpen, lastClose = startToken, endToken
		startToken++
		for startToken < endToken && tokens[startToken].GetChannel() != antlr.TokenDefaultChannel {
			startToken++
		}
		endToken--
		for endToken > startToken && tokens[endToken].GetChannel() != antlr.TokenDefaultChannel {
			endToken--
		}
	}
	if lastOpen < 0 {
		return expression
	}
	// ANTLR token offsets count Unicode code points, so translate them before
	// slicing the UTF-8 source and keep all interior trivia byte-for-byte.
	byteOffsets := newKQLRuneByteIndex(expression, budget)
	start := tokens[lastOpen].GetStop() + 1
	end := tokens[lastClose].GetStart()
	if start < 0 || end < start || end >= len(byteOffsets) {
		sourceAbort("wrapped let expression source span unavailable")
	}
	return expression[byteOffsets[start]:byteOffsets[end]]
}

func portableLetPredicatesHaveUnscopedEntries(letPredicates, rootPredicates []Condition) bool {
	for _, condition := range letPredicates {
		if !containsCondition(rootPredicates, condition) {
			return true
		}
	}
	return false
}

func rootReferencedLetBindings(query IQueryContext, bindings []LetStatement, usedTabularFunctions *tabularUDFUsage, budget *parseBudget, represented map[int]bool, analysis *kqlDeclarationAnalysis) (map[int]bool, bool) {
	referenced := make(map[int]bool)
	if query == nil || len(bindings) == 0 {
		return referenced, false
	}
	canonical := make(map[int]antlr.Tree)
	canonicalFunction := make(map[int]bool)
	if analysis != nil {
		ordinal := 0
		for _, declaration := range analysis.declarations {
			budget.step()
			if strings.HasPrefix(declaration.binding.id, "let@") {
				budget.reserveWork(2)
				canonical[ordinal] = analysis.contexts[declaration.binding.declarationToken]
				canonicalFunction[ordinal] = declaration.binding.function
				ordinal++
			}
		}
	}
	byName := make(map[string][]int, len(bindings))
	for index, binding := range bindings {
		budget.step()
		byName[binding.Name] = appendTemporary(byName[binding.Name], budget, index)
	}
	queue := make([]int, 0, len(bindings))
	currentLimit := len(bindings)
	uncertain := false
	ownedTraversal := false
	resolve := func(name string, limit int) (int, bool) {
		budget.step()
		name = decodeKQLIdentifier(name, budget)
		indexes := byName[name]
		for i := len(indexes) - 1; i >= 0; i-- {
			budget.step()
			if indexes[i] < limit {
				return indexes[i], false
			}
		}
		// A definition can only see declarations already in scope. If a matching
		// declaration appears later, its intended binding cannot be inferred
		// safely from the source alone; report uncertainty without attributing the
		// future declaration's predicates to this reference.
		return -1, !ownedTraversal && len(indexes) > 0
	}
	match := func(name string) {
		index, unresolved := resolve(name, currentLimit)
		if unresolved {
			uncertain = true
		}
		if index >= 0 && !referenced[index] {
			referenced[index] = true
			queue = appendTemporary(queue, budget, index)
		}
	}
	// Unsupported source syntax can mention a binding without exposing a native
	// table-reference node. Treat a lexical match only as possible dependency,
	// never as an edge from which to emit predicates. Known literal bindings
	// cannot hide tabular filters. Tokens exclude comments and string contents.
	mayHideBinding := func(text string, shadowed ...map[string]bool) bool {
		text = scanPortableLetExpression(text, budget)
		budget.reserveWork(len(text))
		cleaned := strings.TrimSpace(stripKQLComments(text, budget))
		// Constructor schema names and row literals cannot be source edges.
		// Keep scanning any following operators, which may have real inputs.
		if hasKQLSourceOperatorPrefix(cleaned, "datatable", budget) || hasKQLSourceOperatorPrefix(cleaned, "externaldata", budget) {
			segments := splitTopLevelPipeSegments(cleaned)
			text = strings.Join(segments[1:], "|")
		}
		// A qualified physical source is not a local binding, but later
		// operators can still contain opaque references to declarations.
		segments := splitTopLevelPipeSegments(text)
		for _, scope := range []string{"table", "database", "cluster", "workspace", "app"} {
			if hasKQLSourceOperatorPrefix(strings.TrimSpace(segments[0]), scope, budget) && qualifiedDataSource(segments[0], nil, budget) != "" {
				text = strings.Join(segments[1:], "|")
				break
			}
		}
		stream := preflight(text, budget, false, &errorListener{budget: budget})
		tokens := stream.GetAllTokens()
		var syntax map[int]bool
		candidates := make(map[int]bool)
		for at, token := range tokens {
			budget.step()
			if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != KQLLexerIDENTIFIER && token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER && len(byName[token.GetText()]) > 0 {
				budget.reserveWork(1)
				candidates[at] = true
			}
		}
		if len(candidates) > 0 {
			syntax = opaqueLetSyntaxTokens(tokens, candidates, budget)
		}
		previous, consumedThrough := -1, -1
		for at, token := range tokens {
			budget.step()
			if token.GetChannel() != antlr.TokenDefaultChannel || at <= consumedThrough {
				continue
			}
			prior := previous
			previous = token.GetTokenType()
			if syntax[token.GetStart()] && token.GetTokenType() != KQLLexerIDENTIFIER && token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
				continue
			}
			// Keywords and normalization-sensitive compound spellings can also
			// name declarations. Never search inside a literal token.
			switch token.GetTokenType() {
			case KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING,
				KQLLexerDATETIME_LITERAL, KQLLexerTIMESPAN_LITERAL, KQLLexerDYNAMIC_LITERAL, KQLLexerGUID_LITERAL, KQLLexerNULL:
				continue
			}
			if token.GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
				spelling := token.GetText()
				compatible := len(spelling) > 0
				for i := 0; i < len(spelling); i++ {
					budget.step()
					// Compound keyword tokens (project-away, etc.) and
					// numeric-normalization tokens retain one authored name.
					if !isIdentChar(spelling[i]) && spelling[i] != '-' {
						compatible = false
						break
					}
				}
				if !compatible || spelling == "-" {
					continue
				}
			}
			if prior == KQLLexerPIPE {
				continue // pipeline operator names do not reference declarations
			}
			if prior == KQLLexerDOT || prior == KQLLexerQUESTIONDOT {
				continue // a member name is not a lexical let reference
			}
			next := at + 1
			for next < len(tokens) && tokens[next].GetChannel() != antlr.TokenDefaultChannel {
				budget.step()
				next++
			}
			name := token.GetText()
			if len(shadowed) > 0 && shadowed[0][decodeKQLIdentifier(name, budget)] {
				continue // a function formal shadows outer lets throughout its body
			}
			if (prior == KQLLexerLPAREN || prior == KQLLexerCOMMA) && next < len(tokens) && tokens[next].GetTokenType() == KQLLexerASSIGN {
				continue // named-argument labels identify a parameter, not a let value
			}
			composite := false
			// Numeric-leading authored identifiers can be split into several
			// lexer tokens before normalization prepends an underscore.
			if len(name) > 0 && name[0] >= '0' && name[0] <= '9' {
				end := token.GetStop()
				for next < len(tokens) && tokens[next].GetStart() == end+1 {
					part := tokens[next].GetText()
					compatible := len(part) > 0
					for i := 0; i < len(part); i++ {
						budget.step()
						if !isIdentChar(part[i]) {
							compatible = false
							break
						}
					}
					if !compatible {
						break
					}
					budget.reserveWork(len(name) + len(part))
					name += part
					end = tokens[next].GetStop()
					next++
					composite = true
				}
			}
			if composite {
				consumedThrough = next - 1
				previous = tokens[consumedThrough].GetTokenType()
			}
			if next < len(tokens) && tokens[next].GetTokenType() == KQLLexerLPAREN {
				continue // the function name is not its tabular argument
			}
			// Numeric and boolean tokens normally denote values. A postfix
			// selector on the atom (possibly parenthesized) is the evidence
			// that their identifier-compatible spelling may hide a source.
			switch token.GetTokenType() {
			case KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER,
				KQLLexerHEX_NUMBER, KQLLexerTIMESPAN_SHORT, KQLLexerTRUE, KQLLexerFALSE:
				if composite {
					break
				}
				postfix, before := next, at-1
				for postfix < len(tokens) && tokens[postfix].GetTokenType() == KQLLexerRPAREN {
					for before >= 0 && tokens[before].GetChannel() != antlr.TokenDefaultChannel {
						budget.step()
						before--
					}
					if before < 0 || tokens[before].GetTokenType() != KQLLexerLPAREN {
						break
					}
					caller := before - 1
					for caller >= 0 && tokens[caller].GetChannel() != antlr.TokenDefaultChannel {
						budget.step()
						caller--
					}
					if caller >= 0 {
						spelling := tokens[caller].GetText()
						if len(spelling) > 0 && (isIdentChar(spelling[0]) || tokens[caller].GetTokenType() == KQLLexerRPAREN || tokens[caller].GetTokenType() == KQLLexerQUOTED_IDENTIFIER) {
							break // this close belongs to a call, not atom wrapping
						}
					}
					before--
					postfix++
					for postfix < len(tokens) && tokens[postfix].GetChannel() != antlr.TokenDefaultChannel {
						budget.step()
						postfix++
					}
					budget.step()
				}
				if postfix >= len(tokens) || (tokens[postfix].GetTokenType() != KQLLexerDOT && tokens[postfix].GetTokenType() != KQLLexerQUESTIONDOT && tokens[postfix].GetTokenType() != KQLLexerLBRACKET && tokens[postfix].GetTokenType() != KQLLexerQUOTED_IDENTIFIER) {
					continue
				}
			}
			candidates := []string{name}
			if composite {
				budget.reserveWork(len(name) + 1)
				candidates = append(candidates, "_"+name)
			}
			for _, candidate := range candidates {
				index, unresolved := resolve(candidate, currentLimit)
				if unresolved {
					return true
				}
				if index >= 0 {
					expression := bindings[index].Expression
					if _, opaque := indexedSource(expression, budget); opaque && !referencedLetContainsFilter([]LetStatement{bindings[index]}, map[int]bool{0: true}, budget) {
						hidden := false
						for _, dependency := range indexedSourceDependencies(expression, nil, budget) {
							budget.step()
							if prior, _ := resolve(dependency, index); prior >= 0 {
								hidden = true
								break
							}
						}
						if !hidden {
							continue
						}
					}
					if _, literal := parseLetConstant(expression, budget); !literal {
						return true
					}
				}
			}
		}
		return false
	}
	functionCallArgumentsMayHideBinding := func(call IFunctionCallContext) bool {
		if call == nil || call.ArgumentList() == nil {
			return false
		}
		for _, argument := range call.ArgumentList().AllArgument() {
			budget.step()
			if argument.Expression() != nil && mayHideBinding(argument.Expression().GetText()) {
				return true
			}
		}
		return false
	}
	handleTabularFunctionCall := func(call IFunctionCallContext) {
		if call == nil {
			return
		}
		if name := functionCallBindingName(call, budget); name != "" && usedTabularFunctions != nil {
			if usedTabularFunctions.functions[name] {
				match(name)
				if functionCallArgumentsMayHideBinding(call) {
					uncertain = true
				}
				return
			}
		}
		if mayHideBinding(call.GetText()) {
			uncertain = true
		}
	}
	matchSource := func(name string) {
		match(name)
		// Exact quoted identities may contain dots. Explicitly qualified
		// physical sources and member names are not local declaration bases.
		if len(byName[decodeKQLIdentifier(name, budget)]) == 0 && strings.Contains(name, ".") && mayHideBinding(name) {
			uncertain = true
		}
	}
	var visitTabular func(ITabularExpressionContext)
	visitTabular = func(tabular ITabularExpressionContext) {
		budget.step()
		if tabular == nil {
			return
		}
		if source := tabular.TabularSource(); source != nil {
			if len(source.AllPostfixOperator()) > 0 {
				if mayHideBinding(source.GetText()) {
					uncertain = true
				}
				return
			}
			if source.TableName() != nil {
				matchSource(source.TableName().GetText())
			} else if call := source.FunctionCall(); call != nil {
				handleTabularFunctionCall(call)
			} else if source.TabularExpression() == nil && source.MaterializeExpression() == nil && source.Datatable() == nil && mayHideBinding(source.GetText()) {
				uncertain = true
			}
			if source.TabularExpression() != nil {
				visitTabular(source.TabularExpression())
			}
			if materialize := source.MaterializeExpression(); materialize != nil {
				visitTabular(materialize.TabularExpression())
			}
		}
		for _, operator := range tabular.AllTabularOperator() {
			budget.step()
			if invoke := operator.InvokeOperator(); invoke != nil {
				handleTabularFunctionCall(invoke.FunctionCall())
			}
			union := operator.UnionOperator()
			if union != nil && union.UnionTables() != nil {
				for _, table := range union.UnionTables().AllUnionTable() {
					budget.step()
					if table.TableName() != nil {
						matchSource(table.TableName().GetText())
					}
					if table.TabularExpression() != nil {
						visitTabular(table.TabularExpression())
					}
				}
			}
			for _, child := range []antlr.ParserRuleContext{operator.JoinOperator(), operator.LookupOperator()} {
				if child == nil {
					continue
				}
				if lookup, ok := child.(*LookupOperatorContext); ok && ownedTraversal && analysis != nil && lookup.LPAREN() != nil {
					tokens := analysis.contextTokens(lookup, budget)
					open := sort.Search(len(tokens), func(i int) bool {
						budget.step()
						return tokens[i].GetTokenIndex() >= lookup.LPAREN().GetSymbol().GetTokenIndex()
					})
					if open < len(tokens) {
						if close := matchingParen(tokens, open, budget); close > open {
							var actual strings.Builder
							for _, token := range tokens[open+1 : close] {
								budget.step()
								text := token.GetText()
								budget.reserveWork(len(text))
								actual.WriteString(text)
							}
							text := actual.String()
							if _, opaque := indexedSource(stripOuterParens(text), budget); opaque {
								if mayHideBinding(text) {
									uncertain = true
								}
								continue
							}
						}
					}
				}
				if source, ok := child.(interface {
					TableName() ITableNameContext
					TabularExpression() ITabularExpressionContext
				}); ok {
					if source.TableName() != nil {
						matchSource(source.TableName().GetText())
					}
					if nested := source.TabularExpression(); nested != nil {
						if _, opaque := indexedSource(stripOuterParens(nested.GetText()), budget); opaque {
							if mayHideBinding(nested.GetText()) {
								uncertain = true
							}
						} else {
							visitTabular(nested)
						}
					}
				}
			}
		}
	}
	visitTabular(query.TabularExpression())
	// A referenced let can be an alias for another tabular let. Follow only
	// source references from each reachable binding's parsed tabular AST; scalar
	// identifiers and string literals never create edges in this graph.
	for len(queue) > 0 {
		budget.step()
		index := queue[0]
		queue = queue[1:]
		binding := bindings[index]
		if represented[index] {
			if canonicalFunction[index] {
				continue
			}
			ownedTraversal = true
			// Owned predicates stay in their result; opaque dependency uncertainty
			// still follows the one authored declaration AST.
			if declaration, ok := canonical[index].(interface {
				FunctionParameters() IFunctionParametersContext
				TabularExpression() ITabularExpressionContext
				UnionOperator() IUnionOperatorContext
			}); ok {
				if declaration.FunctionParameters() != nil {
					ownedTraversal = false
					continue
				}
				currentLimit = index
				if tabular := declaration.TabularExpression(); tabular != nil {
					visitTabular(tabular)
				}
				if union := declaration.UnionOperator(); union != nil && union.UnionTables() != nil {
					for _, table := range union.UnionTables().AllUnionTable() {
						budget.step()
						if table.TableName() != nil {
							matchSource(table.TableName().GetText())
						}
						if table.TabularExpression() != nil {
							visitTabular(table.TabularExpression())
						}
					}
				}
			}
			ownedTraversal = false
			continue
		}
		currentLimit = index
		formalNames, functionShape := letFunctionFormalScope(binding.Expression, budget)
		var expressionQuery IQueryContext
		if !functionShape {
			expressionQuery = parseLetTabularExpression(binding.Expression, budget)
		}
		if expressionQuery != nil {
			visitTabular(expressionQuery.TabularExpression())
		} else if referencedLetContainsFilter([]LetStatement{binding}, map[int]bool{0: true}, budget) || mayHideBinding(binding.Expression, formalNames) {
			// A reachable unsupported body can hide dependencies even without a
			// local filter, for example (EarlierBinding)[key]. No dependency edge
			// or predicate ownership is inferred from this lexical possibility.
			uncertain = true
		}
	}
	return referenced, uncertain
}

func parseLetTabularExpression(expression string, budget *parseBudget) IQueryContext {
	expression = scanPortableLetExpression(expression, budget)
	if query := parseKQLQuery(expression, budget); query != nil {
		return query
	}
	// The grammar accepts UNION as a tabular operator but not as a standalone
	// source, although Kusto permits a union expression in a let binding. Add a
	// synthetic source solely to expose the union's real table references to the
	// existing AST walker; its source cannot create a let dependency.
	if startsWithUnionOperator(expression, budget) {
		const syntheticSource = "print __kql_scope_probe=1 | "
		budget.reserveWork(len(syntheticSource))
		return parseKQLQuery(syntheticSource+expression, budget)
	}
	return nil
}

func letFunctionFormalNames(expression string, budget *parseBudget) map[string]bool {
	names, _ := letFunctionFormalScope(expression, budget)
	return names
}

func letFunctionFormalScope(expression string, budget *parseBudget) (map[string]bool, bool) {
	// Function declarations begin with a parenthesized formal list followed by
	// the body token. Extract only identifiers that begin top-level parameter
	// segments; nested tabular-column names are deliberately excluded. This
	// token path handles quoted formals and compact {x} bodies, which the wrapper
	// query parser can reject even though the source lexer recognizes the shape.
	lexerErrors := &errorListener{budget: budget}
	tokens := preflight(expression, budget, true, lexerErrors).GetAllTokens()
	if len(lexerErrors.errors) != 0 {
		return nil, false
	}
	if !letFunctionFormalShape(tokens, budget) {
		return nil, false
	}
	// This filtered view is temporary metadata, but it still owns a backing
	// array. Reserve its worst-case size before allocating/appending.
	budget.reserveMetadata(len(tokens), 0)
	visible := make([]antlr.Token, 0, len(tokens))
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			visible = append(visible, token)
		}
	}
	open, close := -1, -1
	depth := 0
	for i, token := range visible {
		budget.step()
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			if open < 0 {
				open = i
			}
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				close = i
			}
		}
		if close >= 0 {
			break
		}
	}
	if open != 0 || close <= open {
		return nil, true
	}

	budget.reserveMetadata(1, 0) // map container
	parameters := make(map[string]bool)
	if open+1 == close {
		return parameters, true
	}
	segmentStart := open + 1
	segmentDepth := 0
	braceDepth := 0
	var runeBytes []int
	for i := segmentStart; i <= close; i++ {
		budget.step()
		if i < close {
			switch visible[i].GetTokenType() {
			case KQLLexerLPAREN:
				segmentDepth++
			case KQLLexerRPAREN:
				segmentDepth--
			case KQLLexerLBRACE:
				braceDepth++
			case KQLLexerRBRACE:
				braceDepth--
			}
		}
		if i != close && (visible[i].GetTokenType() != KQLLexerCOMMA || segmentDepth != 0 || braceDepth != 0) {
			continue
		}
		if segmentStart >= i || !validFunctionFormalSegment(expression, visible[segmentStart:i], budget, &runeBytes) {
			return nil, true
		}
		name := decodeKQLIdentifier(visible[segmentStart].GetText(), budget)
		budget.reserveMetadata(1, len(name))
		parameters[name] = true
		segmentStart = i + 1
	}
	return parameters, true
}

func validFunctionFormalSegment(expression string, tokens []antlr.Token, budget *parseBudget, runeBytes *[]int) bool {
	if len(tokens) < 3 || !isKQLNameToken(tokens[0]) || tokens[0].GetTokenType() == KQLLexerCLIENT_PARAMETER || tokens[1].GetTokenType() != KQLLexerCOLON {
		return false
	}
	index := 2
	if tokens[index].GetTokenType() == KQLLexerLPAREN {
		index++
		if index < len(tokens) && tokens[index].GetTokenType() == KQLLexerSTAR {
			index++
		} else {
			for {
				if index+2 >= len(tokens) || !isKQLNameToken(tokens[index]) || tokens[index].GetTokenType() == KQLLexerCLIENT_PARAMETER || tokens[index+1].GetTokenType() != KQLLexerCOLON || !isFunctionTypeNameToken(tokens[index+2]) {
					return false
				}
				index += 3
				if index >= len(tokens) || tokens[index].GetTokenType() != KQLLexerCOMMA {
					break
				}
				index++
			}
		}
		return index == len(tokens)-1 && tokens[index].GetTokenType() == KQLLexerRPAREN
	}
	if !isFunctionTypeNameToken(tokens[index]) {
		return false
	}
	index++
	if index == len(tokens) {
		return true
	}
	if tokens[index].GetTokenType() != KQLLexerASSIGN || index+1 == len(tokens) {
		return false
	}
	startRune, endRune := tokens[index+1].GetStart(), tokens[len(tokens)-1].GetStop()+1
	if startRune < 0 || endRune <= startRune {
		return false
	}
	if *runeBytes == nil {
		*runeBytes = newKQLRuneByteIndex(expression, budget)
	}
	if endRune >= len(*runeBytes) {
		return false
	}
	start, end := (*runeBytes)[startRune], (*runeBytes)[endRune]
	if start < 0 || end <= start || end > len(expression) {
		return false
	}
	const prefix = "print __kql_default_probe = "
	const suffix = ""
	value := expression[start:end]
	budget.reserveWork(len(prefix) + len(value) + len(suffix))
	return parseKQLQuery(prefix+value+suffix, budget) != nil
}

func isFunctionTypeNameToken(token antlr.Token) bool {
	if token == nil {
		return false
	}
	switch token.GetTokenType() {
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER,
		KQLLexerTYPE_BOOL, KQLLexerTYPE_DATETIME, KQLLexerTYPE_DECIMAL,
		KQLLexerTYPE_DOUBLE, KQLLexerTYPE_DYNAMIC, KQLLexerTYPE_GUID,
		KQLLexerTYPE_INT, KQLLexerTYPE_LONG, KQLLexerTYPE_REAL,
		KQLLexerTYPE_STRING, KQLLexerTYPE_TIMESPAN:
		return true
	default:
		return false
	}
}

func hasLetFunctionFormalShape(expression string, budget *parseBudget) bool {
	lexerErrors := &errorListener{budget: budget}
	tokens := preflight(expression, budget, true, lexerErrors).GetAllTokens()
	return len(lexerErrors.errors) == 0 && letFunctionFormalShape(tokens, budget)
}

func letFunctionFormalShape(tokens []antlr.Token, budget *parseBudget) bool {
	first := -1
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			first = i
			break
		}
	}
	if first < 0 || tokens[first].GetTokenType() != KQLLexerLPAREN {
		return false
	}
	depth := 0
	for i := first; i < len(tokens); i++ {
		token := tokens[i]
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				for j := i + 1; j < len(tokens); j++ {
					budget.step()
					if tokens[j].GetChannel() == antlr.TokenDefaultChannel && tokens[j].GetTokenType() != antlr.TokenEOF {
						kind := tokens[j].GetTokenType()
						return kind == KQLLexerLBRACE || kind == KQLLexerCLIENT_PARAMETER
					}
				}
				return false
			}
		}
	}
	return false
}

func parseKQLQuery(expression string, budget *parseBudget) IQueryContext {
	budget.reserveWork(len(expression))
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(expression, budget, true, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{budget: budget}
	parser.AddErrorListener(parserErrors)
	query := parser.Query()
	if len(lexerErrors.errors) > 0 || len(parserErrors.errors) > 0 || query == nil {
		return nil
	}
	return query
}

func startsWithUnionOperator(expression string, budget *parseBudget) bool {
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(expression, budget, true, lexerErrors)
	if len(lexerErrors.errors) > 0 {
		return false
	}
	for _, token := range stream.GetAllTokens() {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		return token.GetTokenType() == KQLLexerUNION
	}
	return false
}

func rootReferencesAnyLetBinding(referenced map[int]bool) bool {
	return len(referenced) > 0
}

func extractLetLists(query string) map[string][]string {
	lists := make(map[string][]string)
	for _, line := range strings.Split(normalizeNewlines(query), "\n") {
		name, rhs, ok := parseLetAssignment(strings.TrimSpace(line))
		if !ok {
			continue
		}
		if values, ok := parseDynamicList(rhs); ok {
			lists[strings.ToLower(name)] = values
		}
	}
	return lists
}

func extractWhereExpressions(query string) []string {
	var expressions []string
	for _, segment := range splitPipeSegments(normalizeNewlines(query)) {
		segment = strings.TrimSpace(segment)
		if len(segment) < len("where ") || !strings.HasPrefix(strings.ToLower(segment), "where ") {
			continue
		}
		expr := strings.TrimSpace(segment[len("where "):])
		expr = strings.TrimSuffix(expr, ";")
		expr = strings.TrimSpace(expr)
		if expr != "" {
			expressions = append(expressions, expr)
		}
	}
	return expressions
}

// splitPipeSegments splits on every pipe regardless of nesting. Predicate
// extraction depends on this: a parenthesised let-subquery such as
// "let H = (T | where MD5 in (IOC));" must still yield its inner "where"
// segments. Use splitTopLevelPipeSegments when nesting must be respected.
func splitPipeSegments(query string) []string {
	var segments []string
	start := 0
	var quote byte
	verbatim := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(query) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if next, ok := materializedBoolHintEnd(query, i, len(query), nil); ok {
			i = next - 1
			continue
		}
		if ch == '@' && i+1 < len(query) && (query[i+1] == '"' || query[i+1] == '\'') {
			quote = query[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '|' {
			segments = append(segments, query[start:i])
			start = i + 1
		}
	}
	segments = append(segments, query[start:])
	return segments
}

// splitTopLevelPipeSegments splits on pipes at paren depth zero only, so a
// parenthesised subquery stays intact. Data-source extraction needs this:
// "T | join (U | where x) on k" must keep "(U | where x)" together, otherwise
// the join operand is torn in half and U is never recognized as a source.
func splitTopLevelPipeSegments(query string) []string {
	var segments []string
	start := 0
	depth := 0
	var quote byte
	verbatim := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(query) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if next, ok := materializedBoolHintEnd(query, i, len(query), nil); ok {
			i = next - 1
			continue
		}
		if ch == '@' && i+1 < len(query) && (query[i+1] == '"' || query[i+1] == '\'') {
			quote = query[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 {
				segments = append(segments, query[start:i])
				start = i + 1
			}
		}
	}
	segments = append(segments, query[start:])
	return segments
}

func splitBooleanConditions(expr string) []string {
	expr = stripOuterParens(strings.TrimSpace(expr))
	var parts []string
	start := 0
	depth := 0
	var quote byte
	verbatim := false
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(expr) && expr[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(expr) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(expr) && (expr[i+1] == '"' || expr[i+1] == '\'') {
			quote = expr[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				if word := booleanAt(expr, i); word != "" {
					part := strings.TrimSpace(expr[start:i])
					if part != "" {
						parts = append(parts, splitBooleanConditions(part)...)
					}
					i += len(word) - 1
					start = i + 1
				}
			}
		}
	}
	tail := strings.TrimSpace(expr[start:])
	if tail != "" {
		tail = stripOuterParens(tail)
		tailLower := strings.ToLower(tail)
		if tail != expr && (strings.Contains(tailLower, " or ") || strings.Contains(tailLower, " and ")) {
			parts = append(parts, splitBooleanConditions(tail)...)
		} else {
			parts = append(parts, tail)
		}
	}
	return parts
}

func booleanAt(s string, idx int) string {
	for _, word := range []string{"and", "or"} {
		if idx+len(word) > len(s) || !strings.EqualFold(s[idx:idx+len(word)], word) {
			continue
		}
		if wordBoundary(s, idx-1) && wordBoundary(s, idx+len(word)) {
			return word
		}
	}
	return ""
}

func parsePortablePredicate(expr string, lists map[string][]string) (Condition, bool) {
	expr = strings.TrimSpace(stripOuterParens(expr))
	if expr == "" || strings.Contains(expr, "|") {
		return Condition{}, false
	}
	if condition, ok := parsePortableFunctionPredicate(expr, lists); ok {
		return condition, true
	}
	for _, op := range portablePredicateOperators() {
		idx := indexOperatorOutside(expr, op)
		if idx < 0 {
			continue
		}
		left := strings.TrimSpace(expr[:idx])
		right := strings.TrimSpace(expr[idx+len(op):])
		if !isSimpleIdentifier(left) || strings.EqualFold(left, "Timestamp") && strings.Contains(strings.ToLower(right), "ago(") {
			return Condition{}, false
		}
		valueReference := portableValueReference(right, lists)
		value, alternatives, ok := parsePortableValue(right, lists)
		if !ok {
			return Condition{}, false
		}
		rhs := portablePredicateOperand(right, valueReference, op)
		if rhs == nil || !portableListProjectionMatches(rhs, alternatives) {
			return Condition{}, false
		}
		return Condition{
			Field:          left,
			Operator:       op,
			Value:          value,
			RHS:            rhs,
			ValueReference: valueReference,
			Alternatives:   alternatives,
			PipeStage:      1,
			LogicalOp:      "AND",
		}, true
	}
	return Condition{}, false
}

func parsePortableFunctionPredicate(expr string, lists map[string][]string) (Condition, bool) {
	name, args, ok := parseFunctionCall(expr)
	if !ok {
		return Condition{}, false
	}
	switch strings.ToLower(name) {
	case "set_has_element":
		if len(args) != 2 {
			return Condition{}, false
		}
		field := strings.TrimSpace(args[0])
		if !isSimpleIdentifier(field) {
			return Condition{}, false
		}
		valueReference := portableValueReference(args[1], lists)
		value, alternatives, ok := parsePortableValue(args[1], lists)
		if !ok {
			return Condition{}, false
		}
		rhs := portableTypedOperandWithReference(args[1], valueReference)
		if rhs == nil || !portableListProjectionMatches(rhs, alternatives) {
			return Condition{}, false
		}
		return Condition{
			Field:          field,
			Operator:       "has",
			Value:          value,
			RHS:            rhs,
			ValueReference: valueReference,
			Alternatives:   alternatives,
			PipeStage:      1,
			LogicalOp:      "AND",
		}, true
	}
	return Condition{}, false
}

func parseFunctionCall(expr string) (string, []string, bool) {
	open := strings.Index(expr, "(")
	if open <= 0 || !strings.HasSuffix(strings.TrimSpace(expr), ")") {
		return "", nil, false
	}
	name := strings.TrimSpace(expr[:open])
	if !isSimpleIdentifier(name) {
		return "", nil, false
	}
	close := findMatchingParen(expr, open)
	if close < 0 || strings.TrimSpace(expr[close+1:]) != "" {
		return "", nil, false
	}
	return name, splitCommaList(expr[open+1 : close]), true
}

func portablePredicateOperators() []string {
	return []string{
		"matches regex",
		"!contains",
		"!startswith",
		"!endswith",
		"!hasprefix",
		"!hassuffix",
		"!in~",
		"!in",
		"has_any",
		"has_all",
		"startswith",
		"endswith",
		"hasprefix",
		"hassuffix",
		"contains_cs",
		"contains",
		"has_cs",
		"has",
		"in~",
		"in",
		"=~",
		"!~",
		"==",
		"!=",
		">=",
		"<=",
		">",
		"<",
	}
}

func parsePortableValue(raw string, lists map[string][]string) (string, []string, bool) {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), ";"))
	if raw == "" {
		return "", nil, false
	}
	if values, ok := parseListValue(raw, lists); ok {
		return values[0], values, true
	}
	if value, rest, ok := parseStringLiteral(raw); ok && strings.TrimSpace(rest) == "" {
		return value, nil, true
	}
	if values, ok := lists[strings.ToLower(raw)]; ok && len(values) > 0 {
		return values[0], values, true
	}
	if _, err := strconv.ParseFloat(raw, 64); err == nil {
		return raw, nil, true
	}
	lower := strings.ToLower(raw)
	if lower == "true" || lower == "false" {
		return lower, nil, true
	}
	return "", nil, false
}

func portableValueReference(raw string, lists map[string][]string) string {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), ";"))
	if raw == "" {
		return ""
	}
	if isSimpleIdentifier(raw) {
		if _, ok := lists[strings.ToLower(raw)]; ok {
			return raw
		}
	}
	if strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")") {
		body := strings.TrimSpace(raw[1 : len(raw)-1])
		if isSimpleIdentifier(body) {
			if _, ok := lists[strings.ToLower(body)]; ok {
				return body
			}
		}
	}
	return ""
}

func parseDynamicList(raw string) ([]string, bool) {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), ";"))
	return parseListValue(raw, nil)
}

func parseListValue(raw string, lists map[string][]string) ([]string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(raw), "dynamic(") && strings.HasSuffix(raw, ")") {
		raw = strings.TrimSpace(raw[len("dynamic(") : len(raw)-1])
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		raw = "(" + strings.TrimSpace(raw[1:len(raw)-1]) + ")"
	}
	if !strings.HasPrefix(raw, "(") || !strings.HasSuffix(raw, ")") {
		return nil, false
	}
	body := strings.TrimSpace(raw[1 : len(raw)-1])
	if body == "" {
		return nil, false
	}
	var values []string
	for _, item := range splitCommaList(body) {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if nested, ok := lists[strings.ToLower(item)]; ok {
			for _, value := range nested {
				values = appendUnique(values, value)
			}
			continue
		}
		if value, rest, ok := parseStringLiteral(item); ok && strings.TrimSpace(rest) == "" {
			values = appendUnique(values, value)
			continue
		}
		if _, err := strconv.ParseFloat(item, 64); err == nil {
			values = appendUnique(values, item)
		}
	}
	if len(values) == 0 {
		return nil, false
	}
	return values, true
}

func splitCommaList(body string) []string {
	var parts []string
	start := 0
	depth := 0
	var quote byte
	verbatim := false
	for i := 0; i < len(body); i++ {
		ch := body[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(body) && body[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(body) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(body) && (body[i+1] == '"' || body[i+1] == '\'') {
			quote = body[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, body[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, body[start:])
	return parts
}

func indexOperatorOutside(s, op string) int {
	for i := 0; i+len(op) <= len(s); i++ {
		idx := indexOutsideQuotesAndParens(s[i:], op)
		if idx < 0 {
			return -1
		}
		idx += i
		if !operatorHasWord(op) || wordBoundary(s, idx-1) && wordBoundary(s, idx+len(op)) {
			return idx
		}
		i = idx
	}
	return -1
}

func operatorHasWord(op string) bool {
	for i := 0; i < len(op); i++ {
		ch := op[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch == '_' {
			return true
		}
	}
	return false
}

func wordBoundary(s string, idx int) bool {
	return idx < 0 || idx >= len(s) || !isIdentChar(s[idx])
}

func stripOuterParens(s string) string {
	for {
		s = strings.TrimSpace(s)
		if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
			return s
		}
		depth := 0
		balanced := true
		var quote byte
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if quote != 0 {
				if ch == '\\' && i+1 < len(s) {
					i++
					continue
				}
				if ch == quote {
					quote = 0
				}
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				continue
			}
			if ch == '(' {
				depth++
			}
			if ch == ')' {
				depth--
				if depth == 0 && i != len(s)-1 {
					balanced = false
					break
				}
				if depth < 0 {
					balanced = false
					break
				}
			}
		}
		if !balanced || depth != 0 {
			return s
		}
		s = s[1 : len(s)-1]
	}
}

func containsCondition(conditions []Condition, condition Condition) bool {
	key := conditionKey(condition)
	for _, existing := range conditions {
		if conditionKey(existing) == key {
			return true
		}
	}
	return false
}

type portableConditionIdentity struct {
	computed, negated                                    bool
	field, operator, value, reference, alternatives, rhs string
}

func conditionKey(condition Condition) portableConditionIdentity {
	var alternatives strings.Builder
	for _, value := range condition.Alternatives {
		alternatives.WriteString(strconv.Itoa(len(value)))
		alternatives.WriteByte(':')
		alternatives.WriteString(value)
	}
	return portableConditionIdentity{
		computed: condition.IsComputed, negated: condition.Negated,
		field: condition.Field, operator: condition.Operator,
		value: condition.Value, reference: condition.ValueReference,
		alternatives: alternatives.String(), rhs: portableOperandIdentity(condition.RHS),
	}
}

// Portable and native predicates can have different ownership metadata. Match
// their operand semantics without conflating different types or constructors.
func portableOperandIdentity(operand *Operand) string {
	var key strings.Builder
	field := func(value string) {
		key.WriteString(strconv.Itoa(len(value)))
		key.WriteByte(':')
		key.WriteString(value)
	}
	var visit func(*Operand)
	visit = func(value *Operand) {
		if value == nil {
			key.WriteByte('0')
			return
		}
		key.WriteByte('1')
		field(string(value.Kind))
		field(value.Value)
		field(value.Binding)
		switch value.Kind {
		case OperandString, OperandNumber, OperandBool, OperandNull, OperandField, OperandList:
			// Source spelling and graph ownership do not change this value.
		default:
			// Constructors and unrecognized operands remain unevaluated.
			field(value.Type)
			field(value.Source)
		}
		key.WriteString(strconv.Itoa(len(value.Items)))
		key.WriteByte(':')
		for i := range value.Items {
			visit(&value.Items[i])
		}
	}
	visit(operand)
	return key.String()
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func extractPortableKeyword(query string) string {
	query = strings.TrimSpace(query)
	if isTrivialPortableQuery(query) {
		return ""
	}
	if term := extractLeadingSearchKeyword(query); term != "" {
		return term
	}
	if term := extractSearchKeyword(query); term != "" {
		return term
	}
	if containsExternalDataLet(query) {
		return ""
	}
	if ident := extractFinalIdentifier(query); ident != "" {
		return ident
	}
	if literal := firstStringLiteral(query); literal != "" {
		if looksLikeURL(literal) {
			return ""
		}
		return literal
	}
	return compactKeyword(query)
}

func containsExternalDataLet(query string) bool {
	for _, statement := range splitStatements(normalizeNewlines(query)) {
		_, rhs, ok := parseLetAssignment(strings.TrimSpace(statement))
		if ok && strings.HasPrefix(strings.ToLower(strings.TrimSpace(rhs)), "externaldata") {
			return true
		}
	}
	return false
}

func isTrivialPortableQuery(query string) bool {
	switch strings.ToLower(strings.TrimSpace(query)) {
	case "", "n/a", "na", "none", "tbd", "todo", "-":
		return true
	}
	return false
}

func extractSearchKeyword(query string) string {
	lower := strings.ToLower(query)
	idx := strings.Index(lower, "search in")
	if idx < 0 {
		return ""
	}
	rest := query[idx+len("search in"):]
	if close := strings.Index(rest, ")"); close >= 0 {
		rest = rest[close+1:]
	}
	if value, _, ok := parseStringLiteral(strings.TrimSpace(rest)); ok {
		return value
	}
	return ""
}

func extractLeadingSearchKeyword(query string) string {
	trimmed := strings.TrimSpace(query)
	if len(trimmed) < len("search") {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "search") {
		return ""
	}
	if len(trimmed) > len("search") && isIdentChar(trimmed[len("search")]) {
		return ""
	}

	rest := strings.TrimSpace(trimmed[len("search"):])
	if rest == "" {
		return ""
	}
	lowerRest := strings.ToLower(rest)
	if strings.HasPrefix(lowerRest, "kind=") {
		end := strings.IndexAny(rest, " \t\r\n")
		if end < 0 {
			return ""
		}
		rest = strings.TrimSpace(rest[end:])
		lowerRest = strings.ToLower(rest)
	}

	if strings.HasPrefix(lowerRest, "in ") || strings.HasPrefix(lowerRest, "in(") {
		open := strings.Index(rest, "(")
		if open < 0 {
			return ""
		}
		close := findMatchingParen(rest, open)
		if close <= open {
			return ""
		}
		rest = strings.TrimSpace(rest[close+1:])
	}
	if rest == "" || strings.HasPrefix(rest, "|") {
		return ""
	}
	value, _, ok := parseStringLiteral(rest)
	if !ok || looksLikeURL(value) {
		return ""
	}
	return value
}

func parseLetAssignment(line string, budgets ...*parseBudget) (string, string, bool) {
	return lexicalLetAssignment(line, suppliedBudget(budgets))
}

func extractFinalIdentifier(query string) string {
	lines := strings.Split(normalizeNewlines(query), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := trimLineComment(strings.TrimSpace(lines[i]))
		line = strings.TrimSuffix(line, ";")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "|") {
			continue
		}
		if isSimpleIdentifier(line) {
			return line
		}
		break
	}
	return ""
}

func firstStringLiteral(query string) string {
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch != '"' && ch != '\'' && (ch != '@' || i+1 >= len(query) || query[i+1] != '"' && query[i+1] != '\'') {
			continue
		}
		if value, _, ok := parseStringLiteral(query[i:]); ok {
			return value
		}
	}
	return ""
}

func parseStringLiteral(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	verbatim := false
	if raw[0] == '@' && len(raw) > 1 && (raw[1] == '"' || raw[1] == '\'') {
		verbatim = true
		raw = raw[1:]
	}
	if raw[0] != '"' && raw[0] != '\'' {
		return "", "", false
	}
	quote := raw[0]
	var b strings.Builder
	for i := 1; i < len(raw); i++ {
		ch := raw[i]
		if verbatim && ch == quote && i+1 < len(raw) && raw[i+1] == quote {
			b.WriteByte(quote)
			i++
			continue
		}
		if !verbatim && ch == '\\' && i+1 < len(raw) {
			i++
			b.WriteByte(raw[i])
			continue
		}
		if ch == quote {
			return b.String(), raw[i+1:], true
		}
		b.WriteByte(ch)
	}
	return "", "", false
}

func indexOutsideQuotesAndParens(s, token string) int {
	depth := 0
	var quote byte
	verbatim := false
	for i := 0; i+len(token) <= len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if verbatim && ch == quote && i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			if ch == '\\' && !verbatim && i+1 < len(s) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
				verbatim = false
			}
			continue
		}
		if ch == '@' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\'') {
			quote = s[i+1]
			verbatim = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && s[i:i+len(token)] == token {
			return i
		}
	}
	return -1
}

func trimLineComment(line string) string {
	var quote byte
	for i := 0; i+1 < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '/' && line[i+1] == '/' {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func normalizeNewlines(query string) string {
	return strings.ReplaceAll(query, "\r\n", "\n")
}

func isSimpleIdentifier(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if i == 0 && (ch >= '0' && ch <= '9' || ch == '.') {
			return false
		}
		if !isIdentChar(ch) && ch != '.' {
			return false
		}
	}
	return true
}

// Resolve case-sensitive or keyword-shaped identifiers only for an
// authenticated root table span. The portable text decoder intentionally
// treats keywords and Boolean literals case-insensitively in nested sources.
func exactRootTableIdentity(authored string, budget *parseBudget) string {
	lexerErrors := &errorListener{budget: budget}
	stream := preflight(authored, budget, true, lexerErrors)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parserErrors := &errorListener{budget: budget}
	parser.AddErrorListener(parserErrors)
	tree := parser.Query()
	if len(lexerErrors.errors) != 0 || len(parserErrors.errors) != 0 || len(tree.AllStatement()) != 0 || tree.TabularExpression() == nil || tree.TabularExpression().TabularSource() == nil {
		return ""
	}
	tableName := tree.TabularExpression().TabularSource().TableName()
	if tableName == nil {
		return ""
	}
	if quoted := tableName.QUOTED_IDENTIFIER(); quoted != nil {
		name, ok := decodedColumnName(quoted.GetText(), budget)
		if ok {
			return name
		}
		return ""
	}
	var identifier IIdentifierContext
	qualifiedIdentity := false
	if qualified := tableName.QualifiedTableName(); qualified != nil {
		qualifiedIdentity = true
		if quoted := qualified.QUOTED_IDENTIFIER(); quoted != nil {
			name, ok := decodedColumnName(quoted.GetText(), budget)
			if ok {
				return name
			}
			return ""
		}
		if terminal := qualified.WITH_SOURCE(); terminal != nil {
			return terminal.GetText()
		}
		identifier = qualified.Identifier()
	} else if database := tableName.DatabaseTableName(); database != nil {
		qualifiedIdentity = true
		// Unscoped dotted quoted paths can be dynamic property access, so
		// a schema-free parse cannot establish a physical table identity.
		if len(database.AllQUOTED_IDENTIFIER()) > 0 {
			return ""
		}
		all := database.AllIdentifier()
		if len(all) > 0 {
			identifier = all[len(all)-1]
		}
	} else {
		identifier = tableName.Identifier()
	}
	if identifier == nil {
		return ""
	}
	name := identifier.GetText()
	if !isSimpleIdentifier(name) || name == "true" || name == "false" {
		return ""
	}
	if (!qualifiedIdentity && isKustoNonIdentifierKeyword(name)) || (qualifiedIdentity && isKustoNonIdentifierPathKeyword(name)) {
		return ""
	}
	if _, err := strconv.ParseFloat(name, 64); err == nil {
		return ""
	}
	return name
}

// Kusto SyntaxFacts marks these exact lowercase keywords as unavailable for
// unquoted simple identifiers. Quoted names, qualified path terminals, and
// keywords marked CanBeIdentifier (such as count, take, parse, bool, guid,
// and uuid) remain valid names.
const kustoNonIdentifierKeywordCorpus = `
accumulate and anomalychart areachart as asc bagexpansion barchart between boolean by byte
cachingpolicy callout cancel card char columnchart contains contains_cs containscs cycles
dataexport datascope datatable date datetime decimal decodeblocks desc double dynamic earliest
encodingpolicy endswith endswith_cs expandoutput extent_tags_retention external_data externaldata
find first flags float force_remote harddelete hardretention has has_all has_any has_cs hasprefix
hasprefix_cs hassuffix hassuffix_cs hotcache in int int16 int32 int64 int8 invoke isfuzzy journal
kind ladderchart last latest like likecs linechart long materialize mdm missing nooptimization
notcontains notcontainscs notlike notlikecs of or others pathformat piechart pivotchart print
project queries query_results real relaxed restricted_view_access row_level_security rowstore
rowstore_references rowstore_sealinfo rowstorepolicy rowstores sample scatterchart seal seals search
set shards simple softdelete softretention sql stackedareachart startswith startswith_cs statistics
storedqueryresultcontainers string tablepurge time timechart timeline timepivot timespan title to
toscalar totable treemap uint uint16 uint32 uint64 uint8 ulong union uniqueid unrestrictedviewers
verbose viewers views where with_itemindex with_match_id with_source with_step_name withsource
writeaheadlog
`

var kustoNonIdentifierKeywords = func() map[string]struct{} {
	keywords := make(map[string]struct{})
	for _, keyword := range strings.Fields(kustoNonIdentifierKeywordCorpus) {
		keywords[keyword] = struct{}{}
	}
	return keywords
}()

func isKustoNonIdentifierKeyword(name string) bool {
	_, exists := kustoNonIdentifierKeywords[name]
	return exists
}

// Path selectors permit three additional keyword terminals that are not
// generally usable as identifiers. This follows QueryParser's
// ParseBarePathElementSelector exceptions.
func isKustoNonIdentifierPathKeyword(name string) bool {
	switch name {
	case "kind", "withsource", "with_source":
		return false
	default:
		return isKustoNonIdentifierKeyword(name)
	}
}

// Reject a lone unquoted keyword before recovery can reinterpret parser errors
// as generic prose or fabricate a datasource. A trailing semicolon is the
// only extra default-channel token accepted for this root-only check.
func hasSingleBareNonIdentifierKeyword(tokens []antlr.Token, budget *parseBudget) bool {
	name := ""
	terminatorSeen := false
	for _, token := range tokens {
		budget.step()
		if token == nil || token.GetTokenType() == antlr.TokenEOF || token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		if token.GetText() == ";" && name != "" && !terminatorSeen {
			terminatorSeen = true
			continue
		}
		if name != "" {
			return false
		}
		name = token.GetText()
	}
	return isKustoNonIdentifierKeyword(name)
}

func looksLikeURL(value string) bool {
	lower := strings.ToLower(value)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func compactKeyword(query string) string {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return ""
	}
	compact := strings.Join(fields, " ")
	if len(compact) > 160 {
		compact = strings.TrimSpace(compact[:160])
	}
	return compact
}

func extractExpressionListValues(ctx IExpressionListContext, budgets ...*parseBudget) []string {
	budget := suppliedBudget(budgets)
	budget.step()

	if ctx == nil {
		return nil
	}

	var values []string
	for _, expr := range ctx.AllExpression() {
		text := expr.GetText()
		if operand := recognizeKQLOperand(expr, budget); operand.literal {
			if items, _ := dynamicArrayItems(operand.rhs, budget); items != nil {
				for _, item := range items {
					values = appendTemporary(values, budget, extractValue(item.Source))
				}
				continue
			}
			text = operand.text
		}
		values = appendTemporary(values, budget, extractValue(text))
	}
	return values
}

// dynamicArrayItems reports whether operand is a dynamic value and, when it
// is an array of literals, returns its elements. Kusto flattens an array
// operand of in, has_any and has_all into the list of values.
func dynamicArrayItems(operand *Operand, budget *parseBudget) ([]Operand, bool) {
	if operand == nil || operand.Kind != OperandTyped || operand.Type != "dynamic" {
		return nil, false
	}
	body, ok := dynamicArrayBody(operand.Source)
	if !ok {
		return nil, true
	}
	count := 0
	if !visitListItems(body, budget, func(source string) bool { count++; return isScalarLiteral(source) }) || count == 0 {
		return nil, true
	}
	budget.reserveWork(count)
	items := make([]Operand, 0, count)
	if !visitListItems(body, budget, func(source string) bool {
		item := portableTypedOperand(source)
		if item == nil {
			return false
		}
		items = append(items, *item)
		return true
	}) {
		return nil, true
	}
	return items, true
}

// flattenDynamicArrays replaces each dynamic array of literals in items with
// its elements, so the items align with extractExpressionListValues.
func flattenDynamicArrays(items []Operand, budget *parseBudget) []Operand {
	budget.reserveWork(len(items))
	flat := make([]Operand, 0, len(items))
	for i := range items {
		if elements, _ := dynamicArrayItems(&items[i], budget); elements != nil {
			flat = appendTemporary(flat, budget, elements...)
			continue
		}
		flat = appendTemporary(flat, budget, items[i])
	}
	return flat
}

// groupORConditionsByExpression merges same-field conditions that are
// adjacent children of one OR node in expression into a single condition
// with Alternatives, returning the merged list and a raw-to-merged index
// map. It returns false when there is no expression to group by.
func groupORConditionsByExpression(conditions []Condition, expression *ConditionExpression, budgets ...*parseBudget) ([]Condition, []int, bool) {
	budget := suppliedBudget(budgets)
	budget.step()

	if expression == nil {
		return nil, nil, false
	}
	groupStart := make([]int, len(conditions))
	for i := range groupStart {
		groupStart[i] = i
	}
	var visit func(*ConditionExpression)
	visit = func(node *ConditionExpression) {
		budget.step()
		if node == nil {
			return
		}
		if node.Operator == BooleanOr {
			for i := 1; i < len(node.Children); i++ {
				prev, child := node.Children[i-1], node.Children[i]
				if prev.Operator != BooleanCondition || child.Operator != BooleanCondition {
					continue
				}
				first, index := groupStart[prev.ConditionIndex], child.ConditionIndex
				if index == prev.ConditionIndex+1 && index < len(conditions) && sameConditionGroup(conditions[first], conditions[index]) {
					groupStart[index] = first
				}
			}
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(expression)

	result := make([]Condition, 0, len(conditions))
	indexMap := make([]int, len(conditions))
	type group struct {
		values []string
		items  []Operand
		seen   map[string]bool
	}
	groups := make(map[int]*group)
	add := func(g *group, condition Condition) {
		values := conditionAlternatives(condition)
		if condition.RHS == nil {
			for _, value := range values {
				budget.step()
				key := "legacy:" + value
				if !g.seen[key] {
					g.seen[key] = true
					g.values = append(g.values, value)
				}
			}
			return
		}
		items := []Operand{*condition.RHS}
		if condition.RHS.Kind == OperandList {
			items = condition.RHS.Items
		}
		for i, item := range items {
			budget.step()
			key := operandIdentity(&item, budget)
			if g.seen[key] {
				continue
			}
			budget.reserveOutput(1)
			budget.reserveMetadata(0, len(key))
			g.seen[key] = true
			g.items = append(g.items, item)
			if i < len(values) {
				g.values = append(g.values, values[i])
			}
		}
	}
	for i, condition := range conditions {
		budget.step()
		if start := groupStart[i]; start != i {
			g := groups[start]
			if g == nil {
				g = &group{seen: make(map[string]bool)}
				groups[start] = g
				add(g, result[indexMap[start]])
			}
			add(g, condition)
			indexMap[i] = indexMap[start]
			continue
		}
		indexMap[i] = len(result)
		result = append(result, condition)
	}
	for start, g := range groups {
		budget.step()
		merged := &result[indexMap[start]]
		merged.Alternatives = g.values
		if merged.RHS != nil {
			merged.RHS = &Operand{Kind: OperandList, Items: g.items}
		}
	}
	for i := range result {
		result[i] = *cloneSemanticCondition(result[i], budget)
	}
	return result, indexMap, true
}

// groupORConditions groups consecutive OR conditions on the same field
func groupORConditions(conditions []Condition) []Condition {
	grouped, _ := groupORConditionsWithIndexMap(conditions)
	return grouped
}

func groupORConditionsWithIndexMap(conditions []Condition) ([]Condition, []int) {
	if len(conditions) == 0 {
		return conditions, nil
	}

	result := make([]Condition, 0, len(conditions))
	indexMap := make([]int, len(conditions))
	for i := range indexMap {
		indexMap[i] = -1
	}

	for i := 0; i < len(conditions); i++ {
		cond := conditions[i]

		// Look ahead for OR conditions on the same field
		if i+1 < len(conditions) && conditions[i+1].LogicalOp == "OR" && sameConditionGroup(cond, conditions[i+1]) && canMergeAlternativeGroup(conditions, i) {
			alternatives := conditionAlternatives(cond)
			items := conditionOperandItems(cond)

			j := i + 1
			for j < len(conditions) {
				next := conditions[j]
				if next.LogicalOp == "OR" && sameConditionGroup(cond, next) {
					alternatives = append(alternatives, conditionAlternatives(next)...)
					items = append(items, conditionOperandItems(next)...)
					j++
				} else {
					break
				}
			}

			if len(alternatives) > 1 {
				if cond.RHS == nil {
					cond.Alternatives = deduplicateConditionValues(alternatives)
				} else {
					cond.Alternatives, items = deduplicateTypedAlternatives(alternatives, items)
					cond.RHS = &Operand{Kind: OperandList, Items: items}
				}
				groupedIndex := len(result)
				result = append(result, cond)
				for rawIndex := i; rawIndex < j; rawIndex++ {
					indexMap[rawIndex] = groupedIndex
				}
				if j < len(conditions) && strings.EqualFold(conditions[j].LogicalOp, "OR") {
					conditions[j].LogicalOp = "AND"
				}
				i = j - 1 // skip the grouped conditions
				continue
			}
		}

		indexMap[i] = len(result)
		result = append(result, cond)
	}

	for i := range result {
		result[i] = *cloneSemanticCondition(result[i], nil)
	}
	return result, indexMap
}

func canMergeAlternativeGroup(conditions []Condition, index int) bool {
	if index == 0 || strings.EqualFold(conditions[index].LogicalOp, "OR") {
		return true
	}
	j := index + 1
	for j < len(conditions) && strings.EqualFold(conditions[j].LogicalOp, "OR") && sameConditionGroup(conditions[index], conditions[j]) {
		j++
	}
	return j == len(conditions) || strings.EqualFold(conditions[j].LogicalOp, "OR")
}

func sameConditionGroup(a, b Condition) bool {
	// Alternatives encode literal values on one field. References and computed
	// expressions need their complete predicates, even when names look alike.
	return a.Field == b.Field &&
		a.StageID == b.StageID &&
		a.InputScopeID == b.InputScopeID &&
		fieldBindingIdentity(a.FieldBinding) == fieldBindingIdentity(b.FieldBinding) &&
		a.Operator == b.Operator &&
		!a.Negated &&
		!b.Negated &&
		!a.IsComputed &&
		!b.IsComputed &&
		(a.RHS == nil && b.RHS == nil || a.RHS != nil && b.RHS != nil && a.RHS.Kind != OperandField && b.RHS.Kind != OperandField) &&
		a.ValueReference == "" &&
		b.ValueReference == "" &&
		a.SourceField == b.SourceField &&
		a.PipeStage == b.PipeStage &&
		a.Pipeline == b.Pipeline
}

func conditionAlternatives(cond Condition) []string {
	if len(cond.Alternatives) > 0 {
		return append([]string(nil), cond.Alternatives...)
	}
	return []string{cond.Value}
}

func deduplicateConditionValues(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

type conditionIdentity struct {
	stageID, inputScopeID, fieldBinding    string
	field, operator, value, valueReference string
	logicalOp, sourceField, alternatives   string
	negated, isComputed, alternativesNil   bool
	pipeStage, pipeline, alternativesLen   int
	rhs                                    string
}

func conditionDedupKey(cond Condition) conditionIdentity {
	var alternatives strings.Builder
	for _, value := range cond.Alternatives {
		alternatives.WriteString(strconv.Itoa(len(value)))
		alternatives.WriteByte(':')
		alternatives.WriteString(value)
	}
	return conditionIdentity{
		stageID: cond.StageID, inputScopeID: cond.InputScopeID, fieldBinding: fieldBindingIdentity(cond.FieldBinding),
		field: cond.Field, operator: cond.Operator, value: cond.Value,
		valueReference: cond.ValueReference, logicalOp: cond.LogicalOp,
		sourceField: cond.SourceField, alternatives: alternatives.String(),
		negated: cond.Negated, isComputed: cond.IsComputed,
		alternativesNil: cond.Alternatives == nil,
		pipeStage:       cond.PipeStage, pipeline: cond.Pipeline,
		alternativesLen: len(cond.Alternatives),
		rhs:             operandIdentity(cond.RHS),
	}
}

// DeduplicateConditions projects each exact field and pipeline to its latest
// pipe stage, then removes only identical conditions in original source order.
func DeduplicateConditions(conditions []Condition) []Condition {
	if len(conditions) == 0 {
		return conditions
	}
	type fieldPipeline struct {
		field    string
		pipeline int
	}
	latest := make(map[fieldPipeline]int, len(conditions))
	for _, cond := range conditions {
		key := fieldPipeline{cond.Field, cond.Pipeline}
		if stage, ok := latest[key]; !ok || cond.PipeStage > stage {
			latest[key] = cond.PipeStage
		}
	}
	result := make([]Condition, 0, len(conditions))
	seen := make(map[conditionIdentity]bool, len(conditions))
	for _, cond := range conditions {
		if cond.PipeStage != latest[fieldPipeline{cond.Field, cond.Pipeline}] {
			continue
		}
		key := conditionDedupKey(cond)
		if !seen[key] {
			seen[key] = true
			copy := cond
			copy.Alternatives = append([]string(nil), cond.Alternatives...)
			copy.RHS = cloneOperand(cond.RHS, nil)
			result = append(result, copy)
		}
	}
	return result
}

// IsStatisticalQuery checks if the parse result contains aggregation commands
// (summarize) that create computed fields making static analysis unreliable
func IsStatisticalQuery(result *ParseResult) bool {
	if result == nil {
		return false
	}
	for _, cmd := range result.Commands {
		if cmd == "summarize" {
			return true
		}
	}
	return false
}

// HasUnmappedComputedFields checks if any computed field used in conditions
// could not be traced back to a source field
func HasUnmappedComputedFields(result *ParseResult) bool {
	if result == nil {
		return false
	}
	for _, cond := range result.Conditions {
		if cond.IsComputed && cond.SourceField == "" {
			return true
		}
	}
	return false
}

// HasComplexWhereConditions reports unevaluated scalar predicates, complex
// operators, and negated conditions in this result's own WHERE/filter stages. It uses
// dataflow stage/pipeline metadata, with conservative legacy reconstruction.
// Separately parsed join/lookup children must be checked independently.
func HasComplexWhereConditions(result *ParseResult) bool {
	return classifyComplexWhere(result)
}

// GetEventTypeFromConditions conservatively proves a required input EventID.
// Every OR arm must require the same single literal ID; unknown or transformed
// scope, errors, ambiguous flat lists and malformed/over-budget graphs return "".
// A legacy unambiguous singleton without provenance metadata remains supported.
func GetEventTypeFromConditions(result *ParseResult) string {
	return eventTypeProof(result)
}
