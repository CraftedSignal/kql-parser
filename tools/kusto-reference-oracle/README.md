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
