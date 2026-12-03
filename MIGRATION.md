# Sample-distinct scalar count expressions

`sample-distinct` preserves numeric scalar count expressions such as
`toscalar(U | where Flag == true | count)`; the ordinary `distinct`
normalizer no longer rewrites the suffix of this hyphenated operator.
Filters in the scalar input retain separate ownership and make the root
expression incomplete. Sample-distinct output dataflow remains opaque.

# Quoted sample-distinct columns

`sample-distinct` accepts documented bracket-quoted column names and retains
opaque output dataflow. `SampleDistinctOperatorContext.Identifier()` remains
available and returns nil for quoted names; use the added `QUOTED_IDENTIFIER()`
accessor for them. Custom implementations of the generated
`ISampleDistinctOperatorContext` interface must implement that accessor.

# Scalar filter predicates

`parse-kv` now accepts empty `with ()` and bracket-quoted key names. It remains
opaque in dataflow. The generated `KvPairContext.Identifier()` accessor is
unchanged and returns nil for quoted keys; use the new `QUOTED_IDENTIFIER()`
accessor for those. Custom implementations of the generated `IKvPairContext`
interface must implement the added accessor.

Filters inside `fork` branches or a `facet ... with (...)` pipeline now cause
`ExpressionIncomplete=true` and omit the root `Expression`. Earlier versions
could publish an outer filter as though it described all result tables. Known
outer conditions and expression fragments remain available; branch predicates
are not combined into a single expression.

## Ordered field provenance

`ParseResult.Dataflow` and `SemanticQuery.Dataflow` add ordered stages, immutable
field scopes, and per-stage bindings. Read `Condition.StageID` and
`Condition.InputScopeID` before interpreting a filter; its `FieldBinding`
resolves to `input`, a particular binding ID, `absent`, or `unknown`. Typed
field operands and their list items have independent binding references.
Stage and assignment expression source is taken from the authored query, even
when normalization changes the parser input. A `joins/N` input resolves to
`Joins[N]` in the result containing that reference. Local nested union inputs
have an empty `QueryPath` and their own pipeline scopes.

`Dataflow.Complete=false` and `Warnings` mean that a transform or field read
cannot be represented faithfully; the following opaque scope does not imply
the field is raw input. A nil graph accompanies syntax or resource failures.
This metadata does not implement query execution. Consumers should preserve
the expression tree and reject predicates or stage effects they cannot run.
Reachable scalar function calls whose bodies contain `toscalar` over a tabular
subquery now produce a bounded diagnostic and incomplete rowset dataflow, because
the inner stages are not part of the outer graph. A bare scalar let reference
that may reach such a subquery produces an ambiguity diagnostic when its name
could also resolve to a row column. Unused bindings and scalar-only `toscalar`
expressions remain complete; inline piped subqueries retain their existing
nested-pipeline representation. A reachable pipe-free `toscalar` input that
is tabular or may denote a table now produces an incomplete-dataflow diagnostic
instead of a complete graph. Unresolved names are not asserted as definite
physical data sources without catalog evidence.

`ComputedFields` and `ComputedExpressions` now index parser-produced names by
their exact spelling. A query assigning `Fresh` does not also define `fresh`.
These compatibility maps still expose only the latest exact-name value, while
`Dataflow.Bindings` retains every ordered assignment. Default summarize outputs
such as `count_` are computed bindings in the graph.

`ConditionExpression` and `SemanticExpression` now have a `BooleanScalar`
(`"scalar"`) leaf with a `Scalar *ScalarPredicate` payload. A scalar predicate
preserves a complete, unevaluated filter, including constant-only filters and
comparisons whose operands cannot be represented faithfully as a `Condition`.

For example, `T | where a == 1 or false` has an OR expression containing a
condition leaf and a scalar leaf with `Text: "false"`. `T | where 5 > 10` has
zero `Conditions` and a non-nil scalar `Expression`. Numeric literals are no
longer emitted as field names; numeric column names must be quoted, e.g.
`['5']`. Standalone quoted field names retain their decoded identity without
sanitization collisions. Literal-left comparisons with a reference on the
right now emit the reference as `Field` and reverse relational operators.

Dynamic expression selectors such as `Bag[Key] == "value"` now produce zero
`Conditions` and a scalar leaf in both extraction and semantic APIs. Its `Text`
preserves the complete authored predicate, including selectors nested in
functions or appearing on either comparison side. Earlier versions could expose
a fabricated `Bag._dyn` field. Boolean groups retain their other condition and
scalar leaves. Adjacent literal-key access (`Bag["key"]` or `Bag.key`) and a
real authored `Bag._dyn` field keep their existing condition semantics. This is
not a claim that every accessor form is supported; syntax errors still require
handling. Within `where`/`filter` stages, literal keys separated from their base
by whitespace or comments now retain the adjacent accessor's identity and
preserve authored operand source. Enclosing scalar predicates retain their full
authored text. Nested tabular pipelines recognize their own `where` stages; their source
expressions remain outside this recognition subset, as do other operators.

Consumers must walk `Expression`, handle `BooleanScalar`, and preserve its
`Text`, `Negated`, `PipeStage`, and `Pipeline`. `Text` is an exact slice of the
normalized parser input for ordinary scalars. Dynamic expression selectors and
inline tabular membership instead retain the complete original authored atom, including its left
operand, operator spelling, subquery, comments and internal whitespace. The
parser does not evaluate or fold scalar predicates. Applying `Negated` means negating
the complete predicate. The semantic API clones scalar payloads.

