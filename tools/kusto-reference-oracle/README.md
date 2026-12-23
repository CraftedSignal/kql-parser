# Kusto reference syntax oracle

The Go tests run the checked-in synthetic cases in `testdata/kusto_reference_syntax.json` without network access. The fixture also supports matrices that combine names with query templates; both the Go test and the oracle expand every combination. To verify the expected syntax validity against Microsoft's pinned language service after editing or adding cases:

```sh
npm ci --prefix tools/kusto-reference-oracle
npm run check --prefix tools/kusto-reference-oracle
```

The selector regression matrices are captured from the same pinned
`@kusto/language-service-next` 12.4.1 package. After `npm ci`, regenerate them
with `node tools/kusto-reference-oracle/check-top-selectors.cjs`,
`node tools/kusto-reference-oracle/check-udf-selectors.cjs`,
`node tools/kusto-reference-oracle/check-selector-adversarial.cjs`, and
`node tools/kusto-reference-oracle/check-selector-adversarial-nested.cjs`. These write the
checked-in `testdata/kql_{top,udf}_selector_oracle.json` fixtures used by the Go
parity test. The top-level matrix crosses ten expression bases with thirty
selector interiors; the UDF matrix applies the same cases inside a declared
tabular function body and invokes it. The two adversarial fixtures cover 78
lexical edge cases and 144 nested/lexical cases across the same three
expression bases.

The syntax oracle checks syntax validity. The source-binding oracle also analyzes curated synthetic queries with a declared test schema, checks the exact actual bound `NameReference` node (position, decoded name, and symbol), and validates expected diagnostics. Speculative lookup is insufficient: it can return a partition-local alias at an out-of-scope use that reports KS204. Go tests run the same binding fixtures against both public source inventories.

All source-binding fixtures run through the public Go APIs, including the nine fork/facet implicit-input examples formerly limited to authored scope checks. These cover branch-leading and later `as`, sibling visibility, exported aliases, and use before declaration. The nine promoted cases check all eight extraction/analysis APIs, including declaration-enabled variants, expected physical-source inventories, and matching conservative graphs. Other public cases check expected physical-source inventories, while the pinned Microsoft binder checks the referenced symbol and expected diagnostics. The fixture checks selected binding roles; it does not establish parity for arbitrary schemas or all semantics.

Update the package lock and fixture versions together when intentionally upgrading the reference. Review any changed verdicts instead of copying them automatically.

`check-join-conditions.cjs` runs the pinned binder against
`testdata/kusto_reference_join_conditions.json` with an explicit synthetic schema.
It checks syntax separately from exact semantic diagnostic codes: OR, inequality,
and reversed `$left`/`$right` operands can parse while failing join binding.
The Go tests use the same positive fixtures for all eight extraction/semantic APIs
and require unsupported controls to retain diagnostics without certifying keys.

The join fixture's `keys` flag identifies supported structural key roles,
independently of schema-dependent binding diagnostics. For example, `(X and Y)`
has common-column key roles and binds with Boolean X/Y, while the paired string
schema reports KS106. Go preserves those roles without validating operand types.
The Boolean/string pairs prevent treating a type error as unsupported syntax.

Quoted join-key controls cover common names, qualified pairs, grouping, Unicode,
escaped/compound string names, and trivia. The nested query control is shared with
Go ownership tests. Native grammar tests also bypass normalization; public API
checks require decoded names and scoped source/predicate preservation.

`check-mv-apply-scopes.cjs` checks complete synthetic queries against the pinned
Microsoft binder, including typed, indexed, empty-index, zipped, computed and
nested expansion headers. Go runs those same queries through all eight APIs,
asserting local predicate counts and absence of root provenance. More detailed
Go tests verify operand structure, local ownership, byte spans and conservative
unsupported-body behavior. These checks do not claim result equivalence or
model the expanded rowset as root dataflow.

`check-partition-ownership.cjs` checks 17 complete queries and exact diagnostic
codes: 15 Microsoft-valid queries and two labeled block-comment parser-extension
controls rejected by the reference. These include identical partition stages
in union inputs and the outer pipeline, pipe whitespace, leading/trailing line
comments, and fake operators/delimiters in quoted text or comments. Go asserts
exact selected-root stage IDs and source/body byte spans across all eight APIs,
including repeated roots, Unicode/comments, local operand fidelity and
unsupported/nested-scope negative controls. An independent authored leading `let` now retains its local scope. The named
source schemas are synthetic; the check does not claim resolved partition
output lineage.

