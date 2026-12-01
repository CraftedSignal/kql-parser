# Kusto reference syntax oracle

The Go tests run the checked-in synthetic cases in `testdata/kusto_reference_syntax.json` without network access. The fixture also supports matrices that combine names with query templates; both the Go test and the oracle expand every combination. To verify the expected syntax validity against Microsoft's pinned language service after editing or adding cases:

```sh
npm ci --prefix tools/kusto-reference-oracle
npm run check --prefix tools/kusto-reference-oracle
```

This invokes the reference parser locally. It checks syntax validity only; it does not resolve schemas or compare extracted semantics. Update the package lock and fixture version together when intentionally upgrading the reference. Review any changed verdicts instead of copying them automatically.
