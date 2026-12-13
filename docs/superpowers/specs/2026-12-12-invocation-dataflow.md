# Invocation-owned binding and rowset dataflow

## Problem and outcome

Query-defined functions and reachable tabular lets currently lose their
declaration, invocation and predicate ownership before graph construction.
PR247 established one immutable declaration analysis. Consume that analysis
through extraction, including captures, actual arguments and body graphs.
This changes the existing extraction and semantic APIs; do not hide the feature
behind a new opt-in API merely to preserve old unsupported-result assertions.

Every evaluation occurrence owns a distinct frame and body ParseResult. A
declaration is a reusable lexical template, never a shared mutable body graph.
Root predicates do not absorb body or argument predicates. Unknown/recursive
ownership remains explicitly unsupported, with no fabricated complete graph.

## Evidence and limits

Base main: 8c3672bfd62b62121986895f3b3709c196e1a9bf, tree
9db1544accf8f193080dd98ccc75437f8d3a5e8e.

The existing pinned Kusto SDK 12.4.1 probes establish identity carries extra
actual columns, while `project v` removes them; undeclared body access is KS142.
New probes under `.Codex/parser-verification/kql-invocation-dataflow-design-20261212`
establish implicit invoke input precedes written actuals, literal defaults,
named/default mappings and wildcard-formal access restrictions. These files
live in the parent workspace, outside this repository. SDK silence for passing
a table to a scalar parameter is a known static-reference limitation, not
backend typing evidence. Rejected ResultType recovery is never accepted schema.

Primary specification:
https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions
https://learn.microsoft.com/en-us/kusto/query/invoke-operator

`(*)` accepts any rowset schema but grants NO named columns inside the function.
Explicit schemas grant only their declared column names. Both carry the actual
rowset columns through identity/retaining operations. Scalar defaults are
literals, not captured variables or calculations. Invoke supplies its pipeline
input as the first concrete tabular argument.

## Representation

Add `BindingGraph *QueryBindingGraph` (`binding_graph`) to ParseResult and its
semantic counterpart to SemanticQuery. Only the outer result owns the graph;
its invocation body/argument results do not repeat it. Existing queries without
reachable binding evaluations need not publish an empty binding graph.
If a scalar predicate publishes EnvironmentID, retain its lexical owner graph
even with zero tabular invocations. Scalar-only results may omit this optional
identity and graph, retaining the existing bounded extraction behavior. Withholding query-parameter semantic output
must also clear graph references that would otherwise dangle.

QueryBindingGraph contains:

- `Complete bool`, `RootEnvironmentID string`.
- `Declarations []BindingDeclaration`: stable original-token declaration ID,
  decoded Name, Kind (`function`/`let`), Tabular, NameSpan, ExpressionSpan,
  BodySpan, exact authored Expression, EnvironmentID and ordered Formals.
- `Environments []BindingEnvironment`: ID, ParentID, Name, DeclarationID, and
  optional InvocationID/FormalOrdinal. These encode the existing immutable
  lexical scope chain. Static formals identify declaration plus ordinal;
  runtime formal clones additionally identify the owning invocation. Query
  parameters remain explicit unresolved external bindings.
- `Invocations []BindingInvocation`: ID, ParentID, DeclarationID,
  EnvironmentID, Kind (`function`/`let`), SourceSpan, BodySpan, ordered Arguments,
  Body `*ParseResult`, Complete and Diagnostics.
- `Diagnostics []DataflowDiagnostic` where needed.

BindingFormal contains Name, Ordinal, Kind (`scalar`/`tabular`), Type,
Columns `[]BindingColumn{Name, Type}`, AnySchema and exact authored Default.
InvocationArgument contains Ordinal, Name, Kind, Origin
(`explicit`/`default`/`implicit`), optional SourceSpan, exact Expression,
EnvironmentID, optional Value `*Operand`, optional Input `*ScopeReference`,
and optional Query `*ParseResult` for a tabular expression evaluation.