A consumer that cannot represent or execute scalar leaves must explicitly
report them as unsupported. Never discard a scalar or unknown leaf, skip it
while converting an AND/OR node, or fall back to the flat `Conditions` list:
that can turn `a == 1 and false` into `a == 1` and change which rows match.
Zero conditions does not mean there is no filter. Repeated scalar occurrences
are preserved because their functions may be nondeterministic.

Known let references that have not been proven to bind a literal in the
applicable scope remain scalar predicates. `LetStatements` retains shadowed
bindings in source order. Constant substitution is limited to later top-level
statements with unambiguous bindings; function scopes and column assignments
that may shadow a binding disable it. Consumers need the retained bindings to
interpret unresolved scalar text.

Null/empty checks with constant or computed arguments, and list operators
with computed or reference operands, now remain complete scalar predicates.
Literal list elements remain condition values; quoted literals never become
references. An inline `dynamic([...])` array of literals in such a list is
flattened into its elements, as Kusto does and as a `let`-bound array already
was; any other `dynamic` list operand remains a scalar predicate.
Representable range bounds use `ValueReference` for columns and `Value` for
literals.

Inline tabular membership such as `Account in ((SigninLogs | project Account))`
is now a `BooleanScalar` leaf with that complete source as `Text`. It does not
emit a synthetic `Condition` or a literal `"SubqueryResult"` value. Different
subqueries, repeated occurrences, and an authored `"SubqueryResult"` literal
remain distinct in the public parse and semantic models. `!in`/`!in~` stay in
the authored text; `Negated` records only an enclosing Boolean NOT. Membership
inside a larger atomic scalar, such as `isnull(Account in (...))`, preserves the
whole atom. AND/OR grouping and other condition leaves remain structured.

The exported `SubqueryPlaceholder` constant and `NormalizeQueryForDebug`'s
legacy placeholder output are retained for compatibility with normalization
tools; neither represents an executable membership condition. A consumer must
handle or explicitly reject the opaque scalar. Malformed tabular RHS syntax or
lost source association yields a failure-only result without partial filters.
Membership within an enclosing scalar subquery or a normalization stage whose
body cannot be validated also fails explicitly rather than exposing a partial
filter or an internal source marker.

This parser change does not update or release the platform dependency. Before
adopting it, the platform adapter must handle scalar leaves or return an
unsupported-expression error. In particular, `kqlExpressionToDomain` must
reject unknown leaves instead of returning nil, `convertParserBooleanChildren`
must not skip nil AND children, and adapter fallback must not discard scalar
branches by rebuilding an expression from flat conditions.

## Opaque search predicates

Explicit `search` operators now produce a `BooleanSearch` (`"search"`) leaf in
both expression APIs, with `Search *SearchPredicate`. Its `Text` is the complete
original search predicate source, including Boolean syntax, literal spelling,
comments and internal whitespace. This is stronger than the normalized-source
contract of ordinary scalar leaves. `Kind` retains the authored search mode;
`Scope` is `input`, `database`, or `tables`. `TableSources` preserves ordered,
unresolved selector fragments. `PipeStage` and `Pipeline` retain ownership.
Semantic conversion deep-clones selector slices.

Search terms are no longer fabricated as `_keyword_ contains` Conditions.
Consumers must handle the search leaf or explicitly reject it; rebuilding from
flat Conditions or treating its Text as an ordinary where scalar loses search
scope, mode, matching rules and output-schema effects. Consecutive filter stages
are connected by AND, but pipeline/stage metadata does not authorize moving them
across transformations. Search predicates remain opaque; repeated occurrences
are preserved and no evaluator, wildcard compiler or schema lookup is provided.

Malformed search syntax, unsupported modes/selectors, and input combined with
an explicit table scope return failure-only results, consistently with Validate.
There is no first-term keyword or partial-where recovery for these searches.
Bare `not term` is retained as a local compatibility form; this does not assert
that Kusto services accept it. No consumer dependency is updated by this change.

## Condition postprocessing identity correction

OR alternatives now combine only literal predicates with the same exact column,
operator, source field, pipe stage, and pipeline. Case-distinct columns and
right-hand field references remain separate expression leaves. This corrects
previously lossy grouping such as `User == "a" or user == "b"` and
`x == y or x == z`.

`DeduplicateConditions` uses complete condition identity and keeps source order.
Its existing latest-stage projection now runs independently for each exact
field and pipeline. It preserves literal equality to `"*"`; that value is a
literal, not an unrestricted search. This helper projects flat conditions and
does not replace the expression tree or simplify its Boolean semantics.

## Search output provenance

`search` predicates retain their original input scope, text, kind, table selectors,
and stage/pipeline identity. Their output is now an opaque dataflow scope with a
bounded diagnostic and `Dataflow.Complete == false`: search generates `$table`
and has schema-dependent `project-smart` output. Do not carry prior field bindings
through that scope. Later explicit assignments retain their own bindings, while
unknown input dependencies remain unknown. Extraction/analysis still preserve
valid queries without parse errors. The input-event-type proof excludes search,
including persisted pre-fix graphs marked as complete preserving filters. Use
where/filter-only proofs or treat the event type as unknown.

## Authored parse stages in pipeline metadata

`Pipeline.Operators` and the public `PipeStage` ordinals now include authored
`parse` and `parse-where` operators. These operators were previously removed
before pipeline indexing, which could assign later filters to an earlier stage.
The dataflow stage keeps the authored command and source and remains opaque;
this change does not claim parsed-column bindings. `parse-where` continues to
make whole-query predicate extraction incomplete because it filters rows that
fail to match. Consumers persisting stage coordinates should account for the
corrected ordinal/count when upgrading. Parser-only normalization text is not
published as a query command or source.
