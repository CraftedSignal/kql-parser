# KQL unnamed print lineage design

**Intent.** Preserve output-column ownership for one documented KQL constructor form: a single unnamed scalar expression in `print`, such as retained query `print 1`, whose reference schema names the result `print_0`.

**Evidence.** Microsoft documents `print [ColumnName =] ScalarExpression [, ...]` and shows an unnamed scalar expression emitted as `print_0`. The pinned retained constructor fixture records `print 1` as a diagnostic-free query with `print_0:long`. The current Go source returns opaque when a `print` argument lacks `=`.

**Approaches.** Keep all unnamed print output opaque (safe but leaves this exact source-backed schema gap); infer ordinal names for arbitrary mixed and multiple unnamed arguments (broader than the independently established evidence); or support only a single unnamed scalar output and retain all other unnamed/mixed forms as opaque. The third approach is selected because it follows the source example without claiming an unverified naming algorithm.

**Scope.** For a `print` command containing exactly one unassigned scalar expression, publish a generated `print_0` output binding with the exact authored expression and ordinary constructor source ownership. Promote the retained `print 1` reference fixture from an evidence boundary into the supported SDK-shape test set. Preserve existing behavior for explicitly named unique outputs. Leave duplicate names and multi-argument forms containing unnamed outputs opaque. Do not evaluate values, infer types, or claim runtime/backend equivalence.

**Verification.** A public-path test must fail before implementation, then prove the generated stage/binding and downstream field ownership for `print 1 | where print_0 == 1`, while keeping a mixed unnamed/named multi-argument control opaque. Update the bounded README statement and pinned evidence hash. Run the KQL repository suite and contract validator, then independent review and hosted checks.
