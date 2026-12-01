# Kusto reference syntax oracle

The Go tests run the checked-in synthetic cases in `testdata/kusto_reference_syntax.json` without network access. The fixture also supports matrices that combine names with query templates; both the Go test and the oracle expand every combination. To verify the expected syntax validity against Microsoft's pinned language service after editing or adding cases:

```sh
npm ci --prefix tools/kusto-reference-oracle
npm run check --prefix tools/kusto-reference-oracle
```

The syntax oracle checks syntax validity. The source-binding oracle also analyzes curated synthetic queries with a declared test schema, checks the exact actual bound `NameReference` node (position, decoded name, and symbol), and validates expected diagnostics. Speculative lookup is insufficient: it can return a partition-local alias at an out-of-scope use that reports KS204. Go tests run the same binding fixtures against both public source inventories.

Explicit `binding_only` cases instead compare the authored scope classifier with the reference. These cover official-valid fork/facet implicit-input bodies that the existing public parser still rejects, so they do not claim public syntax parity. For example, `T | fork (as U | project X) (project X) | union U` and `T | facet by X with (as U | project X) | union U` have no Microsoft diagnostics but currently produce parser recovery errors; fork/facet membership bodies can also report `membership source preservation failed: unbound private identity`. Those normalization limitations require a separate syntax change. The fixture checks selected binding roles; it does not establish parity for arbitrary schemas or all semantics.

Update the package lock and fixture versions together when intentionally upgrading the reference. Review any changed verdicts instead of copying them automatically.
