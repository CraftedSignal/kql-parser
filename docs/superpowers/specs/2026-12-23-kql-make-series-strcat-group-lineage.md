# KQL `make-series` `strcat` group lineage

## Authority and observed gap

Microsoft's `make-series` syntax defines an optional `by` item as `[Column =] GroupExpression` and describes arbitrary grouping expressions. The parser's merged bounded owner currently represents aliases, arithmetic expressions, and the explicit `bin()` call. A public query using `Bucket=strcat(G, "x")` currently makes the stage opaque and withholds completeness for a following positive equality on `Series`.

## Design

Add one explicit source-lineage shape: a raw, unshadowed `strcat` call with a direct field-name argument followed by a string-literal argument, used as an explicit `make-series by` alias when the metric is `count()`. Preserve the full authored expression for the output binding and the ordered direct field occurrence as a dependency of the actual input scope. The existing output and scope ownership stays under `makeSeriesOutputs` and `planMakeSeries`; a lexically shadowed `strcat` is not treated as a builtin. Other metric families remain excluded because existing source-lineage rules withhold completeness for conditional and statistical metrics.

The independent expectation for `T | make-series Series=count() on TS step 1h by Bucket=strcat(G, "x") | where Series == 1 and Bucket == "x"` is: one complete make-series projection with ordered bindings `Bucket=strcat(G, "x")`, `Series=count()`, and `TS=TS`; the group expression's input scope is the stage's actual input and its only row-field leaf is `G`; the downstream filter refers to `Series` and `Bucket` in the output scope and has an AND node with two equality leaves. These assertions establish authored source and structural ownership only.

## Exclusions

Do not evaluate `strcat`, group values, or any rows. Do not infer field types or null/missing behavior. Do not expand operator or truth guarantees beyond positive equality with grouped AND/OR. Automatic aliases, nested/function-valued arguments, other scalar calls, user-defined shadow resolution, backend execution, and complete arbitrary `GroupExpression` support remain outside this slice. Keep existing arithmetic and `bin()` controls intact.
