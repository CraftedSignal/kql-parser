# KQL Parser

[![Go Reference](https://pkg.go.dev/badge/github.com/craftedsignal/kql-parser.svg)](https://pkg.go.dev/github.com/craftedsignal/kql-parser)
[![Go Report Card](https://goreportcard.com/badge/github.com/craftedsignal/kql-parser)](https://goreportcard.com/report/github.com/craftedsignal/kql-parser)
[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL--3.0-blue.svg)](LICENSE)

A production-ready Go parser for Kusto Query Language (KQL), built with ANTLR4. This parser extracts conditions, fields, and table references from KQL queries used in Microsoft Sentinel, Azure Data Explorer, and other Microsoft security products.

`has_all` and `has_any` expand into exact `has` conditions only when the
literal inputs can be proven to fit Kusto's distinct-value limits (256 and
10,000 respectively). Exact decoded string duplicates share one slot; case
folding and non-string coercion are not assumed when proving equality. Lists
that may exceed the limit remain one authored scalar predicate, including
inline dynamic arrays and substituted `let` lists. No values are truncated.
Normal parser resource limits still apply. See Microsoft's
[has_all](https://learn.microsoft.com/en-us/kusto/query/has-all-operator) and
[has_any](https://learn.microsoft.com/en-us/kusto/query/has-any-operator)
references.

## Features

- **Full KQL Grammar Support**: Parses complex KQL queries including joins, unions, let statements, and nested expressions
- **Condition Extraction**: Extracts filter conditions with field names, operators, and values
- **Field Discovery**: Identifies all fields referenced in queries
- **Table References**: Extracts source tables and their relationships
- **Error Recovery**: Graceful handling of malformed queries with detailed error reporting
- **High Performance**: Optimized for processing large volumes of queries

## Installation

```bash
go get github.com/craftedsignal/kql-parser
```

See [predicate migration](MIGRATION.md) before consuming expression trees
or upgrading an adapter that uses only flat conditions.

Explicit `search` filters are preserved as opaque `BooleanSearch` leaves with a
`SearchPredicate` payload. For `T | search "alpha" or not("beta")`, `Text` is
exactly `"alpha" or not("beta")`, `Scope` is `input`, and the leaf retains its
pipeline and stage. Search kind and ordered unresolved table selectors are also
retained. Consumers must handle or reject these leaves: search no longer emits
fabricated `_keyword_` Conditions. See the migration guide for failure semantics
and the distinction from normalized ordinary scalar predicates.

A successfully parsed root query containing only a bare table reference is kept
as a datasource and does not also produce a generic `_keyword_` condition. This
applies to unquoted names such as `SecurityEvent` and `malware`, and quoted
names such as `['SecurityEvent']`. A single word is ambiguous without schema
information; KQL treats it as a table reference in this position. Use the
explicit `search` operator to search for words, for example `search "malware"`
or `SecurityEvent | search "malware"`. This follows Kusto's
[table-reference syntax](https://learn.microsoft.com/en-us/kusto/query/schema-entities/tables)
and [search operator](https://learn.microsoft.com/en-us/kusto/query/search-operator).
Malformed bare-source spellings that normalize to a different or empty
selector are diagnosed instead of being reported as exact tables. Generic
keyword recovery remains available for other malformed or prose-like input.

Quoted `let` declaration names use the same exact-case identifier decoding as
quoted references. For example, `let ['some number']=5; T | where Value > ['some number']`
records `LetStatements[0].Name == "some number"` and its authored RHS `5`.
Single/double-quoted names, escaped quotes, verbatim literals, and supported
compound quoted identities retain their semantic identity without lowercasing.
Header whitespace and comments are recognized lexically. Declaration/source
inventories retain these bindings rather than inventing a physical source named
`let` or treating the scalar binding as an input column.

The existing conservative substitution policy still applies: references not
proven safe for literal substitution remain complete `BooleanScalar` predicates
with their authored text. Duplicate identities, shadowing, function scopes, and
nonliteral calculations are not evaluated. Recursive child extraction retains
the lexical environment and invocation ownership without substituting formal
arguments or captured values. A quoted and unquoted spelling of
the same identifier share an identity; differently cased names remain distinct
in semantic binding lookup. Unsupported quoted declaration shapes produce a
diagnostic instead of fabricated field operands. Header scans and identity
decoding share the request's work/input/cancellation bounds. Datasource-name
case policy remains a separate compatibility behavior. See Microsoft's
[let-name syntax and scope](https://learn.microsoft.com/en-us/kusto/query/let-statement).

Supported reachable tabular `let` evaluations have independent predicate and
output graphs in `BindingGraph`. Their filters belong to their evaluation body;
they never become leaves of the root Boolean expression. An unsupported
reachable RHS can still hide dependencies without containing its own filter,
for example `let Hidden=T|where Y==2; let Rows=(Hidden)[abc]; Rows|where X==1`.
Possible binding references in opaque indexed, dotted, or function sources
withhold the complete root expression and retain the ownership diagnostic.
These lexical possibilities do not create dependency edges or promote hidden
conditions. Known literal bindings, strings, comments, unused declarations,
and declarations shadowed before use do not create such uncertainty. A plain
indexed physical source without a declaration reference retains its separate
opaque dataflow treatment. The binding graph preserves declaration and call
occurrence identities; graph edges through these opaque forms remain unsupported.

Lookup RHS normalization recognizes `union` at tabular operator positions, not
inside table or column names such as `UnionEvents` or `unionKey`. These ordinary
RHS pipelines retain their authored source and child stages; genuine union
inputs retain conservative opaque lookup handling. This corrects source and
stage metadata without promoting lookup-child filters into outer row predicates.
See Microsoft's [lookup syntax](https://learn.microsoft.com/en-us/kusto/query/lookup-operator)
and [union syntax](https://learn.microsoft.com/en-us/kusto/query/union-operator).

OR grouping and `DeduplicateConditions` now distinguish case-sensitive column
names, right-hand field references, stages, and pipelines. Literal equality to
`"*"` is retained. The dedup helper keeps only the latest stage for each exact
field and pipeline in source order; use `Expression` for Boolean semantics.
When filters occur in separate `union` inputs (including the left side before a
pipe-form `union`), `Conditions` and their pipeline provenance remain available,
but `Expression` is omitted and `ExpressionIncomplete` is true. A flat AND would
misstate that union returns rows from any input, and an unfiltered leg cannot be
represented by the current expression tree. `ExpressionFragments` retains the
Boolean tree for each individual filter, including its internal AND/OR grouping,
but does not imply any connective between fragments. Treat the fragments as
incomplete predicate details, not as a complete formula. The
`boolean-expression:` warning explains this limitation. Filters only after an
unfiltered `union` retain their complete expression.

`parse-where` is also treated as a hidden row filter: rows that fail its parse
pattern are removed even though the parser does not expose that predicate.
When such an operator appears in the selected query or a referenced `let`,
explicit `Conditions` and their fragments remain available, while the complete
`Expression` is omitted and `ExpressionIncomplete` is true. Plain `parse`,
unused lets, comments, and string contents do not make the expression
incomplete.

For `mv-apply`, a `where`, `search`, or `filter` in its `on (...)` subquery is
also an unrepresented row filter, so the complete `Expression` is withheld.
Within that `on` body, detection follows nested tabular inputs and nested
`mv-apply` bodies while ignoring scalar-expression parentheses such as
`toscalar(...)`. Separately, a nested `mv-apply` found inside a `toscalar`
pipeline is conservatively handled the same way as the existing `where` case,
even though its filter may affect only the scalar computation rather than
outer rows; this can overstate `ExpressionIncomplete` for that shape.
The opaque `mv-apply` stage retains its authored source and pipeline position;
later stages and conditions count it in `PipeStage` and pipeline operator counts.
Previously, normalization could omit it from those counts and assign the same
stage number to the removed operator and a later stage. Its predicates are not published as outer conditions; the additive scoped
metadata described below keeps supported body filters separate.

`find in (...)` inputs may contain query expressions, as documented in
[Microsoft's find syntax](https://learn.microsoft.com/en-us/kusto/query/find-operator).
When these inputs contain filters (including reachable source aliases), their
branch ownership is unavailable after normalization. The parser withholds the
complete `Expression`, sets `ExpressionIncomplete`, and emits a
`boolean-expression:` warning. Safe outer conditions and fragments remain
available; omitted input predicates are not flattened into an AND or OR.
Plain table lists, projection-only inputs, unused lets, comments, strings, and
filters confined to `toscalar` computations do not trigger this guard.
Discarded find inputs containing opaque `invoke`/`evaluate`, unknown pipeline
stages, or unknown tabular source functions also fail closed: they can execute filters the parser cannot inspect.
The guard recognizes known transformations without claiming result equivalence
for limits, aggregation, expansion, or joins.

`fork` branches and a `facet ... with (...)` pipeline can have their own
filters and produce separate result tables. When those scoped filters are
present, the parser retains known outer conditions and fragments, omits the
complete `Expression`, and sets `ExpressionIncomplete`. It does not combine
filters from separate result tables. Unfiltered branches do not trigger this
guard. Implicit-input operator pipelines, including branch-leading `as U`
and single-stage `project X`, are parsed as operators rather than table sources.
Their child pipelines retain authored stage text and local stage ordinals;
branch input scopes inherit the containing operator's input rowset. Fork/facet
output dataflow remains opaque (`Complete == false`), and branch predicates
are not added to the surrounding flat condition list.

The native grammar also accepts implicit-input `mv-apply ... on (...)` bodies.
Public extraction continues to preserve the entire authored `mv-apply` as one
opaque stage. `MvApplyPredicateScopes` publishes supported body filters separately,
with the authored stage/body byte spans and expanded-column expressions/types,
optional row limit, and item-index name. `ItemIndexPresent` distinguishes an
explicit empty quoted name from an omitted index header. Each scope describes
one per-record expanded subtable, as specified by
[Microsoft's mv-apply reference](https://learn.microsoft.com/en-us/kusto/query/mv-apply-operator).
Array expressions and element names are not asserted to be equivalent fields.
The existing root body-filter completeness guard still applies.

Scope conditions and expressions use local pipeline/stage ordinals and carry no
root stage, input-scope or field-binding IDs. Their pipeline sources are empty;
`Stages` is a local authored operator inventory, not an expanded-rowset dataflow
graph. Nested scope owners refer to that inventory, and their byte spans are
relative to their parent's authored body. Repeated identical bodies retain
separate authored occurrences. Root `Conditions`, `Expression` and dataflow are
unchanged by the sidecar. Semantic APIs expose the same scope contract with
self-contained Boolean leaves; JSON includes the sidecar when present.

Named expressions, existing array-column names, multiple zipped columns,
`to typeof(...)`, `with_itemindex` and bounded integer `limit` headers are
supported. Unnamed computed expressions have runtime-generated column names and
are left incomplete. Unsupported/malformed headers, ambiguous lexical names,
tabular/scalar subqueries and unmodeled body operators produce incomplete
scope metadata and diagnostics instead of inferred predicates. Nested mv-apply
bodies have independent scopes; an outer scope containing one remains incomplete.
Extraction and semantic copies share the query's work, nesting, output and
metadata limits; exhaustion or cancellation retains the atomic error contract.

`ExpressionIncomplete` concerns the Boolean filter composition represented by
`Expression` and `ExpressionFragments`: when filters are present,
`ExpressionIncomplete == false` means the parser has not identified a missing
or unrepresentable part of that composition. It is not a claim that a filter
expression is equivalent to the whole query's result. For example,
`T | where X == 1 | take 10` can have a complete filter expression while
`take` limits the returned rows, and `mv-expand` can change row multiplicity
and grain. `Dataflow.Complete` describes represented pipeline stage and field
lineage under this graph model; it is not a general query-equivalence signal
or a guarantee that rows, multiplicity, order, or grain are preserved.

An opaque `BooleanScalar` leaf may carry an additive `RelativeTime` syntax
fact for the native shapes `TimeGenerated > ago(1d)`, `Timestamp >= ago(30m)`,
and `TimeGenerated between (ago(2h) .. now())`. The fact retains the decoded
field, operator, form, and owned typed timespan operand. It is emitted only
after the native AST and nearest lexical binding checks accept the unquoted
builtin calls; a direct timespan literal is the only supported duration in
this slice. When that existing literal is an exact fixed-unit value within the
nonnegative signed-64-bit 100ns tick domain, `duration_ticks` additionally
retains its canonical decimal tick count. Supported token units are `d`, `h`,
`m`, `s`, `ms`, and `tick`; nonintegral tick values, including fractional
milliseconds, unknown units, and values outside the domain leave the optional
field empty while preserving the fact and authored duration operand. Exact
integer `microsecond` and `microseconds` literals are also admitted by
the public relative-time fact. Singular microseconds carry their exact
100ns-tick count when it fits the existing nonnegative signed-64-bit domain;
plural microseconds retain the fact and authored duration while
`duration_ticks` remains absent under the existing decoder policy. Fractional
microseconds and other newly spelled units are outside this addition. Long
unit spellings already rewritten by the native normalization pass follow the
resulting short token. No source form is admitted by this projection. This
remains a leaf fact under its original
AND/OR and pipeline ownership. It does not establish a query-wide time window,
field schema type, precision rounding, runtime range, or backend behavior.
When a native scalar leaf has a represented stage input, `field_binding`
records the existing graph's lookup classification for its authored field at
that read scope. It distinguishes represented bindings, open inputs, closed
absence, and unknown scopes; it does not authenticate schema, field spelling,
or global time-window meaning. Partition-owned clones retain the syntax fact
while clearing detached graph references.

`reduce [kind=source] by Expr` accepts a scalar expression and optional
`with threshold=...`, `characters=...` options. Its authored stage and upstream
input are retained, but its output schema and field lineage remain opaque and
`Dataflow.Complete` is false. Reduction expressions and options do not become
row-filter predicates. An upstream `where` keeps its own stage and Boolean
expression independently of that incomplete dataflow. This support does not
validate reduction parameter domains or expression types, infer output columns,
or evaluate string grouping; see [Microsoft's reduce reference](https://learn.microsoft.com/en-us/kusto/query/reduce-operator).

A separately extracted `toscalar` input filter belongs to the scalar query,
not the surrounding pipeline. When such a filter is present, `Expression` is
withheld and `ExpressionIncomplete` is true; filter-local
`ExpressionFragments` and pipeline provenance remain available. This is a
compatibility change from the earlier combined expression. A `toscalar` inside
an otherwise represented `where` predicate remains part of that scalar
predicate.

`scan` accepts documented semicolon-terminated steps, optional comma-separated
assignments after `=>`, and `output=all`, `output=last`, or `output=none`.
The authored stage retains declarations, state references, conditions, and
assignments. These are stateful matching rules, not additional outer `where`
predicates: they do not become `Conditions`, expression leaves, computed-field
claims, or summarize metadata. A complete outer filter `Expression` does not
represent the scan's matching/output semantics. The stage remains opaque with
unknown downstream field bindings. This parser does not execute scan state or
validate schema-dependent assignments and step references. See Microsoft's
[scan reference](https://learn.microsoft.com/en-us/kusto/query/scan-operator).

Compatibility: an `OR` inside a non-filter scalar expression (for example,
`extend X=(B==1 or C==2)`) no longer changes the legacy `LogicalOp` on the next
outer condition to `OR`. That condition now retains `AND`, matching its
authoritative Boolean tree. The same scope guard applies to scan-local logic.

For a complete condition-only filter tree, `LogicalOp` connectors are derived
from the effective Boolean tree, including De Morgan normalization of `not`
and `!between`. The flat condition list still cannot encode arbitrary
parenthesized grouping; use `Expression` for exact composition. When an opaque
scalar/search leaf or incomplete expression prevents that derivation,
`LogicalOp` retains its best-effort flat extraction value.

The pre-existing brace-assignment/comma-separated-step parser extension is
retained for compatibility; it is not the documented Kusto service syntax.
Existing generated getter signatures and listener/visitor callbacks remain.
`ScanStep` adds `LAST`, `SEMICOLON`, and `ScanStepAssignments` selectors; custom
implementations of the generated context interface must add those selectors.
The appended `ScanStepAssignments` rule owns modern assignment expressions;
legacy `ScanAction` accessors keep their original role and signatures.

`make-series` accepts the documented leading `kind=nonempty` parameter and
independently optional `from` and `to` axis bounds. The legacy alternate
`on Axis in range(start, stop, step)` form remains accepted with its authored
stage source; it is not asserted equivalent to the main syntax's endpoint or
binning behavior. A result alias named `kind` (for example, `kind=count()`)
remains distinct from the parameter. Unsupported kind values are diagnosed;
parameters after the axis clause are not documented syntax. This syntax support
does not add summarize aggregation metadata. Bounded field lineage is represented
for exactly one explicit `Alias=sum(Expression)`, `Alias=min(Expression)`,
`Alias=max(Expression)`, `Alias=avg(Expression)`, `Alias=dcount(Expression)`,
`Alias=stdev(Expression)`, `Alias=variance(Expression)`, `Alias=variancep(Expression)`,
`Alias=countif(Column)`, `Alias=sumif(ValueColumn,PredicateColumn)`,
`Alias=avgif(ValueColumn,PredicateColumn)`, `Alias=minif(ValueColumn,PredicateColumn)`,
`Alias=maxif(ValueColumn,PredicateColumn)`, `Alias=dcountif(ValueColumn,PredicateColumn)`,
`Alias=varianceif(ValueColumn,PredicateColumn)`,
`Alias=variancepif(ValueColumn,PredicateColumn)`, or zero-argument `Alias=count()`
with a direct column axis, an authored positive duration literal, one supported positive native INT_NUMBER,
LONG_NUMBER, REAL_NUMBER, or HEX_NUMBER step token, or one ordinary native
identifier step atom, and optionally one direct bare `Column` group or
explicit `GroupAlias=Column`. The metric may
have an optional default consisting of exactly one unsigned native integer,
long, real or hexadecimal numeric token (including the existing `default=0`). Main `on Axis step Duration` permits
independently optional `from` then `to` clauses before `step`; each bound is
exactly one bare native identifier or native `datetime(...)` literal token.
Datetime tokens retain their authored spelling, including `datetime(null)` and
lexer-permitted whitespace, without null, date, value, type or range interpretation.
The alternate `on Axis in range(StartName,StopName,Duration)` form continues to
require two bare names. Both forms retain their original authored source. Valid
compatible scalar bound values are caller preconditions; bound name roles and
values are not proved or collected as row dependencies.
The alternate stop is inclusive and its bin alignment differs from main syntax;
this lineage support does not assert equivalent bins or values. The
sum/min/max/avg/dcount/stdev/variance/variancep forms accept one bounded arithmetic
argument: direct nonempty row-column names (including quoted names), native
integer/long/real/hexadecimal numeric literals, unary `+`/`-`, binary
`+ - * / %`, and balanced parentheses. Numeric-only expressions are included.
Every authored field occurrence must resolve in the same actual upstream scope;
existing symbolic open-input ownership and row-binding precedence are preserved.
Exact expressions, comments, literal spelling and repeated field occurrences are
retained without evaluation or a public dependency vector. For example,
`Total=sum(Price * Units) on Ts step 1h | project Total` retains derived Total
ownership. Bare `1.25m` is a duration in minutes and stays excluded from numeric
arguments; constructor calls such as `decimal(...)` also remain outside this
bounded operand form. The countif form requires one genuine nonempty direct predicate
column and retains that column input; Boolean type is a caller precondition, not
inferred here. The sumif/avgif/minif/maxif/dcountif/varianceif/variancepif forms require two genuine nonempty
direct input columns, in authored value/predicate order. Each argument must be a
row-column reference in the actual upstream scope; a scalar-only or absent second
argument leaves the entire stage opaque. The exact metric expression retains both
arguments, including repeated occurrences, without adding a public argument-leaf
array. Numeric value and Boolean predicate compatibility are caller preconditions.
Repeated value/predicate names establish source shape only, not compatible types.
The optional third accuracy argument of dcountif remains outside this bounded form.
The count result has no metric column argument; it still depends
on the actual upstream rowset, just like the other derived outputs. A present
argument, including a quoted empty name, is not `count()`.
The stage uses `Effect: "project"` with derived `assignment` bindings in group,
metric, axis order and a closed output-name inventory. Each binding reads the
actual upstream row scope and retains its exact authored expression; downstream
references resolve to those bindings without a physical-row `SourceField` hint,
including through an actual unaliased `project` passthrough. Existing private
empty-hint ownership propagates across passthroughs; this does not change legacy
authored-expression hints for direct assignment aliases such as `One=X`.
Neither `project` nor `assignment` here asserts scalar values or row preservation.
Defaults, range bounds and step names add no output bindings, row inputs or
filter leaves. Both main `step Interval` and alternate
`in range(StartName,StopName,Interval)` retain one ordinary native identifier
as authored source. Valid compatible scalar-constant step values, including any
required positivity and domain properties, are caller preconditions. The name
neither authenticates a declaration or scalar role nor proves a type or value;
digits in an identifier do not prove positivity. Quoted names, expressions,
calls, member/index access and the reserved `step` keyword remain excluded from
this identifier arm. The existing duration-token guards remain unchanged.
The identifier-step tests retain 63 fresh source cases (40 finite argument/
suffix/default combinations and 23 supplementary cases), nine exact historical
promotions and 28 exclusions. The original sum/count `scalar_step` and range
`scalar-step` queries, IDs, classification declarations and populations remain
unchanged; complete-query equality routes them to separate later ownership
expectations. Six further exact avg/countif/numeric-family historical queries receive separate
later ownership expectations through the same complete-query routing, preserving
all original literals, IDs, flags and suite populations. The range `Duration`
name gains no scalar-declaration or backend validity proof. Token-aware native
clause recognition retains authored whitespace/comments after `step` without
adding a second synthetic step; nested tokens, quoted names and literal/comment
contents do not stand in for the clause keyword. Existing alternate range
conversion and insertion for a genuinely absent step remain unchanged. The reserved-`STEP` historical control remains excluded. This
source ownership support does not evaluate steps, bins, arrays, default fill,
rows, null/missing behavior or backend execution. Downstream truth coverage
remains positive equality with grouped AND/OR.
A later bounded integer-step arm also retains one native `INT_NUMBER` or
`LONG_NUMBER` token at the shared main/alternate step position. Its unsigned
decimal spelling must contain a nonzero digit: `1`, `001`, `1L` and `1l` are
source shapes; `0`, `00`, `0L` and `0l` stay excluded. This reuses the existing
non-identifier spelling scan while preserving duration `M`/`y` guards and the
identifier arm. Real, hexadecimal and decimal tokens, outer signs, parentheses,
computed steps and numeric alternate bounds remain outside this integer extension.
The nonzero spelling check establishes no runtime range, overflow, type,
coercion or scalar compatibility. Valid compatible scalar-constant inputs and
runtime domains remain caller preconditions; steps add no row input, output or
predicate, and no bin/array/default-fill/row/null/missing/backend behavior is
established. The existing seventeen callees, eight arithmetic families, defaults,
bounds, selected-callee identity, actual/foreign row owners, finalizer, ordered
closed outputs, atomic publication and empty physical-row hints remain intact.
The integer-step suite retains 103 independently authored fresh cases (80 finite
token/argument/suffix/default cells plus 23 supplementary cases), five exact
historical source-owner promotions and 32 exclusions through eight public APIs
and typed JSON. Original sum `integer_step`, range `numeric-step` and identifier
`step-shape/8/main` plus `/range` queries, IDs, classification declarations,
expected arrays and populations remain unchanged; complete-query equality routes
those four rows to separate later ownership expectations. One additional exact
quoted-name count history, `T | make-series ['project']=count() on X step 1 |
where X==1`, receives independently authored axis-equality ownership expectations
after the first shared integration exposed its old opaque-completeness
assertion. That failed run remains retained evidence; the original print and
invalid quoted-name controls stay unchanged. All five test files were frozen
before repair checks. The original
sum32, range281 and identifier63-positive/9-history/28-exclusion populations are
preserved. Historical temporal-axis spellings assert source intent only, without
claiming numeric-step runtime compatibility. Numeric-bound and reserved-`STEP`
controls remain excluded. New truth coverage stays positive equality with grouped
AND/OR.
A later numeric-bound source arm supersedes the earlier numeric-bound exclusion
only for one unsigned native `INT_NUMBER` or `LONG_NUMBER` token, including zero,
at optional main `FROM` then `TO` or alternate range start/end. The shared atom
predicate retains ordinary names in both forms and native datetime literals only
in main. Bounds do not use the step nonzero scan. Main ordering, exact three
alternate arguments, step/duration/name policies, seventeen callees, eight metric
arithmetic families, defaults, groups, actual/foreign row owners, finalizer,
ordered closed outputs, atomic publication and empty physical-row hints remain
unchanged. Bound/step atoms add no row leaves, outputs or filter conditions.

The numeric-bound suite retains 65 independently authored fresh cases (32 finite
single-position cells, eight both-bound class/layout combinations, 24
supplementary cases and one preserved uppercase-name control), 16 exact
historical promotions and 48 exclusions through
eight public APIs and typed JSON using the existing owner oracle. The original
64/16/48 facts and all ten tests were frozen before compiled RED and product.
The first full run exposed a root fixture case error: uppercase `STEP` is an
ordinary native identifier, while lowercase `step` is reserved. The root-corrected
65/16/48 facts preserve that name as a separate positive control and use lowercase
`step` for the exclusion. All ten tests were frozen again before focused repair;
the original RED and failed full run remain evidence, without product/name-policy
changes or a claim that original RED covered the correction. Nine original
ordered literal streams, query bytes, IDs, classifications/flags, expected arrays
and population guards remain intact. Complete-query equality alone routes the
later histories, including two main FROM atom controls and fourteen alternate
rows. Historical temporal axes prove authored intent only, without numeric-bound
runtime compatibility. Real/hexadecimal/decimal tokens, outer signs,
parentheses, calls/computed/general bounds, malformed ordering/arity and alternate
datetime remain excluded. Valid compatible scalar-constant boundary and step
values remain caller preconditions. No scalar name/identity/type/value/constancy,
evaluation/order/range/overflow/domain/coercion, bin/array/row/default-fill,
null/missing or backend guarantees follow. New truth coverage remains positive
equality with grouped AND/OR.

Default source such as `default=1.0`, `default=1L`, `default=0x10`, or
`default=1e-2` preserves these same ownership rules across the existing seventeen
callees and suffix forms. An exponent sign inside one real token is not a unary
expression. Signed defaults, parentheses, expressions, names, calls, typed
constructors/null, strings, Boolean values and duration tokens remain excluded;
`1m` and `1.25m` are duration spellings, not numeric default atoms. Valid compatible
scalar default types and runtime values are caller preconditions. This source
lineage support performs no numeric, fill, null/missing or backend evaluation.
The numeric-default tests exhaust the declared four-token-class, four-argument-
layout, five-suffix finite core and separately retain five exact historical
promotions without changing their original queries, flags or populations.
The original default/bare-group exclusion fixtures retain their exact query IDs
and now assert the admitted inventory. Eleven exact historical main-bound
exclusions retain their IDs, queries and original classification declarations,
with exact-query routing to independently frozen owned-output expectations.
Ten exact historical arithmetic exclusions
retain their IDs/queries and now assert independently frozen owned outputs; all
other exclusions remain unchanged. Original failed numeric-domain expectations
remain historical evidence; their nine duration queries now require opacity.

Direct datatable roots retain their authored source before documentation-preamble
heuristics, including compact constructor syntax, leading or internal comments
and multiline continuations. This uses the existing constructor prefix/trivia
boundary shared with externaldata; it adds no constructor row-value guarantee.
The 34 frozen documentation-constructor inventory cases retain physical sources
by authored occurrence across standalone/inline Query markers, Unicode/CRLF,
leading lets, unused functions and join children. Generated datatable/externaldata
surrogates are withheld individually; separately authored tables named
DatatableResult or ExtDataResult remain physical. Six projected constructors
also retain ordered X:long/project ownership and the existing positive equality
binding and legacy expression hint. Structural inventory does not admit
unsupported schemas or certify rows, URI retrieval, types or backend execution.

The step must be one native grammar duration literal with a nonzero digit:
documented short units `d`, `h`, `m`, `s`, `ms`, `tick(s)`, `microsecond(s)`, or
an unsigned `time(...)` / `timespan(...)` clock literal. This is a token-shape
check, not range, type, or backend evaluation. Grammar-only `M`/`y`, zero/null,
signs, surrounding parentheses, expressions and scalar parameters remain opaque.
So do missing/normalized steps, options, main bounds outside the two native
token classes, reordered/repeated/missing bound operands or main/alternate
hybrids, inline alternate-range bound expressions/literals, defaults outside
the single unsigned numeric-token form, multiple metrics/groups,
automatic names, duplicate decoded output
names, computed axes/groups, expressions outside the bounded arithmetic domain
and unresolved/scalar input roles. `count(V)`,
general conditional-aggregate value/predicate expressions and differently
spelled/quoted callees remain outside this bounded
lineage support. Admitting the native `count` call does not expand the represented
alias/axis/group name-token envelope. Callees must be bare lowercase `sum`,
`min`, `max`, `avg`, `dcount`, `stdev`, `variance`, `variancep`, `countif`, `sumif`,
`avgif`, `minif`, `maxif`, `dcountif`, `varianceif`, `variancepif`, or `count`.
A lexical binding for the selected callee prevents
assuming that builtin; an unrelated binding for another callee does not block
the selected call. Unsupported stages
retain their authored source and explicit incomplete/opaque output with no
partial bindings. The numeric callees add lineage only; distinct counts, statistical
values/formulas, accuracy, coercion and null/missing behavior remain unproved.
Conditional-aggregate support also makes no claim about predicate truth, type
inference, aggregate values, coercion, null/missing behavior, arrays, time bins or
backend execution. Newly covered downstream relationships remain positive equality
and grouped AND/OR; negation, inequality and other operators gain no guarantee.
See the documented two-argument forms for
[sumif](https://learn.microsoft.com/en-us/kusto/query/sumif-aggregation-function),
[avgif](https://learn.microsoft.com/en-us/kusto/query/avgif-aggregation-function),
[minif](https://learn.microsoft.com/en-us/kusto/query/minif-aggregation-function),
[maxif](https://learn.microsoft.com/en-us/kusto/query/maxif-aggregation-function),
[dcountif](https://learn.microsoft.com/en-us/kusto/query/dcountif-aggregation-function),
[varianceif](https://learn.microsoft.com/en-us/kusto/query/varianceif-aggregation-function) and
[variancepif](https://learn.microsoft.com/en-us/kusto/query/variancepif-aggregation-function).
Arrays, element types, default/range values, binning, grouping values, row counts
and backend execution remain outside the represented field-lineage contract. See Microsoft's [make-series reference](https://learn.microsoft.com/en-us/kusto/query/make-series-operator).
Generated `MakeSeriesOperator` and `MakeSeriesOnClause` accessors keep their
existing signatures; manually implemented parser-context interfaces are unchanged.

`top-hitters` accepts the documented count and optional summing expressions.
Its output lineage is opaque: it returns approximate grouped results, so
source and downstream predicates should be interpreted with the dataflow
warning. The generated `TabularOperator` interface adds a `TopHittersOperator`
accessor and the generated listener and visitor interfaces add callbacks;
custom implementations must provide them.

The inline `project` clause in [find syntax](https://learn.microsoft.com/en-us/kusto/query/find-operator)
belongs to the authored `find` stage. Its projection metadata remains available,
but the parser-only pipe inserted for it no longer increments `PipeStage` or
`Pipeline.Operators`. A real downstream `| project` remains a separate stage.
The authored find source, predicates, scope/completeness diagnostics and opaque
output lineage retain their existing behavior.

`top-nested` output lineage remains opaque. Filters following the operator
remain in the Boolean expression even when its expressions contain quoted
parentheses or comment markers. An unmatched boundary is reported rather than
being treated as a complete filter expression. Comma-separated hierarchy clauses
remain one stage; independent pipe-separated `top-nested` operators retain
separate stage ordinals and pipeline operator counts, including in child
pipelines. Previously consecutive piped operators could share a `PipeStage`
and shift following predicates earlier during normalization. Authored stage
IDs/source and opaque output handling remain authoritative; this correction
does not model hierarchical aggregation semantics. See Microsoft's
[top-nested syntax](https://learn.microsoft.com/en-us/kusto/query/top-nested-operator).

`ExtractConditions` and `AnalyzeQuery` expose an additive `Dataflow` graph.
Supported reachable tabular lets and query-defined function calls also populate
`BindingGraph` (`binding_graph` in JSON), including on the context and declaration
API variants. The outer binding graph owns lexical declarations, captured
environments and distinct invocation frames. Each frame owns its body result;
explicit tabular arguments own child query results, while `invoke` supplies its
pipeline input through an explicit scope reference. Repeated calls have separate
frames even when they use the same declaration.
Scalar predicates with a published `EnvironmentID` also retain their owning
lexical metadata in `BindingGraph`, even when no tabular invocation is present.
Scalar-only results can omit this optional identity and graph.

Graph IDs are local to their owning result. Cross-result `ScopeReference.QueryPath`
values are absolute paths such as `/binding_graph/invocations/0/body` or `/` for
the outer result; existing relative join paths remain supported.
`FieldBindingRef.ScopeID` identifies the local read scope, and `BindingQueryPath`
qualifies a `BindingID` owned by another result. Parameter scopes keep their
declared readable fields separate from the carried actual rowset. For example,
`let F=(X:(v:long)){X}; F(T | extend extra=1)` carries `extra` into the caller,
but `extra` is unavailable inside F's declared input view. A body `project v`
removes it from the carried output. A `(*)` formal carries arbitrary columns
without granting access to named columns inside the function.

`ParseResult.RootSource` and `SemanticQuery.RootSource` optionally expose one
authenticated physical table at the root of the selected query. The fact keeps
the exact decoded table name, root pipeline, its native source input scope ID,
and the table's authored UTF-8 byte span. It is emitted only when the root AST,
authored source owner and complete dataflow agree on one unqualified physical
table. It is omitted for aliases, constructors, union roots, ambiguous or
incomplete sources, and never derives identity from aggregate `DataSources`.
This is source provenance only; it does not establish table existence, schema,
logsource mapping or backend execution. Semantic output owns an independent
copy of the fact.

Call `ValidateRootSource(query, result)` when a consumer needs to verify that a
supplied `ParseResult` still carries the physical root identity and linked input
source from the authoritative authored query. The context form applies the
normal parser limits. `ErrRootSourceUnavailable` means either side has no
authenticated physical root; `ErrInvalidRootSource` means the supplied identity
or input-source witness disagrees with the query; malformed supplied graph
structure remains `ErrInvalidDataflow`. This check binds only the root source
fact and does not establish syntax, catalog or execution semantics for the
whole query.

Body predicates retain their frame environment, including authored scalar leaves
that reference formals or captures. They are not copied into root conditions.
Inspect body/argument results and their completeness alongside the outer graph;
root expression completeness and graph completeness describe separate contracts.
When body filters prevent one complete root formula, `Expression` is withheld,
`ExpressionIncomplete` is true, and local conditions/fragments remain available.

Named `Pipeline.Source` values and dataflow input-scope `Source` values retain
the authenticated authored table/let reference, including qualification, quoting,
compound strings, escapes, Unicode and internal trivia. Normalization surrogates
are not source identities. These values remain empty for expression sources or
when an authored named source cannot be established; generated inputs for
operator-first queries are also empty. An explicitly authored table named
`DummyTable` retains that name. Wildcard union sources retain their full
selector, such as `K*`, rather than the wildcard-stripped parser token. Supported
template placeholders such as `{SourceTable}` and `{{SourceTable}}` likewise
retain authored spelling instead of the temporary table used for parsing.
This is textual provenance, not server-side entity resolution; datasource
inventory is a separate representation. `Dataflow` follows the selected query's
authored pipeline, rather than collecting every source occurrence in all `let`
RHSs. A source listed from an unused or shadowed ordinary `let` can therefore
appear in `DataSources` without appearing in the graph. Search inventory keeps
its effective native names independently, so a supported `{SourceTable}`
replacement can remain `SecurityEvent` in `DataSources` while graph source
retains the template. Generated operator-first inputs are excluded from both
representations.

`ExtractConditionsWithDeclarations` and `AnalyzeQueryWithDeclarations` opt into
`LetDeclarations`; their `Context` variants also accept caller cancellation.
The ordinary `ExtractConditions` and `AnalyzeQuery` APIs retain their existing
resource behavior and do not populate `LetDeclarations`. This legacy declaration
inventory is separate from the reachable invocation ownership in `BindingGraph`.
Opted-in calls add declaration-local analysis without changing root selection.
Each entry has a zero-based `Ordinal` matching `LetStatements`, a `Name`, and
either a local `Result`, an `AliasOf` target ordinal (`alias_of` in JSON), or an
explicit `Diagnostic`. Entries include unused and
shadowed declarations, so identical predicates in different declarations retain
separate conditions, Boolean trees, and graphs. `AnalyzeQueryWithDeclarations`
exposes semantic local results; JSON retains both forms.

Local results are available for independent pipelines beginning
with an ordinary or simply quoted identifier followed by `|`. This includes supported
native joins and their recursively owned RHS results. Every graph ID, condition
index, pipeline number, and source span in a local result belongs to that RHS;
source spans are relative to the RHS string in `LetStatements[Ordinal].Expression`.
Inspect the local graph's `Complete`, warnings, and expression uncertainty as
usual. A local result does not establish root reachability, runtime source identity,
execution reuse, or end-to-end completeness.

A proven simple leading let source also retains its own local result. For example,
`let A=T|where Y==1; let B=A|where X==1; B` gives B only its `X` condition and
local graph, plus `SourceDependency` (`source_dependency` in JSON). The dependency
records the latest earlier exact-case binding in `DeclarationOrdinal`, the
immediate source's local `Pipeline` and `InputScopeID`, and the target graph's
`GraphOrdinal` and `OutputScopeID`. An alias source preserves the immediate alias
ordinal while identifying the eventual graph separately. `SourceStart` and
`SourceEnd` are a half-open byte span in that declaration's authored RHS string.
The local input scope has `SourceKind: "let"`; its `Source` remains authored, and
the let name is excluded from that local result's physical `DataSources` inventory.
Local field bindings remain inputs to the local graph; target schema and predicates
are not copied or combined. `Complete` describes local graph coverage only.
Source identity must survive normalization as exact authored bytes. Any other
occurrence of any declaration name, including a field name, remains unsupported.
Forward, first self, scalar, function, qualified, join, union, and opaque dependent
sources fail closed with a diagnostic.

Plain aliases, including parenthesized and quoted identifier references, record
an `AliasOf` edge to the latest earlier declaration with the same exact-case
decoded name. The target must have a complete local tabular graph or itself be
a proven alias. Each edge preserves the immediate target ordinal, including
zero; chains are not flattened. Native authored syntax proves these aliases
without reusing normalized or portable ASTs. An alias has no copied `Result`: it
records binding identity and does not assert runtime evaluation reuse. Forward
references, first self-references, scalar/list/UDF targets, and opaque or
normalization-ambiguous forms remain explicitly diagnosed. A rebinding can
refer to a previously proven declaration with its own name. Bare boolean and
null literal spellings never become alias references; quoted identifiers such
as `['true']` can refer to a proven declaration with that decoded name.

Conservative lexical scans check both authored RHS tokens and the actual mapped
normalization output before graph construction. Except for the authenticated leading source occurrence, any declaration-name
collision, including identifiers introduced by normalization, prevents a local result.
Recursive join and partition-body extraction carry the same guard through their
own normalization passes. This covers inherited, forward, self, quoted,
shadowed, nested-join, and column-name collisions without assuming a fixed list
of generated placeholders. These entries explicitly report unsupported local
analysis or lexical dependencies.
Scalar/list inheritance, bare ambiguous values, UDFs, constructor-led
sources such as `materialize`, and operator-first sources such as `union` do not
currently receive local results. Unsupported forms keep their authored
`LetStatements`; root extraction retains its existing constant/list behavior.
Unsupported quoted identities likewise produce a declaration diagnostic rather
than an invented graph. RHSs containing backslash escapes (including within
quoted values) or unexpected lexer tokens are conservatively unsupported:
normalization can change their spelling before lexical dependency analysis.
Ordinary comments between the source and pipe are supported lexical trivia. If
any declaration identity does not match `[A-Za-z_][A-Za-z0-9_]*`, or begins with
an underscore followed by a digit, all local analyses are declined with a
diagnostic. This includes numeric, dotted, whitespace-containing, and other
composite names: token splitting and numeric-identifier rewriting cannot prove
independence. Quoted simple names and keyword names remain eligible; their
references are checked by decoded identity and exact token spelling. Opted-in local extraction and semantic conversion use the same request budget
and cancellation, and a limit failure returns no partial results. A query that
fits the ordinary APIs may exceed those limits when declaration analysis is
requested; ownership is never silently truncated to fit.
RHSs are analyzed once without reparsing declaration prefixes.

The graph's ordered stages retain authored command/source text, immutable input and
output scopes, and bindings for supported assignments, projections, renames,
and summaries. A condition's `StageID`, `InputScopeID`, and `FieldBinding`
identify the field version it reads; typed field operands carry their own
`FieldBinding`. A `joins/N` input points to the corresponding child result's
output scope. Check `Dataflow.Complete` and `Warnings` before using the graph:
an opaque transform keeps its original stage and an unknown output scope.
The graph describes provenance; it does not execute KQL predicates.

`sample-distinct` accepts bracket-quoted column names, including names with
spaces or reserved words, and numeric count expressions such as `toscalar(...)`.
Its stage and downstream filters keep their authored source and separate
ownership; its output lineage remains opaque. Filters in a count's scalar
subquery are separate from outer filters and make `ExpressionIncomplete` true.
Malformed or empty bracketed column names are diagnosed. The generated
`SampleDistinctOperator` context retains its `Identifier` accessor and adds
`QUOTED_IDENTIFIER`; custom implementations of its generated interface must
implement the added accessor. See [Microsoft's sample-distinct reference](https://learn.microsoft.com/en-us/kusto/query/sample-distinct-operator).

`print` and `make-series` accept bracket-quoted output names. A named
`make-series` aggregation requires `=`. Their generated `PrintArg` and
`MakeSeriesItem` contexts retain their existing `Identifier` accessors and add
`QUOTED_IDENTIFIER`; custom implementations of those generated interfaces
must implement the added accessor. Quoted names follow the same bounded lineage rules as ordinary names;
unsupported forms remain opaque.

Unscoped indexed source expressions, including dotted expressions with
bracket-quoted components, can be dynamic property accesses. Without schema
information extraction does not claim their components as physical tables and
marks their input lineage opaque, including through `let` aliases and
`materialize(...)`. A standalone ambiguous expression is
diagnosed as an invalid bare table source. The generated `DatabaseTableName` context
retains its identifier accessors and adds `AllQUOTED_IDENTIFIER` and
`QUOTED_IDENTIFIER`; custom implementations must provide those accessors.
Indexed `table(...)` calls retain the explicitly named table in the inventory,
while their resulting lineage is opaque. Validation checks for certain malformed
index expressions before normalization can hide them.

Nested dynamic subscripts accept quoted properties after a dot, for example
`bag[tostring(fields.["key"])]`, including supported whitespace and line
comments. Filters retain their authored scalar text and stage/input ownership;
a scalar `let` map used by an `extend` remains a declaration rather than a
physical source. Malformed nested selectors and adjacent tokens lacking an
operator remain diagnostic. Chained and contained selectors retain the same
authored-source guarantees. This syntax
support does not evaluate dynamic lookups, infer map values, or establish
complete binding/dataflow semantics for queries using them. See Microsoft's
[dynamic accessor reference](https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/dynamic).

Parenthesized and scoped source bases retain their full authored accessor,
including `(T)[0]`, `(T).Column`, and `database("db").T[0]`; their resulting
lineage is opaque. Grouping a `let` alias preserves that uncertainty. A union
operand with a parenthesized base and an accessor must itself be wrapped,
as in `union ((T)[0])`. The generated `TabularSource` and `UnionTable` context
interfaces add `AllPostfixOperator` and `PostfixOperator`; custom implementations
must provide those accessors. Existing accessors and callbacks remain.

`mv-expand` and legacy `mvexpand` represent field lineage for one or more
direct input-column references, with optional ordinary or bracket-quoted aliases
and individual `to typeof(...)` clauses. Expansion outputs are ordered assignment
bindings reading the same actual upstream `InputScopeID`; aliases add or replace
names, and all other input bindings are retained by inheritance. A sibling alias
is never an input to a later item in the same stage. For example:

```kusto
dependencies
| make-series Requests=count() default=0 on timestamp in range(StartTime,StopTime,1h) by type
| mvexpand timestamp to typeof(datetime), Requests to typeof(long)
```

The bounded expansion header supports `kind=bag|array` or `bagexpansion=bag|array`,
optional `with_itemindex=Name` alone or after `kind`, and a trailing positive
decimal integer `limit`. The index is an additional assignment after the expansion
items, with no row-column expression. Index collisions with expansion outputs or
known upstream names remain opaque, including visible declared tabular-formal
columns whose actual source is open. A declaration remains known even when its
row attribution is `input`; an earlier explicit removal stops lookup before that
hidden declaration. Absence of unknown collisions on open schemas is a caller
precondition. Combining `bagexpansion` and `with_itemindex` remains outside the
admitted grammar. Type clauses accept `bool`, `datetime`,
`decimal`, `double`, `dynamic`, `guid`, `int`, `long`, `real`, `string` and
`timespan` as source spelling only. Exact options, type clauses and modern/legacy
spelling remain in `Stage.Source`; they do not infer element types or populate
types for untyped expansion items. For an explicit `to typeof(TypeName)` clause,
the exact authored type name is retained as `DeclaredType` on that item's output
binding; it is structural source metadata and does not model a runtime cast or
element type. Constructor `DeclaredType` schema metadata remains separate. The
documented modern and legacy
default row limits differ; their execution is not modeled or equated.

Every expansion item must resolve as a direct upstream row-column role before
any output is published. Scalar-only, ambiguous, absent closed-input, computed,
member/indexed, duplicate-output, malformed and unsupported forms remain opaque.
Compatible runtime column/schema/type inputs are caller preconditions. Expanded
and index outputs have no physical-row `SourceField` hint, including through
invocation-owned body graphs. Later filters retain their own stage/input scope;
expansion headers add no predicates. New downstream coverage is positive equality
with grouped AND/OR. This field inventory establishes no expansion values, casts,
index values, row counts, order, null/missing behavior or backend execution.

Authored `mvexpand` operators in selected query-defined function bodies retain
intact declaration/formal ownership and separate invocation body/actual graphs
for the bounded direct-column expansion family above. Contextual operator roles
preserve exact source spelling while leaving `mvexpand` and the existing parser
compatibility spelling `mvapply` as identifiers in source, column, member, callee
and formal positions. `filter` remains an existing contextual alias. Admitting a
`mvapply` function body adds no supported mv-apply stage/output semantics or
vendor alias claim. The modern and legacy expansion limits remain distinct.

The six retained local-datatable shadow queries are now explicitly promoted:
`mvexpand`, `mvapply`, `filter`, `mvexpandSuffix`, `prefixmvapply` and `MVEXPAND`
retain distinct outer/local declarations, a separate local-let invocation beneath
F, exact local constructor source and generated-column ownership through the
caller filter. Their historical failed expectations, RED and POST-RED exclusions
remain evidence of the earlier gap; this later promotion does not rewrite them.

Default raw datatable parsing proves the existing literal-list grammar over an
original data-position bracket token, with zero lexer/parser errors and full
consumption. Authored declaration analysis uses a separate internal source mode:
row-value syntax does not decide declared-column ownership. It authenticates the
original data-start token and proves the full bracket extent from bounded original
source, even when the first token ends at an inner bracket. Existing source
analysis retains schema/type spelling, source origin, structural splitting and
arity ownership. Signed top-level, local and captured constructor controls retain
exact source and generated-column graphs; balanced opaque row material cannot
create declarations or caller filters. This establishes no row-value validity.

Constructor-bearing functions require actual local-let terminators before local
binding evaluation. Empty lists `[]` and `[ ]`, nonconstructor aliases and captures
retain their existing ownership. Externaldata gains no new raw admission claim.
The retained local `"x]y"` split-token constructor case is explicitly promoted
under later independently frozen source expectations. Original failed fixtures,
RED and unsupported adjudication remain historical evidence. Original-source
preflight authenticates a complete datatable schema and extends a partial data
token before publication, preserving exact source offsets and subsequent local,
function and caller tokens. Only that authored-source stream selects this mode;
generated lexer, default preflight, raw grammar, Validate and batch syntax gain
no new admission guarantee. Normal, opaque-statement and exact-retry declaration
analysis share the same source-backed stream and retain their original guards.

Bounded direct/local/outer/captured/nested controls retain ordered generated
columns, exact source and independently checked caller equality through separate
body/reference graphs. Single/double, verbatim, obfuscated, backtick and adjacent
comment string controls exercise source extent, not row evaluation; triple double
quotes remain existing parser compatibility. Newly extended tokens enforce work,
input, token and nesting bounds with the existing string/comment-aware scanner.
Already-whole opaque tokens retain their earlier resource policy.

Six frozen schema line-comment cases retain ordered A:long/B:string source and
caller ownership in direct, top-level-let and local-function roles. Comment
parentheses before the first column, between columns and before the actual close
are ignored through LF/CRLF, including Unicode comment text. Normalization uses
the shared lexical-region-aware parenthesis matcher and preserves the complete
constructor and following source tail. Unmatched schema/comment-to-EOF controls
withhold complete ownership; keyword-like identifiers and string contents retain
their existing role. These bounded source assertions establish no row-value, type
compatibility or backend execution guarantee.

These are declared-column/source and positive equality with grouped AND/OR
ownership guarantees. They establish no compatible values/types, constructor row
evaluation, coercion, null/missing behavior or backend execution. The generated
`Datatable` context adds `QUOTED_IDENTIFIER` for the data-position alternative;
custom implementations of that generated interface must add the accessor.

The generated `MvExpandOperator` and `MvApplyOperator` contexts retain existing
accessors and add `IDENTIFIER` for contextual spellings. Custom implementations
of those generated context interfaces must provide the additional accessor.

The generated `MvExpandParams` and `MvExpandItem` contexts retain their existing
`Identifier` accessors and add `QUOTED_IDENTIFIER`; custom implementations of their
generated interfaces must implement the new accessor.

`parse-kv` accepts the documented empty `with ()` form for unspecified
delimiters and bracket-quoted key names. Its stage retains the authored text
but remains opaque: extracted column dependencies and values are not modeled,
so `Dataflow.Complete` is false. A later `where` predicate remains a separate
filter; `parse-kv` itself extends rows rather than filtering them. See
[Microsoft's parse-kv reference](https://learn.microsoft.com/en-us/kusto/query/parse-kv-operator).

Supported query-defined tabular functions use invocation-owned body graphs and
explicit actual/formal links. Positional and named scalar arguments, literal
defaults, captured lexical environments and the implicit first tabular argument
of `invoke` retain their ownership. Unsupported, unresolved or recursive
evaluations keep bounded diagnostics and withhold authoritative flow rather
than inventing links. Unused function bodies do not create invocation frames.
Simple authored let references used as bare join operands or union branches
also acquire distinct invocation-owned bodies. Their filters stay in those
bodies; join and union output schemas remain opaque. Captured literal list
operands retain their definition-time values and reference provenance when the
existing conservative constant-substitution checks establish ownership.
This structural model does not validate backend types or execute functions. See the
[Kusto user-defined function documentation](https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions?view=microsoft-fabric).
Function formal names and declared tabular column names accept bracket-quoted
identifiers. The generated `FunctionParameter` context adds `QUOTED_IDENTIFIER`;
`TabularParameterType` adds `AllQUOTED_IDENTIFIER` and `QUOTED_IDENTIFIER`.
Custom implementations of these generated interfaces must provide the accessors.

Reachable scalar function calls whose bodies depend on `toscalar` over a tabular
subquery make rowset dataflow incomplete. A bare scalar let reference that may
resolve to such a subquery also produces a bounded ambiguity diagnostic because
the parser has no row schema to distinguish a let binding from a same-named
column. Unused bindings and scalar-only `toscalar` expressions do not trigger
these diagnostics. Inline piped `toscalar` subqueries retain their existing
nested-pipeline representation. A reachable pipe-free `toscalar` input that is
tabular or cannot be distinguished from a table without a catalog instead
produces an incomplete-dataflow diagnostic; an unresolved name is not added as
a definite physical data source. Scalar built-ins are recognized from the
pinned Kusto reference's function signatures, after local bindings are resolved.

Pipe-free `toscalar(search ...)` inputs are recognized for validity and explicit
`search in (...)` selectors retain their authored source inventory. A grouped
search used as the left operand of a pipeline, such as
`toscalar((search "x") | count)`, retains the containing query's source
inventory and receives an opaque local output scope. Since the search output
schema is not represented as a standalone stage, dataflow is marked incomplete
with an explicit diagnostic. The grammar accepts scalar-expression and tabular
inputs to `toscalar`, including recursively nested expressions and nested
search inputs recognized by Kusto 12.4.1.

Partition-local scopes attach to the exact authored stage occurrence. Identical
partition text inside a union input cannot acquire an outer partition's scope;
repeated outer stages retain distinct IDs and byte spans. Leading/trailing line
comments and whitespace after the pipe retain the complete authored stage span;
quoted text or comments containing fake operators do not become stages. Existing
block-comment tolerance is a parser extension: the pinned Microsoft reference
rejects those controls, and the oracle records their exact diagnostics.
Scope extraction remains limited to direct-root parenthesized bodies. Leading
`let` declarations are retained as ordered `LetContext` definitions and exact
`LetContextSource` bytes (including other leading statements); `Body` preserves the exact authored body. These are
additive, optional fields in native/semantic results and JSON. `LetContext`
expressions normalize line endings and trim surrounding whitespace; the source field
preserves comments, line endings and declaration order verbatim.

A supported body independent of those names retains local predicates only when
its declaration context is certified by a narrow, reference-verified subset:
each definition has an ordinary identifier or a single standard/verbatim
quoted-name component and one boolean, bounded
integer/real, ordinary/verbatim string or backtick string literal. This is a
syntax-form check, not evaluation or general validation of the enclosing query.
Compound scalar expressions, aliases, functions, tabular expressions, duplicate
names, unsupported prefix statements and enclosing parse diagnostics set
`LetContextIncomplete`. Their full authored context remains available, but no
local predicates are claimed, even when the body has no matching name. Any
possible lexical reference is listed in `UnresolvedLetNames` and makes the
scope explicitly `ExpressionIncomplete`, with a warning and no claimed
conditions, expression, fragments or pipelines. These names are candidates,
not resolved dependencies: a same-name column, local alias or function may
shadow a let. Scalars, aliases and functions are never evaluated or inlined by
this sidecar. Unsupported nested/tabular body shapes with leading declarations
also retain an incomplete authored scope, even if no possible let name occurs.
Consumers must check `ExpressionIncomplete` and `LetContextIncomplete`; an empty `UnresolvedLetNames`
list alone does not establish completeness. Bodies in nested source owners,
braced partition forms and general lexical binding remain unsupported.
Partition output dataflow remains opaque, and local predicates gain no root
field bindings. The root graph and expression contracts are unchanged.

Partition-local predicate scopes conservatively retain scalar membership items
only for the exact built-in calls `tolower()` and `toupper()` when their
arguments are string literals or nested calls to those same functions. This is
a bounded recognition subset, not general scalar-function evaluation. A
same-name `let` binding, differently cased or qualified call, unknown function,
field-dependent argument, or tabular membership expression prevents local
predicate extraction. Without leading declarations, the existing behavior omits
the unsupported scope; with declarations, authored incomplete metadata remains. Kusto's `in`
operator accepts scalar or tabular expressions, while these built-ins convert
string inputs to lower or upper case ([`in`](https://learn.microsoft.com/en-us/kusto/query/in-operator?view=microsoft-fabric),
[`tolower()`](https://learn.microsoft.com/en-us/kusto/query/tolower-function?view=microsoft-fabric),
[`toupper()`](https://learn.microsoft.com/en-us/kusto/query/toupper-function?view=microsoft-fabric)).

Search output is deliberately opaque: Microsoft documents that `search` adds
`$table` and selects a schema using `project-smart`, which can pack fields and
split differently typed columns. A search stage therefore has `Effect: "opaque"`,
an opaque output scope, a bounded diagnostic, and `Dataflow.Complete: false`.
This applies even to `search *`. Conditions after search have unknown input
bindings, including `$table` and fields assigned before search; a later explicit
assignment can establish a new binding. The search predicate still reads its
original **pre-search** scope and retains its exact text, kind, selectors, stage,
and pipeline. No source-table constant, collision rule, or generated output
binding is invented. See [search remarks](https://learn.microsoft.com/en-us/kusto/query/search-operator#remarks)
and [project-smart output](https://learn.microsoft.com/en-us/kusto/query/find-operator#output-schema).
Valid search queries keep their predicates and do not gain parse errors.

A direct search comparison `Key has_any(IDs)` can retain an occurrence-owned
`TabularInputs` link when `IDs` is one bare canonical tabular `let` operand.
The search stays one opaque `BooleanSearch`; its linked child owns the body's
filters and sources. Linked searches also expose their lexical environment and
containing `SourceSpan`, a half-open UTF-8 byte interval in the root authored
query. Each invocation's source span identifies its operand occurrence, including
repeated uses in the same search. Closed pre-search columns take precedence;
open inputs retain a `schema_dependent` column alternative. Exact quoted/cased
lexical identity is preserved. An unresolved opaque input or incomplete child
still withholds the root expression. Search output remains opaque even when its
operand body is complete. Multiple-value lists, selectors, inline tabular
operands, functions/formals and unknown `invoke` body output are outside this
bounded role. These source/ownership links do not evaluate `has_any` or certify
backend schema or execution. Microsoft's [tabular has_any example](https://learn.microsoft.com/en-us/kusto/query/has-any-operator)
and Boolean search role motivate this extension; no new SDK/server acceptance is
claimed. JSON validation checks retained anchors and graph structure; construction
alone authenticates them against the original whole-query text.

The strict input-event-type helper now returns an empty result for any chain
containing search, including older JSON graphs that label search as preserving.
This is a deliberate conservative compatibility change; ordinary where/filter
proofs and the documented legacy singleton fallback remain available.

Known tuple-producing scalar functions, including `series_stats`, the tuple
series-fit/decomposition functions, and multi-array `array_sort_asc`/`desc`,
make an owning `extend` or `project` stage opaque even with a single alias.
Microsoft's reference binder renames only the first tuple member for a simple
assignment and adds the remaining output columns; treating that alias as the
entire output would fabricate a complete schema. Source text, input scopes,
predicates, and earlier bindings remain available, while downstream fields
through that output have unknown provenance. No tuple member names or positions
are invented. Later explicit scalar assignments can establish new bindings.

Ordinary single-output functions, scalar wrappers/member selection, `_dynamic`
series counterparts, and array sort with one positional array (optionally
followed by literal `true`/`false`) keep their existing behavior. An unresolved
final array-sort argument can be an array or a Boolean, so its arity is opaque.
Recognition is exact-case and limited to direct unqualified built-in spellings;
local shadowing of one of those spellings remains opaque because its return
type is unresolved. Unknown
or qualified functions retain the existing syntax-only behavior, without a new
promise to resolve UDF return types. Parenthesized direct calls are recognized.
The [pinned reference function definitions](https://github.com/microsoft/Kusto-Query-Language/blob/18b93df72dfc77f9bd396e87412fc2ff35a090e2/src/Kusto.Language/Functions.cs)
return a decomposition tuple for `series_decompose_forecast`, although its
[public documentation](https://learn.microsoft.com/en-us/kusto/query/series-decompose-forecast-function)
describes one dynamic array; this disagreement is conservatively opaque too.
See [multi-column extend results](https://learn.microsoft.com/en-us/kusto/query/extend-operator)
and [series_stats output](https://learn.microsoft.com/en-us/kusto/query/series-stats-function).

An unaliased integer literal in `project` has a generated output name outside
this graph's finite naming contract, so the whole projection remains opaque.
Explicit aliases and quoted numeric column references remain distinct supported
paths. Legacy `ProjectedFields` stays available and does not prove a complete
output schema when the graph is incomplete.

An unaliased standalone integer literal in a `summarize` BY list also has
an unrepresented generated output name. The whole summarize stage is opaque
before publishing any metric or group bindings; authored source and legacy
aggregation/group summaries remain available. Explicit group aliases, quoted
numeric field names, and ordinary field groups keep their existing behavior.

`GetEventTypeFromConditions` proves a required canonical input `EventID` using
`Expression`, not the flattened list: every OR arm must require the same known
single literal ID, while an AND can retain an established requirement. Typed
RHS values and every membership/OR alternative are inspected. Opaque scalar or
search predicates establish no event type. Negated, field-valued, constructor,
computed, or ambiguous values are not evaluated.

Inference requires an internally consistent, complete single-input dataflow
chain containing only WHERE (including its `filter` alias) predicates. Stage/scope references must match
that chain. Projections, aliases, assignments, joins, nested pipelines,
aggregations, other operators (including `take`), lets, warnings and errors
currently return an empty string, even where a future lineage proof could
establish a type. This deliberately conservative result is not evidence that
the query cannot match the event. Exact column identity matters: `eventid` is
not `EventID`, and `EventCode` remains unmapped. Database/table-name behavior
is unchanged. These choices follow Microsoft's [case-sensitive identifiers](https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names),
[Boolean operators](https://learn.microsoft.com/en-us/kusto/query/logical-operators)
and [membership semantics](https://learn.microsoft.com/en-us/kusto/query/in-cs-operator).

Caller-built and JSON models undergo the same consistency checks; this does
not authenticate metadata or execute source text. Without dataflow, only a
legacy unambiguous single condition with no stage/scope metadata is supported.
Ambiguous flat lists, omitted conditions, invalid payloads, shared nodes,
repeated condition indices and cyclic/deep trees fail closed. Inference is
bounded independently of parsing: 4096 expression nodes, depth 64, a shared
4096-item condition/operand/dataflow metadata budget, and 128 KiB of inspected
metadata text. Larger models return an empty string without expanding Boolean
alternatives or executing any predicates.

`HasComplexWhereConditions` treats the documented `filter` alias as WHERE in
both native and legacy metadata. It inspects `Dataflow.Stages` as well as
legacy `Commands`: native WHERE operators need not appear in `Commands`.
It reports unevaluated scalar row filters such as `strlen(User)>2`, negation,
and the existing complex operator names (including native `matches regex`).
It does not execute predicates or bind inline function calls. Simple equality
and faithfully lowered constant-list term predicates keep their existing false
result. See Microsoft's [WHERE semantics](https://learn.microsoft.com/en-us/kusto/query/where-operator)
and [strlen function](https://learn.microsoft.com/en-us/kusto/query/strlen-function).

Local stage IDs, pipe-stage numbers, and pipeline IDs distinguish WHERE leaves
from known search or assignment stages. Nested pipelines retained in the same
result are inspected; separately parsed join/lookup children must be checked
independently. Unknown or conflicting stage attribution on a potentially
complex predicate is conservative. Unknown flat conditions and search leaves
need an established WHERE command or stage before they imply complexity.
A metadata-poor `BooleanScalar` is itself
evidence of a potentially complex row filter; a separate `BooleanSearch` alone
is not evidence of WHERE. Errored or malformed WHERE results and cycles return
true rather than claiming simple filters. Shared equality subtrees are allowed.
The iterative helper bounds structural work to 65,536 steps and inspected
stage/command metadata to 128 KiB; exhaustion returns true. Opaque predicate
text is never parsed or evaluated. Ordinary no-WHERE search/extend/project
results remain false. These checks do not authenticate caller-supplied metadata.

`datatable` and `externaldata` define their columns inside the query and do
not add physical `DatatableResult` or `ExtDataResult` datasources. Their
normalization surrogates are excluded by source occurrence; separately authored
tables with those names remain in the inventory, including beside constructors
and inside tabular wrappers.

`DataSources` preserves qualified bracketed table identities such as
`database("D").['A B']`; normalized parser surrogates are excluded by source
occurrence, while independently authored tables with those spellings remain.

`DataSources` retains authored physical table names `T` and `t` as distinct
identifiers in source positions; neither is an internal normalizer placeholder
or a Kusto Boolean literal.

`DataSources` excludes let aliases by exact identifier identity: for
`let Local=SourceA; local | where X==1`, it retains both `SourceA` and the
physical table `local`; referring to `Local` excludes that local alias instead.
This follows Kusto's [case-sensitive identifier rules](https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names).
Database names remain the documented case-insensitive exception. Exact let
identity also applies in recursively parsed join children. Bare, union and
qualified source-position bracketed identifiers are decoded for inventory,
including escaped/compound strings, dotted names and quoted keywords such as
`['where']`. Quoted field operands and string literals in predicates do not
introduce sources; function/property continuations are not treated as standalone
quoted table identities. Authored stage source remains unchanged. Unquoted
builtin/operator recognition and the existing table-name-only datasource
representation are unchanged.

Pipeline [`as` bindings](https://learn.microsoft.com/en-us/kusto/query/as-operator)
are also excluded from physical `DataSources` at subsequent unqualified source
occurrences, including membership subqueries and join/union branches. Binding
visibility follows authored order across ordinary query parentheses and statements.
Function and partition bodies isolate their declarations; mv-apply ON bodies export
ordered bindings, including an `as` operator at the start of the implicit input
pipeline. Matching is case-sensitive, and explicit
`table("U")` or `database("D").U` selectors still name physical entities when
`U` is an alias. This inventory handling does not add schema resolution or alter
existing parser diagnostics for unsupported alias spellings. Recursive join results inherit only aliases already visible at
that child's authored source position, including aliases introduced by earlier
sibling branches. Later aliases and expired function/partition-local aliases do not hide
physical sources. The same rules apply to the child physical-source inventory
in extraction and semantic APIs, including declaration-enabled variants.

Dataflow inputs referencing a visible `as` alias retain their authored `Source`
and carry `SourceKind: "as"`, an opaque scope, and an
`unsupported_source_dataflow` diagnostic. This includes alias sources in union
legs. Their graphs remain incomplete because the alias's defining rowset and
schema are not linked into the child graph. This does not resolve or copy
predicates from the alias definition.

`DataSources` is a bounded inventory of authored physical references, not a list
of resolved runtime inputs. For ordinary `let` statements, it includes physical
references in the authored RHS even when a binding is unused or shadowed by a
later declaration. That does not mean those definitions are selected or
executed. The inventory is not a complete lexical walk of every expression:
unused tabular user-defined function bodies are intentionally excluded, and
unsupported constructs may omit references. No source is resolved against a
server schema.

When a reachable scalar user-defined function contains a `toscalar()` tabular
subquery, source discovery includes authored sources in that function body and
the nested lets/functions that the body actually references; unused local
function bodies remain excluded. Calls to reachable scalar functions also
contribute resolvable positional actuals bound to tabular formals, including
formals unused in the function body. Tabular actuals of reachable scalar calls
are inventoried even when no scalar subquery occurs. Discovery is independent of
the order of sibling calls in an expression. Binding follows call-site lexical scope,
aliases, nested formal forwarding, and each reachable invocation; physical
sources and wildcard patterns retain authored order and are de-duplicated. A
formal parameter is not itself reported as a physical source. This inventory
does not resolve actuals whose table-versus-column role or binding cannot be
established structurally, and unsupported or unresolved expressions may omit
references. Those names are not invented as definite physical sources; the
existing incomplete-dataflow diagnostics remain applicable to reachable
`toscalar()` cases whose rowset dependency cannot be resolved.

[Wildcard union source selectors](https://learn.microsoft.com/en-us/kusto/query/union-operator)
are preserved separately in `DataSourcePatterns`
(`data_source_patterns` in JSON), on extraction and semantic results. For
`union K*,Other`, exact `DataSources` contains only `Other`, while patterns
contains `K*`. A genuine explicit `K` in `union K*,K` is retained. Selectors
retain spelling, case and qualification, including `database('D*').K` and
`cluster('c').database('d').K*`; comments within a selector are preserved.
Kusto documents
[wildcards in database and table qualifiers](https://learn.microsoft.com/en-us/kusto/query/cross-cluster-or-database-queries#qualified-names-and-the-union-operator);
cluster-name wildcards are not inferred as valid.
Quoted table identifiers and `table("K*")` remain literal identities rather
than wildcard selectors. Neither array expands patterns against a server schema.

This corrects older releases that reported wildcard-stripped normalization
placeholders such as `K` as physical table names. Consumers needing wildcard
source dependencies must adopt the additive pattern field. Source discovery
remains a bounded first-source heuristic: it does not promise all transitive
sources inside arbitrary union expressions or functions.

Recognized [`materialize()`](https://learn.microsoft.com/en-us/kusto/query/materialize-function)
and [`toscalar()`](https://learn.microsoft.com/en-us/kusto/query/toscalar-function)
query arguments are inventoried recursively, including nested wrappers and
expression-position subqueries. Exact sources and wildcard selectors retain
first authored occurrence order independently. For example,
`let n=toscalar(SourceA | count); Logs | where N>n` reports `SourceA` and
`Logs`, while `materialize(union K*,Other)` preserves `Other` and pattern `K*`.
Ordinary function callees such as `bool` or `strlen` are not physical tables;
bare or quoted tables with those names remain eligible sources. Constant
`table()` and qualified namespace selectors retain their existing identities.
`materialize` arguments are tabular. Because `toscalar` also accepts scalar
expressions, an unresolved bare argument such as `toscalar(Name)` does not
establish a physical dependency; known let declarations are inventoried
separately. Function dependency discovery remains limited to structurally
represented calls and the reachable scalar-subquery cases described above. Tabular operands of
`in`, `!in`, `in~`, `!in~`, `has_any`, and `has_all` are also inventoried from
authored balanced operand spans. Complete grouping, pipelines, query operators,
and complete constant table/namespace selectors provide tabular evidence; a
scalar comparison or arithmetic expression that only starts with such a
selector does not. Bare unknown
identifiers and scalar lists do not. This inventory preserves physical sources
and wildcard patterns without adding child filters to the root expression.
Unused function bodies remain excluded, and malformed or unsupported mixed
scalar/tabular operand syntax retains the existing conservative diagnostics.
Wrapper recognition uses authored keyword tokens, excluding comments and
literal contents. It shares parsing work/metadata limits and caps inventory
nesting at 64; limit exhaustion returns diagnostics without source certainty.
Only wrapper-owned normalization spans are withheld from fallback discovery;
unrelated normalized source occurrences remain eligible. Normalization source
mappings withhold selector-owned placeholders from exact
inventory; synthetic overlapping pieces are conservatively omitted. Separately
authored exact sources survive in source order. The private scanner without a
source mapping conservatively uses authored exact inventory for these queries.
Original query and
dataflow stage source text are unchanged, and opaque union schema diagnostics
remain independent of source inventory. Metadata and cooperative work budgets
apply to the pattern inventory and semantic copies as well.

Collection aggregation spelling recovery (`make_set`/`make_list` to the parser's
legacy aliases) recognizes only complete, unqualified built-in call names, with
whitespace or comments allowed before `(`. Longer or case-distinct user-defined
function names retain their authored identity in `ComputedExpressions`, including
inside child pipelines. String literals, quoted identities and comments remain
unchanged; authored dataflow stage and binding sources retain their original text.
See Microsoft's [user-defined functions](https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions)
and [make_set aliases](https://learn.microsoft.com/en-us/kusto/query/make-set-aggregation-function).

Join-kind alias normalization applies only to complete values in actual join
headers, with lexical trivia allowed around `kind` and `=`. Scalar assignments
such as `extend kind=leftantisemiValue` retain their exact column identity in
`ComputedFields` and `ComputedExpressions`; genuine join aliases retain their
canonical flavor and authored stage source. Quoted values and identifiers are
unchanged. See Microsoft's [extend syntax](https://learn.microsoft.com/en-us/kusto/query/extend-operator)
and [leftanti aliases](https://learn.microsoft.com/en-us/kusto/query/join-leftanti).

Reserved-field recovery for unquoted `pattern` and `nodes` leaves strings,
comments and quoted identities unchanged. Literal text, casing and typed RHS
source retain their authored identity, including in child pipelines. Previously,
whole words inside quoted values could be rewritten to internal field aliases.
See Microsoft's [string literal syntax](https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/string#string-literals).

Materialize normalization recognizes the complete, case-sensitive built-in
function name. A scalar function such as `dematerialize(B)` retains its full
name in `ComputedExpressions`, including inside join children or union legs;
strings, comments and quoted names are not rewritten. Existing whitespace
compaction in this legacy expression map is unchanged. Authored dataflow stage
and binding expressions retain their original source. See Microsoft's
[materialize syntax](https://learn.microsoft.com/en-us/kusto/query/materialize-function)
and [user-defined function naming](https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions).

Parser-produced `ComputedFields` and `ComputedExpressions` use exact-case keys.
`ClassifyFieldProvenance` compares exact column names. It now proves output
origins from validated dataflow rather than historical condition/computed-field
summaries. It supports a single selected-pipeline join followed by row filters
or schema-preserving operators. `joined` requires a known right output and
proven absence on the left; collisions or open left schemas are ambiguous.
Left-only and right-only semi/anti flavors restrict origins to their returned
side. Later projection, rename, assignment, additional joins, missing or malformed
graphs, and exhausted inference budgets return `ambiguous`. `join_key` denotes an
ON-clause role, not a guarantee that the named column survives in the output;
this bounded explicit role lookup remains available without dataflow, including
for multiple joins. Output-origin certainty requires the validated graph.
The helper revalidates reconstructed graphs and ignores stale `ExposedFields`;
structural validation does not authenticate caller-authored metadata. Work is
bounded to 65,536 items/steps and 128 KiB of inspected text per classification.
Expected private decoder resource or cancellation failures leave proof unknown;
unexpected internal decoder panics propagate to the direct classifier caller.

`JoinInfo.ExposedFields` (and the semantic equivalent) is a sorted list of the
right input's proven final column names when that side is returned by the join.
It follows supported closed scopes through assignment, rename and removal. It
is empty for left-only flavors and unknown/open/incomplete child outputs;
empty does not assert that an unknown child has no columns. Historical fields
and left-only ON keys are no longer included. Names describe the right input
before collision suffixes; they are not a full joined-result schema. Join keys
remain separately available in `JoinFields`, `LeftFields` and `RightFields`.
This follows Microsoft's [projection](https://learn.microsoft.com/en-us/kusto/query/project-operator)
and [join flavor](https://learn.microsoft.com/en-us/kusto/query/join-operator)
contracts. `User` and `user` remain distinct.

Callers constructing `ParseResult` values must preserve authored case in
computed-field map keys.
For `extend Fresh=src`, look up `"Fresh"`, not `"fresh"`; a separate raw field
named `fresh` remains distinct. These legacy maps describe the latest value
for each exact name. Use `Dataflow.Bindings` to retain successive assignments.

Aggregate function symbols also retain their case. An unaliased `SUM(Value)`
does not acquire the built-in `sum_Value` output: its summarize stage remains
opaque because the parser cannot determine that function's result schema.

Standalone bracket-quoted column selectors are supported in `project-away`,
`project-keep`, and `distinct`, including escaped, verbatim and compound string
identities. For example, `T | project ['A B']=src, Keep | project-away ['A B']`
removes the exact decoded column `A B` and preserves `Keep` and its binding.
This follows Kusto's [quoted identifier rules](https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names)
and [project-away semantics](https://learn.microsoft.com/en-us/kusto/query/project-away-operator).
Quoted selectors retain their authored stage source and remain separate from
unquoted wildcard patterns; quoted-name suffix forms such as `['Prefix']*`
are not admitted. For a provably closed input, `project-away` and `project-keep` resolve exact
names and admitted unquoted wildcard selectors to existing columns, preserving
retained binding identity and order. The new selector path remains opaque for unmatched selectors, unsupported
patterns, or inputs without a proven closed schema. Exact-only `project-away`
retains its legacy behavior on open and closed inputs, including unmatched
literal names. `distinct` preserves ordered named field lineage when its operand roles are represented; standalone `*` retains the input field environment, including open inputs. Unknown scalar-versus-column roles, duplicate names, wildcard mixtures, and unrepresented computed output names remain opaque. Physical-input bindings do not prove catalog existence. Distinct expressions retain their authored syntax during normalization. This records field lineage, not row deduplication semantics.
For explicit `extend` assignments that reference a proved lexical scalar, a
provably closed input with no same-named row column yields no row `SourceField`.
The assignment retains its authored expression and binding owner. Known row
columns take precedence; open inputs and unresolved scalar roles retain their
existing conservative attribution. This does not establish backend evaluation.
The exported `project-reorder` quoted-token accessor and parse-tree shape are
unchanged; quoted list selectors add accessors without replacing existing ones.

## Usage

### Basic Condition Extraction

```go
package main

import (
    "fmt"
    kql "github.com/craftedsignal/kql-parser"
)

func main() {
    query := `
        SecurityEvent
        | where EventID == 4624
        | where AccountType == "User"
        | where TimeGenerated > ago(1h)
    `

    result := kql.ExtractConditions(query)

    fmt.Printf("Found %d conditions:\n", len(result.Conditions))
    for _, cond := range result.Conditions {
        fmt.Printf("  Field: %s, Operator: %s, Value: %s\n",
            cond.Field, cond.Operator, cond.Value)
    }

    if len(result.Errors) > 0 {
        fmt.Printf("Warnings: %v\n", result.Errors)
    }
}
```

### Output

```
Found 3 conditions:
  Field: EventID, Operator: ==, Value: 4624
  Field: AccountType, Operator: ==, Value: User
  Field: TimeGenerated, Operator: >, Value: ago(1h)
```

Use `Validate` or `ValidateContext` when Kusto syntax compatibility matters.
They diagnose block comments (`/* ... */`), which Kusto does not support;
`ExtractConditions` can still recover conditions from such input. Validation
does not check whether referenced tables, columns, or functions exist.

For semicolon-separated KQL batches, use `ParseBatch`/`ParseBatchContext` and
`ValidateBatch`/`ValidateBatchContext`. Each top-level tabular expression gets
an independent `ParseResult` in authored order, with a UTF-8 byte `SourceSpan`
into the original batch. `let`, `set`, and `declare query_parameters(...)` statements apply only to later results;
each result keeps its own conditions, pipelines, and dataflow IDs. Batch validation
is syntax-only: it does not bind parameter types or enforce semantic constraints
such as the documented restriction against defaults for `dynamic` parameters. As with
`ExtractConditions`, a result's `DataSources` includes physical sources from
visible let RHSs even when those bindings are unused or later shadowed. Batch
validation checks every result under one shared parser budget. The extractor
retains conditions proven necessary and independent of query parameter references,
withholds affected conditions and dataflow, and marks the expression incomplete
because it cannot resolve column-versus-variable precedence without an input schema.
Root partition and mv-apply scopes are withheld with their missing dataflow owners.
It returns an explicit diagnostic for these cases.
The existing single-query APIs retain their one-result behavior.

### Advanced Usage

```go
// Extract with full context
result := kql.ExtractConditions(query)

// Access extracted data
for _, cond := range result.Conditions {
    fmt.Printf("Condition: %s %s %s (negated: %v)\n",
        cond.Field, cond.Operator, cond.Value, cond.Negated)
}

// Get referenced tables
for _, table := range result.Tables {
    fmt.Printf("Table: %s\n", table)
}

// Get all fields
for _, field := range result.Fields {
    fmt.Printf("Field: %s\n", field)
}
```

## Supported KQL Features

| Feature | Status |
|---------|--------|
| where clauses | Supported |
| project / extend | Supported |
| summarize | Supported |
| join / union | Supported |
| let statements | Supported |
| Scalar functions | Supported |
| Aggregation functions | Supported |
| Time expressions | Supported |
| Regular expressions | Supported |
| Dynamic arrays/objects | Supported |
| Comments | Supported |

## API Reference

### Types

```go
// ExtractionResult contains all extracted information from a KQL query
type ExtractionResult struct {
    Conditions []Condition  // Extracted filter conditions
    Tables     []string     // Referenced table names
    Fields     []string     // All field references
    Errors     []string     // Non-fatal parsing warnings
}

// Condition represents a single filter condition
type Condition struct {
    Field      string   // Field name being filtered
    Operator   string   // Comparison operator (==, !=, >, <, contains, etc.)
    Value      string   // Filter value
    Values     []string // Multiple values for 'in' operator
    Negated    bool     // Whether condition is negated (not, !)
    Function   string   // Function wrapping the condition (tolower, toupper, etc.)
}
```

### Functions

Null and empty filter functions retain their KQL names in `Condition.Operator`:
`isnull`, `isnotnull`, `isempty`, and `isnotempty`. Empty checks include the
empty string and are distinct from null checks. This corrects earlier output
that mapped `isempty` to `isnull` and `isnotempty` to `isnotnull`; consumers
matching operator names should handle all four. Boolean comparisons and `not`
are reflected in `Condition.Negated`. Calls used to compute columns or aggregate
values do not create row filters.

```go
// ExtractConditions parses a KQL query and extracts all conditions
func ExtractConditions(query string) *ExtractionResult
```

## Query corpus coverage

Collected Azure Monitor, SlimKQL, and Intune queries, together with focused
regression tests, cover filters, scalar expressions, nested Boolean logic,
literals, functions, tabular operators, joins, projections, aggregations, and
normalization boundaries. The corpus test excludes template-generated rows and
distinguishes extracted expressions from valid no-predicate queries and
unsupported syntax.

## Grammar

This parser uses ANTLR4 with a comprehensive KQL grammar. The grammar files are included:

- `KQLLexer.g4` - Lexer rules
- `KQLParser.g4` - Parser rules

To regenerate the parser after grammar changes:

```bash
make generate
```

## Contributing

Bare `make` and `make build` compile both the root and generated-corpus Go
modules without running tests. Bare `make` previously ran the root race suite;
use explicit `make test` or `make all` to retain that test behavior.

Contributions are welcome! Please ensure:

1. All tests pass: `make test`
2. Code is formatted: `make fmt`
3. Linter passes: `make lint`

## License

AGPL-3.0 - see [LICENSE](LICENSE) for details.

## Related Projects

- [spl-parser](https://github.com/craftedsignal/spl-parser) - Splunk SPL parser
- [CraftedSignal](https://craftedsignal.com) - Detection engineering platform

### Summarize output boundaries

Represented summarize columns use case-sensitive unique output names, reserving
BY outputs before allocating metrics in authored order (for example, repeated
`sum(Bytes)` outputs `sum_Bytes` and `sum_Bytes1`). Duplicate declarations and
unaliased groups with unknown output names keep the whole stage opaque; legacy
summaries remain available without invented finite bindings.

Dataflow leaves a whole `summarize` stage opaque when documented row-returning
`arg_max`/`arg_min` (including `argmax`/`argmin`) or multi-expression/wildcard
`take_any`/`any` cannot be represented as one finite aggregate column. An
unaliased single-expression `take_any` is also opaque because its default output
name is not represented by the legacy summary. Explicitly aliased single-value
`take_any`, direct-column `any(Name)`, `take_anyif`, `count()`, and scalar aggregates
retain their existing graph behavior. Legacy aggregation summaries and authored
stage text remain available; opaque stages do not publish fabricated bindings.
This boundary does not validate backend function signatures or execution.

Plural `percentiles`/`percentilesw` with multiple percentile ranks also make the
whole summarize stage opaque. An explicitly aliased one-rank plural aggregation
keeps its existing single-column graph behavior. Unaliased `percentile`,
one-rank plural forms, and `percentiles_array` remain opaque because their
rank-dependent/default names are not represented by the legacy summary.
Explicitly aliased scalar and array-returning forms (including the documented
dynamic percentile-array argument) keep their existing graph behavior; multiple
arguments alone do not imply multiple outputs. This narrow boundary preserves
legacy names and does not validate signatures.

Unaliased three-argument `percentilew` and `percentilesw_array` with at least
three positional arguments also leave the whole stage opaque: their default
output names are not faithfully represented by the legacy summary. The weighted
array remains one output, including its dynamic percentile-list form; opacity
does not assert multiple outputs or choose a disputed default name. Explicit
aliases retain their existing graph behavior. This rule does not extend to named
arguments, other functions or unsupported arities.

For exact lowercase `make_bag` with one or two positional arguments and an
ordinary original unquoted column such as `p`, the unaliased output is `bag_p`.
The legacy aggregate and finite graph binding share that identity. Other
unaliased `make_bag` argument shapes (including paths, quoted names, computed
values and normalized origins) leave the whole summarize stage opaque before
any metric or group bindings; their authored source and legacy summaries remain.
Explicit aliases keep their existing output spelling and representation. This
narrow naming contract does not validate input types or backend signatures.

Documented scalar aggregate names use their language result-name policy:
`buildschema` uses `schema_`, conditional list/set/bag builders use `list_`,
`set_` or `bag_`, and `tdigest_merge`/`merge_tdigest` use `merge_tdigests_`.
`make_list_with_nulls` uses `list_`; `binary_all_and`/`or`/`xor` and `take_anyif`
use the first argument's result name. Quoted/parenthesized direct names and
provably unnamed prefix expressions are represented. Unaliased names requiring
schema-dependent path naming, uncatalogued nested function policies or generated
`ColumnN` allocation make the whole summarize dataflow opaque; explicit aliases
retain their authored output identity. Legacy summaries remain available.

### Ordered aggregate results

Summarize keeps one `Aggregation` per authored call. Parenthesized declarations
and `percentile`, `percentiles`, `percentilew`, and `percentilesw` additionally
carry optional `result` metadata: the zero-based `call_ordinal` among all calls
in that stage, exact authored RHS `expression`, `complete`, and ordered
`outputs` (`ordinal`, `column`, `binding_id`). Integer literal ranks have proven
default names; fully supplied aliases can also name decimal/exponent ranks.
Unproved defaults, unsupported calls, invalid declarations or an opaque sibling
keep the result incomplete with no output IDs.

A committed single output mirrors legacy `Column`/`BindingID`. Multiple outputs
leave both legacy fields empty and retain `StageID`; consumers must read the
result members. Complete means the containing stage committed every member,
including historical definitions later replaced by a simple declaration. Final
visible `FieldScope.BindingIDs` excludes replaced definitions; historical stage
IDs and immutable result ordinals remain. Semantic conversion deep-clones the
result and its outputs. Ordinary scalar calls retain a nil result. Adding the
optional struct field affects external unkeyed `Aggregation` literals; keyed
literals and field readers remain source-compatible. This metadata describes
provenance, not percentile execution or a consumer execution catalog.

Non-STAR multi-expression `take_any` also uses ordered result members, one per
original argument. Direct fields keep their names, inner declarations provide
names, and proven unnamed expressions use `any_arg<i>` with the original
zero-based argument index. Outer aliases override successive members; partial
aliases require proven remaining names. Unknown defaults, empty/malformed
labels, STAR and multi-output AS retain whole-stage opacity. Ordinary
single-expression calls keep `Result=nil` and existing scalar compatibility,
including explicitly named unknown expressions and AS suffix allocation.
Every member remains an aggregate from the same sampled-row call, with the
same exact whole-call expression; members are not independent sampling calls
or passthroughs. This adds provenance, not execution or deterministic sampling.

Modern lowercase non-STAR `arg_min` and `arg_max` expose one ordered Result
member per argument, including the selector at ordinal zero. Direct and inner
names are retained; unnamed selectors use `min_`/`max_`, and later unnamed
members use `min_<original-selector-name>_arg<i>` or its `max_` equivalent.
Outer declarations override successive names; unknown required defaults keep
the whole stage opaque. Selector-only calls also expose Result. Simple ASSIGN
uses tuple replacement, while AS keeps suffix allocation and remains opaque
for multiple outputs. STAR, deprecated spellings and unknown cardinalities
remain unsupported. Each member retains the exact whole-call source and common
input ownership; this adds provenance, not row-selection execution guarantees.

`print`, `range`, inline `datatable`, and `externaldata` sources declare columns in the query.
Supported constructors have a source stage with `Effect: "generate"`, no
rowset inputs, `PipeStage: -1`, and a closed output scope. Ordered bindings have
`Kind: "generated"` and an empty `InputScopeID`. Datatable and externaldata
bindings retain their authored `declared_type`; explicitly named print bindings
retain their scalar RHS in `expression`. The stage's `source` retains the full authored
constructor. Datatable and range bindings do not invent a scalar expression
for a column containing multiple generated rows.

Static datatable/externaldata schemas, a named range column, and print with
explicit unique output names participate in projection and invocation lineage.
A single unnamed scalar `print` expression publishes the generated `print_0`
column without inferring its type. Multiple unnamed scalar expressions publish
ordered generated columns (`print_0`, `print_1`, and so on), also without
inferring their types, matching the documented [`print x, x, y, y` output
names](https://learn.microsoft.com/en-us/kusto/query/named-expressions). The
documented two-argument form with one unnamed
expression first and one uniquely named expression second publishes both
outputs in order. Duplicate names and unrepresented constructor shapes remain
opaque with `unsupported_source_dataflow`. The graph describes column ownership,
not type validation, coercion or row evaluation. Generated fields have no
physical `SourceField`, and a generated `EventID` cannot prove a Windows event
type. Datatable rows remain authored text; schema completeness does not certify
row-value syntax or constant expressions. Nested and join-child constructors
retain their own source owners;
union output lineage remains incomplete. Named tables, including a physical
table named `DatatableResult` or `ExtDataResult`, or quoted keyword names,
retain their existing input semantics. Externaldata URI lists and options remain
authored syntax; no URI is fetched, and URI expression/query-parameter evaluation
and storage authentication are outside this source-lineage model. This follows
Microsoft's
[`print`](https://learn.microsoft.com/en-us/kusto/query/print-operator),
[`range`](https://learn.microsoft.com/en-us/kusto/query/range-operator),
[`datatable`](https://learn.microsoft.com/en-us/kusto/query/datatable-operator), and
[`externaldata`](https://learn.microsoft.com/en-us/kusto/query/externaldata-operator)
definitions. The pinned SDK checks static schemas and diagnostic boundaries;
Go tests separately check binding ownership and nonphysical provenance.

The generated `DatatableColumn` context adds a `QUOTED_IDENTIFIER` accessor for
bracket-quoted schema names. Existing getters remain; custom implementations
of that generated context interface must provide the additional accessor.

### Release batching

To merge changes without publishing a release immediately, include
`[defer release]` in the head commit message pushed to `main` or `master` (for a
squash merge, include it in the squash commit subject or body). Test, lint, and
security validation still run; only the semantic release job is skipped. The
marker is case-insensitive and applies to that push's head commit, not earlier
commits in the same push. A later unmarked push runs semantic release normally,
including deferred conventional commits since the last release tag. The marker
does not cancel a release job from an earlier push.

Join ON clauses preserve key metadata through parentheses and `and` conjunctions,
including mixed common-column and `$left.A == $right.B` keys. Each key list keeps
its authored order, and left/right pairs remain aligned. Grouped conjunctions retain common-column and qualified equality key roles;
this does not certify the operand types required by a concrete schema. Unsupported conditions report a diagnostic and omit key
metadata. Local ON recovery also suppresses keys, while an unrelated later syntax
error preserves an independently parsed join's keys. This handling does not add
schema-dependent join validation.

Join keys also accept bracket-quoted column identifiers, including mixed
`$left.['A A'] == $right.B` pairs and grouped conjunctions. Key lists contain
decoded column names and preserve authored order. Their source mapping remains
independent of dynamic property selectors in child filters. Unsupported bracket
expressions or malformed ON clauses report diagnostics without publishing keys;
this support does not validate column types or schema existence.

### Corpus inventory reporting

The frozen corpus inventory records all 1,031 collected occurrences: 652 AzureMonitor, 320 SlimKQL and 59 KQL_Intune. The source also contains 50,000 Generated rows; these are a separate synthetic population and excluded by the explicit source filter. Names are display labels, while original array indices identify occurrences. Source provenance and validity remain unresolved.

The inventory executes `ExtractConditions` and `AnalyzeQuery` on every collected occurrence and retains their full native outputs. Inventory integrity checks accounting, input hashes and execution, not support. Diagnostic and incomplete results remain visible debt; whole-original-input consumption and independent correctness are unverified. In particular, validation of a normalized query cannot establish consumption of leading `let` bodies. The strict gate therefore remains false; neither this inventory nor its counts establish backend execution equivalence.

A supported bare tabular `has_any` operand can expose a `tabular_inputs` link
from its opaque scalar predicate to an occurrence-owned `BindingGraph` invocation.
`resolution: lexical` means the input scope proves a same-named column absent;
`schema_dependent` preserves an unknown current-input column alternative and
marks the invocation as conditional. Its body represents the possible lexical
interpretation, not proof of catalog binding or execution. Captured scalar names
whose row-column precedence is unresolved mark that invocation incomplete with
an explicit diagnostic. Declaration-local `LetDeclaration.Result` remains a
separate conservative analysis and is not an alias of the invocation body.

For the bounded `arg_max(column, *) by column` shape, an aggregation result may
be complete while `schema_unknown` is true: its wildcard input scope is explicit,
its group bindings are known, and its wildcard output columns are not enumerated.


### Bare real boundary source lineage

A later bounded make-series source arm accepts exactly one native `REAL_NUMBER`
boundary token at independently optional main `FROM` then `TO` or alternate range
start/end. It extends the existing shared atom owner, preserving ordinary names,
unsigned `INT_NUMBER`/`LONG_NUMBER` (including zero), and main-only native datetime
literals. Fraction, exponent and leading-dot grammar alternatives retain authored
spelling; an exponent sign belongs to one token and is distinct from outer unary
signs. Zero bounds do not use the step nonzero scan. Main ordering, exact three
alternate arguments, step/duration/name policies, seventeen selected callees,
eight metric arithmetic families, defaults, groups, actual/foreign row owners,
shared finalizer, ordered closed inventory and atomic publication remain
unchanged. Boundary and step atoms add no row leaves, outputs, conditions or
physical-row `SourceField` hints.

Independent pre-product facts cover 89 fresh positives: 48 cells from three native
real grammar alternatives, four boundary positions and four metric families; 14
both-bound class/layout cells; and 27 supplementary spelling/callee/group/default/
trivia/foreign-actual/minimized cases. These finite spellings do not exhaust all
lexer strings. Five exact retained historical real-bound queries have separate
later source-owner expectations through complete-query equality routing and the
existing eight-public-API/typed-JSON owner oracle. Both old ordered literal
streams, arrays, query bytes, IDs, classification declarations and population
guards remain unchanged. The four numeric-bound exclusion histories retain their
48-row population; the main-bound `atom/2` retains its 35-row population. Temporal
axis history proves authored source intent only. Fifty-four independent excluded
controls preserve the old atom, step, clause, callee and actual-owner boundaries.

Real steps, hexadecimal/decimal/general boundaries, outer unary signs,
parentheses/calls/computed boundaries, malformed ordering/arity and alternate
datetime remain excluded. Valid compatible scalar constants and axis domains
remain caller preconditions. No scalar binding identity/evaluation/type/value/
constancy/order/range/overflow/domain/coercion/compatibility, bin/array/row/default-
fill/null/missing or backend guarantees follow. Truth remains positive equality
with grouped AND/OR.


### Bare real step source lineage

A later bounded make-series source arm accepts exactly one native `REAL_NUMBER`
step token at the existing shared main/alternate step position. Fraction,
exponent and leading-dot alternatives retain authored spelling. The existing
budget-charged nonzero digit scan stops at `e`/`E` only for real tokens: exponent
digits cannot make an all-zero significand pass. Thus `0.0`, `0e10` and `.0e-1`
stay excluded, while `0.01`, `1e-1` and `.5` are eligible source spellings. Internal
exponent signs belong to one token; outer unary signs remain excluded. Integer,
long, duration and ordinary-name policies, including month/year and zero guards,
remain unchanged. Exact cursors, main clause order, three alternate arguments,
seventeen selected callees, eight arithmetic families, defaults, groups,
actual/foreign row ownership, shared finalizer and atomic ordered closed outputs
remain unchanged. Step atoms add no row leaves, outputs, conditions or physical-
row `SourceField` hints.

Original independent pre-product facts covered 68 fresh positives (24 cells from
three native real grammar alternatives, two layouts and four metric families;
eight bound-class/layout cells; 36 supplements), four exact historical queries
and 54 exclusions. Compiled RED retained 72 positive failures and 54 exclusion
passes. The first full root suite exposed one root fixture error: a symbolic
open input `T` is supported by the existing source-owner policy and is distinct
from an opaque actual input. Root V2 retains the original query as a 69th positive
with physical source `T` and its actual symbolic owner, and replaces only the
`owner/opaque` negative with an `evaluate opaque()` predecessor. The product and
all other issued fixtures stay frozen. Corrected coverage is 69 fresh positives,
four histories and 54 exclusions; no V2 RED or successful first-full claim follows.
The original failed run, facts and tests remain retained. Finite spellings do not
exhaust all native lexer strings.

One complete-query equality dispatcher routes only the four later historical
source-owner expectations through the existing eight-public-API/typed-JSON
adapters. Both entire original ordered literal streams, arrays, query bytes, IDs,
classification declarations and population guards remain intact: integer-step
103 positive/five historical/32 excluded, real-bound 89 positive/five historical/
54 excluded. Long-axis histories assert authored source intent only. Zero-real
significands, decimal/general step expressions, outer unary signs,
parentheses/calls/computed forms, malformed clauses, alternate datetime bounds
and unproved actual row ownership remain excluded under their prior policies.

Lexically nonzero significand proves only source spelling. Valid compatible
positive scalar constant values and domains remain caller preconditions,
including finite/nonzero representability, underflow and overflow. No scalar
binding identity/evaluation/type/value/constancy/order/range/domain/coercion/
compatibility, bin/array/row/default-fill/null/missing or backend guarantees
follow. Truth remains positive equality with grouped AND/OR.


### Bounded hexadecimal make-series step lineage

A later bounded make-series step arm admits one native `HEX_NUMBER` token at
the shared main/alternate step position when at least one hexadecimal digit
is nonzero. Prefix and digit case are retained exactly; `0x0` and `0X00` remain
opaque. Outer signs, additional tokens, and computed expressions remain excluded.
The token is source shape only: no magnitude, range, type, coercion, scalar
compatibility, binning, array, row, null/missing or backend behavior is proved.
The independently expected public cases cover lowercase/uppercase spellings,
main and alternate layouts, zero controls, and downstream positive equality
binding. Truth remains positive equality with grouped AND/OR.


### Bounded multiple-group make-series source lineage

The existing `make-series` source owner additionally accepts a nonempty,
comma-separated list of native column names or existing `name=name` aliases
in either supported suffix layout. Each group reads the same actual upstream
rowset independently; earlier aliases in the list do not become inputs to
later groups. Repeated source columns under distinct aliases are supported.
Decoded output names must remain distinct across every group, metric and axis.
Outputs preserve authored group order followed by the unchanged metric and axis.
The shared source planner, atomic actual-input proof and finalizer retain exact
expressions, closed assignment ownership, foreign invocation identity and no
physical-row `SourceField` hints. Temporary list growth and traversal consume the
shared request budget.

Independently frozen facts cover 95 fresh standard queries (including a finite
64-case layout/order/alias-mask/metric core), three group-caller queries, nine
exact historical queries and 35 exclusions across eight public APIs and typed
JSON. Caller cases preserve ordered `project G,H`, typed string positive equality
and authored grouped AND/OR on the same returned graph, including foreign series
outputs. Original historical query bytes, IDs, classification declarations,
expected arrays, populations and all six ordered literal streams remain intact;
one complete-query equality dispatcher supplies their later source expectations.
Resource checks distinguish full-request exact/one-less work and entry cancellation
from direct source-owner/finalizer entry checks. Checked returned-graph caller and
finalizer corruptions exercise the independent ownership guards.

Malformed lists, computed/non-name members, decoded output collisions, missing or
scalar-only closed inputs and unproved opaque actual owners remain excluded.
Symbolic open row inputs retain their existing policy. Existing aggregate,
argument, axis, default, boundary and step restrictions remain in force. Finite
cases do not exhaust all spellings or group lengths. Valid compatible source
schema and scalar values/domains remain caller preconditions. This establishes
source inventory and ownership only: no grouping values, rows, arrays, binning,
schema types, null/missing behavior, default filling or backend execution is
proved. Truth coverage remains positive equality with grouped AND/OR only.


### Bounded named arithmetic make-series grouping

The shared source owner additionally accepts explicitly named group expressions
within the existing bounded arithmetic token envelope: decoded row names, native
integer/long/real/hexadecimal numeric atoms, unary `+`/`-`, binary `+ - * / %`, and
balanced parentheses. Bare native-name groups retain their earlier behavior;
non-name expressions require an explicit native output alias. Exact authored
expressions and output order remain groups, metric, axis. Every row occurrence,
including repeats, resolves independently against the same actual upstream;
earlier new group aliases are never inputs. Numeric-only groups, including zero,
have no row leaves. Decoded duplicate/colliding names and an unsupported sibling
reject the whole inventory before publication. Temporary per-group associations,
source traversal and output growth consume the shared request budget. The shared
planner/finalizer retain closed assignment ownership and exact actual scope IDs.

Independently authored facts cover 117 standard queries, eight exact historical
promotions, five caller cases and 37 exclusions (167 unique queries). The original
five complete historical literal streams, arrays, IDs, classification flags and
populations remain intact; one complete-query equality dispatcher supplies later
expectations. A single parameterized returned-graph caller guard checks ordered
projections, exact numeric/string positive equality leaves, computed markers,
empty physical `SourceField`, binding/scope ownership and explicit Boolean trees.
The old G/H string AND/OR callers keep their original facts through a thin adapter.
The shared resource runner separates full-request exact/one-less work and entry
cancellation from fresh direct-owner/finalizer entry checks, including repeated
and empty constant leaf associations. Deliberate typed caller, semantic-only RHS
and group-input finalizer corruptions exercise those guards. The first full root
checkpoint exposed a no-op foreign corruption target caused by query-local scope
IDs; a root-authorized harness repair uses the actual constructor's complete
query-path/scope reference. Product and independent expectations were unchanged.

Calls outside the bounded aliased `bin` source form below, member/index access,
automatic names, strings/Booleans/logical or
comparison group expressions, malformed spans, collisions, missing/scalar-only
or opaque inputs and existing clause/callee restrictions remain excluded. Finite
cases do not exhaust spellings or group lengths. Valid compatible numeric source
schemas and scalar values remain caller preconditions. This represents source
inventory and ownership, not group values, arithmetic evaluation or result types,
arrays/rows/binning/default-fill, null/missing behavior or backend execution.
Truth coverage remains positive equality with grouped AND/OR only.

Corruption checks preserve each returned extraction or semantic DTO type through
one shared typed clone helper. Every exact mutation subject must first pass the
same caller guard, preventing semantic-tree normalization from making rejection
vacuous. Embedded semantic-only operand mutations also preserve the flat leaves.

### Bounded named bin make-series grouping

An explicitly aliased complete lowercase unqualified native `bin` call with two
positional arguments adds a bounded group source form. Each argument must consume
the existing arithmetic token envelope; their decoded row occurrences retain
argument order and repeats, while numeric constants and the callee add no row
leaves. The shared parenthesis and argument owners distinguish internal commas
from group separators. Only used `bin` calls require an unambiguous builtin lexical
identity; scalar/function/tabular shadowing stays opaque, and unrelated names do
not block the builtin. Every group, metric and axis row input resolves against
the same actual upstream before atomic publication, retaining exact expressions,
group/metric/axis order, collision checks and the common finalizer. Frozen facts
cover 65 public cases (including 48 finite cells), one exact historical bin
promotion, the original named local `T` constructor, three typed callers and 30
exclusions through eight public APIs and typed JSON. Existing budget and pristine
mutation guards are reused. The old 37 arithmetic-group exclusion literals and
population remain intact, with only the exact prior bin query promoted. Nested
calls, whole-call parentheses, around-call arithmetic, other/quoted/case-variant
callees, automatic names, malformed or unproved inputs remain outside this arm.
Compatible scalar values and schemas are caller preconditions. No grouping math,
result type, bins, arrays, rows, default-fill, null/missing or backend execution is
proved; downstream truth coverage remains positive equality grouped AND/OR.

### Bounded scalar-call make-series grouping

The bounded `make-series` group owner also accepts an explicit alias using
exactly `tolower(Column)` or `toupper(Column)`, where the sole argument is one
direct identifier from the actual upstream input scope. The native builtin must
not be shadowed by a lexical scalar. The transforms remain independent of the
metric and can accompany any metric form already represented by the bounded
make-series lineage owner. The authored expression is retained and its direct
field dependency is recorded; no case conversion, input type, runtime value, null or
missing behavior, array, row, or backend result is evaluated or established.
The same bounded owner accepts an explicit alias using exactly
`replace_string(Column, LookupString, RewriteString)`, where the first argument
is one direct upstream identifier and both remaining arguments are single
string-literal tokens. It records only the direct column dependency and retains
the authored expression; it does not perform string replacement or establish
input type, runtime value, null or missing behavior, arrays, rows, or backend
results ([`replace_string()`](https://learn.microsoft.com/en-us/kusto/query/replace-string-function?view=microsoft-fabric)).
Other calls and argument shapes remain opaque. Downstream predicate coverage
remains positive equality with grouped AND/OR only.

## Native syntax walking

`WalkSyntaxContext(ctx, query, listener)` walks the generated, typed KQL parse
tree synchronously under the parser's existing input, nesting, token, work, and
time bounds; listener code must return cooperatively because callbacks are
trusted application code. Use it when a caller needs grammar nodes such as
function formals, body-local lets, expressions, or calls. `ErrInvalidSyntax`
identifies invalid UTF-8 or input rejected by the supported native grammar.
`ErrSyntaxResource` identifies
parser limits and cancellation/deadline failures, while `errors.Is` retains the
underlying context cause. Callbacks receive borrowed read-only nodes valid only
during the callback. A failed walk may have delivered a callback prefix, so callers
must discard any derived result on error. Syntax traversal does not resolve
bindings or types, establish completeness, or guarantee backend behavior.

A function's body can have several typed owners. A simple braced scalar body
without local lets or a final semicolon, such as `let F=(n:long){n+1}`, is a
direct `LetStatementContext.Expression()`. Bodies with local lets use
`FunctionBody()`. Existing direct tabular bodies and call-shaped bodies such as
`{tolower(s)}` retain their direct `TabularExpression()` owner. Inspect the
function header and then its complete body carrier; the chosen syntax owner
does not establish whether the function returns a scalar or a table. This
expands the direct scalar carrier to simple bodies previously delivered under
`FunctionBody`, including `{n>0}`. Zero-argument functions still have the direct
header parentheses even though `FunctionParameters()` is nil.

A leading `union TableA, TableB` has a native
`TabularSourceContext.UnionOperator()` owner with ordered `UnionTables` and
`UnionTable` children. Direct union lets and function bodies retain their
`LetStatementContext.UnionOperator()` owner; a piped union remains a
`TabularOperatorContext.UnionOperator()`. In native source position, unquoted
`union` belongs to the operator and requires an arm. The quoted table name
`['union']` retains its ordinary table-name role. This source admission applies
to native walking; ordinary semantic parsing and global identifier compatibility
keep their existing rules. These nodes establish syntax ownership, with table
existence, physical-source authority and backend behavior left to the caller.

Native union operands can also begin with an unquoted identifier function call,
such as `union F()`, and retain existing dotted call or property suffixes. A call
root belongs directly to `UnionTableContext`; its arguments and path suffixes
keep their existing native owners and authored spans. Existing qualified table
names keep their table owners. Wildcards and quoted or keyword call roots remain
outside this bounded addition. Syntax admission does not resolve a function, its
return type, table existence or backend behavior.

Native `union` headers also preserve unsigned-decimal `hint.concurrency` and
`hint.spread` values in their existing `UnionParameterContext` owners. The direct
`HINT_DOT`, name `IDENTIFIER`, `ASSIGN` and `INT_NUMBER` terminals retain authored
spans; parameter order remains visible alongside options such as `kind=outer`.
This bounded syntax addition leaves ordinary semantic parsing unchanged. Other
Microsoft `WordOrNumber` value forms remain outside this hint contract; their
absence does not establish vendor invalidity. Syntax ownership does not resolve
the hint's execution type, range, performance effect or backend behavior.

For native syntax walking, a bracket token coalesced by the generated lexer is
split into typed `LBRACKET`, `Expression`, and `RBRACKET` nodes when it follows
a scalar expression. This represents documented forms such as `parts[0]`,
`parts[index]`, parenthesized arithmetic subscripts, and quoted string keys;
the fragment lexer shares the same work, token, nesting, and cancellation
budget and retains authored rune coordinates. Standalone quoted names,
qualified names, entity-group selectors, and datatable payloads keep their
existing roles. This is syntax representation only and makes no binding,
evaluation, or backend claim.

After an `externaldata` schema, the same native cursor disambiguates a
coalesced URI-list bracket. The generated grammar receives real list delimiters
and ordered `ExternalDataUriContext` children. Empty lists and a single trailing
comma are supported. A single ordinary, verbatim, or multiline string retains
its direct token accessor; parameter references, calls, indexed expressions,
and URI-owned pipelines retain typed expression children. Ordinary and verbatim
strings retain their supported `h`/`H` prefixes. The cursor shares the existing
parsing budget and preserves authored rune coordinates; it does not fetch or
validate storage.

Native walking also represents adjacent string tokens, including inside calls,
with a distinct `NativeCompoundStringLiteralContext`. This node owns the ordered
authored tokens and their source interval; it is not a decoded `LiteralContext`
or a constant value. Whitespace and line comments may separate the parts. Native
validation rejects block comments between compound parts or within a URI list,
using the same budgeted token stream.

The generated URI grammar admits these additional forms in ordinary parser mode
too; compound primary expressions and the extra trivia validation are enabled
only for native syntax walking. Semantic extraction keeps its existing source
and constant authority rules: native acceptance does not prove a connection
string, physical root, binding, return type, or backend behavior. Rejection by
the bounded native grammar is not proof that a query is invalid in Kusto. Raw
generated lexer/parser callers do not receive the syntax-walk cursor's bracket
disambiguation. Existing rule indexes are preserved; direct implementations of
the generated listener or visitor interfaces must add the new compound-rule
methods, while embeddings of their generated base types inherit them.
