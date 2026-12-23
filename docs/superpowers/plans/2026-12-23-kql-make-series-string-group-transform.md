# KQL make-series String Group Transform Implementation Plan

> **For agentic workers:** Follow the project's parser maintenance workflow. Implement the contract test first and observe it fail before changing production code.

**Goal:** Retain bounded source lineage for an explicitly aliased `tolower(Column)` or `toupper(Column)` expression in `make-series by`.

**Architecture:** Extend the existing make-series group-expression source owner with exactly two one-argument builtin calls. Keep the authored group expression intact and bind only its direct upstream row-column dependency. Do not evaluate either function or infer runtime value, type, null/missing, or backend behavior.

**Tech Stack:** Go, KQL parser public APIs, existing make-series lineage planner and contract checker.

**Spec:** [Kusto make-series operator](https://learn.microsoft.com/en-us/kusto/query/make-series-operator) allows arbitrary grouping expressions; [Kusto tolower()](https://learn.microsoft.com/en-us/kusto/query/tolower-function) and [Kusto toupper()](https://learn.microsoft.com/en-us/kusto/query/toupper-function) define the unary scalar forms.

## Global Constraints

- Keep the candidate to explicit aliases and one direct identifier argument for the exact lowercase builtin names `tolower` and `toupper`.
- Allow the transforms with every metric form already admitted by the make-series lineage planner; preserve the separately reviewed `count()`-only `strcat` arm and lexical-shadow rejection.
- Truth projection remains positive equality with grouped AND/OR only.
- Do not add evaluation, value, type, null/missing, backend, negation, inequality, or general-call claims.

## Review Focus

- A zero-argument, multi-argument, or nested-call form must remain incomplete and opaque.
- A same-named lexical scalar must prevent builtin lineage certification.
- A scalar input must remain outside the bounded lineage arm; a supported non-count metric must retain the transform group's source ownership.
- Both public API views must retain the authored transform and its direct field dependency.

### Task 1: Add bounded string transform group lineage

**Files:** `make_series_group.go`, `make_series_lineage.go`, `make_series_lineage_test.go`.

- [ ] Add independent public-path expected cases for `tolower(G)` and `toupper(G)` under explicit aliases with `count()` and a supported non-count metric; verify authored expressions, direct `G` source ownership, positive equality leaves, and grouped AND.
- [ ] Add negative controls for malformed arity, lexical shadow, and scalar input; verify syntactic acceptance where applicable but no complete make-series lineage.
- [ ] Run the targeted test and confirm expected failures before production edits.
- [ ] Extend the existing bounded-call owner and builtin-shadow guard only for the two exact unary forms, without coupling them to the metric choice.
- [ ] Run focused regression, full Go suite, configured contract/evidence check, and lint before freezing for review.
- [ ] Commit the reviewed implementation and contract-evidence refresh.
