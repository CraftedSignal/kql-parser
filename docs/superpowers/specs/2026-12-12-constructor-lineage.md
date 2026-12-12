# Constructor-owned source lineage

## Problem and contract

`datatable`, `print`, and `range` define columns inside a query. Currently all
three begin with an opaque dataflow scope. Normalization replaces datatable
with a placeholder before the main tree is built, discarding a statically
authored schema from downstream lineage. This is a shared representation gap,
not three independent predicate bugs.

Represent supported constructors as a source stage with no rowset inputs and
a closed output scope. Its ordered bindings have kind `generated`, no input
scope, and the exact declared output names. Datatable bindings additionally
retain the authored scalar type in optional `declared_type`; print bindings
retain their authored scalar RHS in `expression`. Range and datatable bindings
do not invent one per-column scalar expression from multiple generated rows.
The source stage retains the entire authenticated constructor in `source`,
uses command `datatable`, `print`, or `range`, effect `generate`, and pipe stage
`-1` to distinguish a source from authored pipeline operators.

Existing binding references, qualified ownership, closed-scope absence and
projection/invocation composition must work unchanged. A generated EventID
never establishes native physical event provenance. Generated bindings must
not acquire a guessed SourceField from their expressions. Nonconstructor IDs
and JSON remain unchanged; new optional fields omit empty values.

## Supported boundary

Support explicit datatable schemas, a named range column, and print where
every output has an explicit unique name. Preserve quoted/Unicode identities,
authored type spelling, comments and column order. Unnamed print output names,
duplicates, malformed or unauthenticated schemas and unresolved constructor
shapes remain opaque with explicit incomplete diagnostics. Unsupported shapes
must not publish partial authoritative source bindings.

This describes source columns and lineage, not type checking, row evaluation,
cardinality, coercion or backend catalog acceptance. Check datatable row shape
when it is determinable using the existing bounded authored splitter; never
claim per-row constant equality from a column declaration. Keep row values as
source provenance, not a synthetic AST or an evaluator.

## Structural approach

Use one owner-authenticated constructor analysis seam, consumed by source
classification and source-stage construction. Recover the exact source span
through existing normalization origins. Retain the existing preflight token
stream for bounded datatable schema parsing with the authentic grammar rule;
do not repeatedly lex constructors or pretend the normalized placeholder
contains schema. Print/range use their existing native contexts. Budget every
scan, allocation and copy; cancellation/limit failure follows outer atomic
recovery. Never silently certify a recovered grammar context.

Alternatives considered: keeping sources opaque leaves a documented static
gap; fabricating ordinary assignment bindings invents rowset input and can
produce false native lineage. Source-owned generated bindings preserve the
existing graph's binding identity while expressing the actual ownership.

## Validation and evidence

Strengthen the graph validator for this exact source-stage shape: generated
bindings are owned only by a generate constructor stage, with zero inputs,
empty read scope, closed matching output and ordered owned bindings. Ordinary
bindings retain all existing input checks. Reject mixed/fake source stages,
foreign owner confusion and cycles. Clone new metadata with budget accounting.

Independently authored Microsoft SDK schema controls cover datatable ordering,
multiple/empty rows, quoted/Unicode names, named print and range, and composition
through projection/let/invocation. Distinguish syntax/semantic SDK evidence from
Go lineage expectations. Go checks exact ownership, closed absence, source
fidelity, event-provenance exclusion, all eight public APIs and JSON at a
representative matrix. Add malformed, unsupported, corruption, budget and
cancellation controls. Update old opaque expectations only for newly supported
cases, retaining exact predicate and physical-source assertions.

At the first compiling integration checkpoint run the full root Go suite and
classify shared failures before expanding tests. Focused checks guide repairs.
Freeze for independent review, then final full suite/lint and exact-head hosted
reference/race/security gates. Reuse existing bounded fuzz targets and unchanged
evidence; do not add another resolver, corpus generator or mutation framework.

## Primary sources

- https://learn.microsoft.com/en-us/kusto/query/datatable-operator
- https://learn.microsoft.com/en-us/kusto/query/print-operator
- https://learn.microsoft.com/en-us/kusto/query/range-operator