All published IDs are parse-request-local. A nested call's identity includes
its owning invocation and lexical call occurrence, even if its authored span
is equal to that of a sibling invocation's body call. Declaration identity is
not name identity. Environments and invocation actuals must not mutate the
declaration template.

## Scope and path extensions

Extend FieldScope with Target `*ScopeReference`, InvocationID, optional
FormalOrdinal and ParameterFields `[]BindingColumn`. New modes:

- `reference`: carries the referenced rowset, such as a function or let result.
- `parameter`: carries Target's rowset but limits reads made in its owning
  function's active access ancestry to ParameterFields. InvocationID identifies
  that formal-owning function invocation. Empty fields for `(*)` do not mean
  open access.

The parameter read view is distinct from its carried rowset. A let-alias or
join child inside a function does not escape its formal access restriction.
Read lookup carries the origin's active function ancestry across graph links.
Lookup from an outside caller excludes the returned callee from that ancestry
and follows its actual rowset without the callee's read restriction. Returning
an inner function to an outer function exits the inner restriction but retains
the outer restriction. An identity function therefore carries extra actual
columns; a body project still creates its ordinary closed output scope.

Frame ParentID denotes the evaluation-owner/caller, not necessarily JSON
containment. A function body enters its new function access ancestry; a let
body retains caller access ancestry. An argument query evaluates in the
caller's ancestry, excluding its pending callee. Do not infer access from equal
local IDs or ParseResult pointer equality.
The calling result path is a separate session identity: argument queries and
join children can share a caller while owning independent sources and filters.
Handled source occurrences use both that result path and original token ID.

Add InvocationID to DataflowStage for `invoke`. Its first input remains the
local pipeline input; its output is a reference to the body output. A source
call needs a reference input scope, not a fabricated authored pipe stage.

FieldBindingRef keeps ScopeID as the local read scope. Add BindingQueryPath
only when BindingID belongs to another query graph. Existing unqualified IDs
retain their meaning. Clone and budget every new pointer/slice/string.

QueryPath keeps existing relative `joins/N` compatibility. New absolute paths
start with `/`, with `/` denoting the outer result. They follow actual JSON
ownership: `/binding_graph/invocations/N/body`,
`/binding_graph/invocations/N/arguments/M/query`, and `/joins/N`, including
nested joins. References may target any existing scope; call-output and
argument-query links specifically target their selected output scope.

## Extraction and binding

Use one request session containing the shared declaration analysis, original
authored text/rune-byte mapping, live graph registry, immutable scope-to-public
environment registry, active declaration stack and invocation list.

Extend kqlExtractionSource with a typed binding context. Propagate it through
joins, body and actual extraction. Keep current result-relative mapping,
original authored byte base, original declaration token identity and graph
path separate. Build standalone body mappings from exact original spans;
do not prepend synthetic declarations or substitute parameter names/values.
For compact CLIENT_PARAMETER bodies `{X}`, map the original interior `X` bytes
explicitly. Reuse scalarInvocationLocals and capturedScalarSubqueryScope.

Extract only the final selected body expression; its local declarations are
already represented by the shared analysis and environment chain. A reachable
tabular let RHS similarly gets an occurrence-owned evaluation frame. Alias and
capture lookup uses declaration-time environments, rebased to the current
invocation clones. Register runtime formals to their actual invocation
arguments, including captured outer formals.

Bind written actuals with the existing named/positional binder. Prepend the
implicit pipeline input for invoke, then fill absent scalar formals from
literal defaults. Missing required, duplicate/unknown named, unresolved kind,
or recursive ownership must not acquire guessed edges. Explicit tabular
actuals are independent child queries in their authored caller environment;
implicit actuals reference the caller's existing pre-invoke scope.

Preserve complete authored scalar predicates containing lexical bindings as
ScalarPredicate leaves in their frame, with its EnvironmentID resolving the
lexical context. Populate existing let-name guards from that immutable
environment so scalar formals are never misreported as row-field Conditions.
This includes left-hand lexical operands. Do not repurpose Operand.Binding,
which denotes existing literal-inlining provenance. A general expression
evaluator or new lexical operand syntax is not required for this graph.

