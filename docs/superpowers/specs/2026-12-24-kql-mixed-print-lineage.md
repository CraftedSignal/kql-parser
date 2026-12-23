# Mixed unnamed and named KQL print lineage

**Intent.** Preserve output ownership for Microsoft’s documented `print` form with one unnamed scalar followed by one explicitly named scalar.

**Evidence.** Microsoft’s `print` syntax permits `[ColumnName =] ScalarExpression [, ...]` and its example `print 0 + 1 + 2 + 3 + 4 + 5, x = "Wow!"` returns columns `print_0` and `x`. The current parser makes any unnamed argument in a multi-argument print opaque.

**Scope.** Publish a mixed `print` constructor only when it has exactly two arguments, the first is unnamed, and the second has an explicit supported unique name. Preserve each authored scalar RHS and generated column order. Keep multiple unnamed arguments, unsupported positions, duplicate names, and other constructor shapes opaque. This records output lineage only; it does not evaluate expressions, infer types, or claim backend equivalence.

**Verification.** A public-path test must fail before implementation, then check the documented expression and downstream equality ownership through every public API. Controls keep multiple-unnamed and duplicate-name forms opaque. Update README and the evidence hash, run the KQL suite and configured contract checks, then freeze for independent review and hosted CI.
