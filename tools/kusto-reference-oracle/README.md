# Kusto reference syntax oracle

The Go tests run the checked-in synthetic cases in `testdata/kusto_reference_syntax.json` without network access. The fixture also supports matrices that combine names with query templates; both the Go test and the oracle expand every combination. To verify the expected syntax validity against Microsoft's pinned language service after editing or adding cases:

```sh
npm ci --prefix tools/kusto-reference-oracle
npm run check --prefix tools/kusto-reference-oracle
```

The syntax oracle checks syntax validity. The source-binding oracle also analyzes curated synthetic queries with a declared test schema, checks the exact actual bound `NameReference` node (position, decoded name, and symbol), and validates expected diagnostics. Speculative lookup is insufficient: it can return a partition-local alias at an out-of-scope use that reports KS204. Go tests run the same binding fixtures against both public source inventories.

All source-binding fixtures run through the public Go APIs, including the nine fork/facet implicit-input examples formerly limited to authored scope checks. These cover branch-leading and later `as`, sibling visibility, exported aliases, and use before declaration. The nine promoted cases check all eight extraction/analysis APIs, including declaration-enabled variants, expected physical-source inventories, and matching conservative graphs. Other public cases check expected physical-source inventories, while the pinned Microsoft binder checks the referenced symbol and expected diagnostics. The fixture checks selected binding roles; it does not establish parity for arbitrary schemas or all semantics.

Update the package lock and fixture versions together when intentionally upgrading the reference. Review any changed verdicts instead of copying them automatically.