Publish source/predicate ownership from the typed binding result. A function
must not lose its unsupported diagnostic merely because another occurrence
with the same name was handled. Track handled/unhandled occurrences, not only
name sets. Existing scalar toscalar dependencies stay unsupported unless their
ownership is represented; preserve their diagnostics. Reuse the current source
inventory producer with selected declaration metadata, rather than a second
source scanner or unqualified name substitution. Exact inventories remain
bounded authored references, not runtime/catalog resolution.

Root Boolean completeness remains separate from graph completeness. Scoped
filters live in body/argument results. If one root Boolean formula cannot
represent the whole selected composition, withhold Expression and retain
ExpressionIncomplete, local Conditions and ExpressionFragments, with an accurate
scoped-ownership warning. Apply the existing publication rule after invocation
completeness is known; a root predicate subset must not become the authoritative
Expression. Do not retain duplicate
unowned legacy candidates once their predicates have an authoritative frame.

## Validation and failures

Finalize only after the outer binding session is assembled. Index every
contained result, including joins, invocation bodies and argument queries.
Reject reused mutable ParseResult pointers, duplicate/missing IDs, invalid
environments/formal ownership, illegal query paths, wrong call/argument output
links and parent/capture ownership cycles. References must resolve to the
intended owner, not to an equal local ID in a sibling graph.

Preserve current local stage/read-scope, binding, aggregation and predicate
checks. Validate one qualified-scope DAG across local parent edges, stage
inputs and reference/parameter targets. Structural corruption is extraction
failure; unsupported user input is an ordinary explicit diagnostic. Child
incompleteness propagates through imported outputs. Budget/cancellation failure
discards partial authoritative output under the existing outer recovery path.

## Required verification

Use independently authored expected ownership/lineage, not parser round trips
or acceptance alone. Cover identity versus closed project; declared versus
carried columns; wildcard no named access; explicit/named/default/implicit
actuals; repeated calls with distinct actuals; nested captures; scalar formal
on either side retained as scoped scalar; quoted identities; reachable local
lets; missing/duplicate/unresolved/recursive controls; shared budgets and
cancellation. Assert all eight public/context/declaration/semantic APIs and
their JSON preservation at representative boundaries.

Add adversarial constructed-graph controls for cross-frame ID confusion,
target cycles, broken environments/argument ownership, illegal paths and
mutation isolation. Preserve existing independent tests; update obsolete
unsupported-result expectations to the implemented ownership contract, never
weaken literal/source/Boolean assertions to make the suite pass.

One frozen root review, then one final root suite and configured pinned lint.
Reuse existing hosted reference/generator/security workflows. No new mutation
target or repeated finite-domain fuzz/corpus run. Add representative new valid
inputs to the existing robustness seed inventory. No backend execution claim.

## Predicate-owned tabular candidates

A scalar `has_any` leaf can own a tabular input link to a canonical invocation.
The link records operand and selected-column ordinals and a required resolution.
`lexical` requires a proven absent row column. `schema_dependent` carries an
unknown column alternative in the scalar input scope and marks the invocation
as conditional; it does not assert catalog binding. Captured scalar bindings
with unresolved row-column precedence make the invocation incomplete and retain
explicit diagnostics. Declaration-local results remain independent and may
report their own lexical-composition limitation.

A complete symbolic `arg_max(column, *) by column` result records its wildcard
input scope and `schema_unknown`; its output scope preserves proven group
bindings but does not enumerate wildcard columns. An explicit downstream distinct
can close its output around a known group binding.

Predicate invocation construction authenticates each occurrence using its authored source span, stage and query owner. The public validator does not retain scalar occurrence spans and therefore cannot distinguish forged reuse between identical scalar text at the same stage. A schema-unknown reference target can also remain explicitly unresolved; no lexical binding is inferred in that case.