`check-partition-lets.cjs` checks 45 complete lexical-context queries against
Microsoft 12.4.1: 33 valid controls, one duplicate-declaration control with
KS201 and 11 malformed-header/expression controls with exact diagnostics. Exact `NameReference` probes demonstrate Variable versus Column binding
for a scalar reference and a same-name column collision. Go runs the same cases
through all eight APIs, retaining ordered context and exact body/prefix bytes.
Independent bodies with a reference-verified single-literal declaration context
extract local predicates. Possible lexical dependencies, unsupported declaration
syntax/context and nested/tabular shapes retain only explicit incomplete metadata.
Lexer-authenticated declaration boundaries cover form feeds, interleaved prefix
statements, multiline strings and function-local lets; literals/comments cannot
become name references.
These checks do not claim schema-aware let resolution or evaluate functions.

`check-scalar-subquery-scopes.cjs` is part of the mandatory `npm run check`
chain. It checks the 31 curated nested-scope cases and the 72 generated cases in
`testdata/kusto_scalar_scope_matrix.json` against Microsoft 12.4.1. The generated
matrix crosses eight lexical scope families with nesting depths 1–3 and three
spellings (compact, line comments with Unicode/fake dependencies, and quoted
names with verbatim strings). It has 36 hidden-dependency cases and 36 complete
controls, including scalar/formal shadowing, captured scalar/tabular aliases,
forwarded formals and unused functions. Expectations are reasoned in the
small test-only generator; they are never recorded from Go output. The checker
rejects stale/empty matrices and mismatched reference versions. Sixteen shared
bare-return regressions also cover global/local aliases, own/captured formals,
valid nested shadowing, unknown physical inputs and repeated distinct actuals.
Ten further shared function-call cases cover the minimal bracketed call and
nested captures under ASCII, builtin-lookalike, keyword, space, dot, Unicode,
and escaped declaration/reference spellings. The pinned SDK checks their syntax
and binding acceptance. Independently authored Go expectations require exactly
physical source `T` across all eight APIs, excluding unused/shadowed `U`, with
no predicate incompleteness or syntax/recovery errors. Supported tabular calls
also retain invocation-owned body dataflow. Acceptance and source inventory do
not establish backend execution semantics.
A separate Go-only control preserves a physical name before a later declaration;
reference binding for that unknown source would need a server catalog.

The same mandatory checker runs `check-invocation-contract.cjs` against the
14 independently authored cases in `testdata/kusto_invocation_contract.json`.
These check exact diagnostic codes, accepted carried-column schemas, actual to
formal mapping for implicit `invoke` inputs and written positional/named
arguments, and keyword/quoted formal declaration identity. Alias and nested-call
controls distinguish restricted formal access inside a function from carried
columns visible after return. Rejected queries never supply an expected schema:
their SDK `ResultType` may contain recovery metadata. One explicitly labeled
mapping-only case records that the SDK maps a written table expression to a
scalar formal without diagnosing the type; it makes no backend validity claim.
Go invocation tests independently assert graph ownership, field lineage and
completeness rather than deriving expectations from SDK output.

```sh
npm run generate:scalar-scopes --prefix tools/kusto-reference-oracle
node tools/kusto-reference-oracle/generate-scalar-scope-matrix.cjs --check
GOWORK=off go test . -run '^(TestKQLGeneratedScalarScopeConformance|FuzzKQLScalarScopeConformance)$' -count=1
GOWORK=off go test . -run '^$' -fuzz '^FuzzKQLScalarScopeConformance$' -fuzztime=5s -parallel=2
```

The Go deterministic test checks all eight extraction/analysis API variants,
exact physical-source inventories, hidden-dependency diagnostics/completeness,
and the preserved scalar/literal AND predicate (including decoded Unicode
field/value and exact `Operand.Source`). The semantic fuzz target selects one
case among the 88 shared generated/regression queries per input and varies literal bytes and comment prefixes; each mutation does
two public API parses. Inputs are 2–64 bytes, prefixes contain at most three
comments, and queries are capped at 4096 UTF-8 bytes. `GOWORK=off` permits these
commands from isolated worktrees under an enclosing Go workspace. These are
bounded supported-query contracts, not query execution or arbitrary KQL parity.

`check-constructor-contract.cjs` runs 17 independently authored controls from
`testdata/kusto_constructor_contract.json` against Microsoft 12.4.1 and is part
of the mandatory `npm run check` chain. It checks exact syntax and semantic
diagnostic codes separately, and ordered `name:type` output schemas only for
diagnostic-free queries. Controls cover datatable declaration order, multiple
and empty rows, trailing commas, quoted Unicode names, explicit print names,
numeric/datetime range columns, projection and let/invoke composition. Duplicate
datatable declarations (KS171), incomplete rows (KS173), and accepted unnamed
print schemas (`print_0:long` and ordered `print_0` through `print_3`) mark
evidence boundaries; they do not expand Go's supported
constructor shapes. These are static Microsoft syntax/binding and schema-shape
checks, not execution, cardinality, coercion or row-value equality evidence.
Go constructor tests author their own lineage/ownership expectations rather than
deriving them from these SDK schemas. Run this bounded checker alone during
constructor development with `node tools/kusto-reference-oracle/check-constructor-contract.cjs`.
