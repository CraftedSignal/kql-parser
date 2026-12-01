# Kusto reference syntax oracle

The Go tests run the checked-in synthetic cases in `testdata/kusto_reference_syntax.json` without network access. The fixture also supports matrices that combine names with query templates; both the Go test and the oracle expand every combination. To verify the expected syntax validity against Microsoft's pinned language service after editing or adding cases:

```sh
npm ci --prefix tools/kusto-reference-oracle
npm run check --prefix tools/kusto-reference-oracle
```

The syntax oracle checks syntax validity. The source-binding oracle also analyzes curated synthetic queries with a declared test schema, checks whether selected unqualified names resolve to alias variables, and validates expected diagnostics. Go tests run the same binding fixtures against both public source inventories. The fixture checks selected binding roles; it does not establish parity for arbitrary schemas or all semantics.

Update the package lock and fixture versions together when intentionally upgrading the reference. Review any changed verdicts instead of copying them automatically.
