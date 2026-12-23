# KQL `make-series` `replace_string` Group Lineage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Preserve bounded source ownership for `Alias=replace_string(Column, StringLiteral, StringLiteral)` in `make-series by`.

**Architecture:** Extend the existing make-series group-expression scanner and lexical builtin guard. Reuse the current public and typed JSON lineage views, preserving authored text and direct input-scope dependency without evaluating the call.

**Tech Stack:** Go, KQL ANTLR lexer, public parser APIs, typed JSON lineage views.

**Spec:** `docs/superpowers/specs/2026-12-23-kql-make-series-replace-string-group-lineage.md`

## Global Constraints

- Exact lowercase raw call with exactly three arguments: identifier, string literal, string literal.
- Preserve metric families already admitted for `tolower`/`toupper`; do not expand metric support.
- Keep lexical shadow rejection and incomplete outcomes for all excluded shapes.
- Truth projection remains positive equality with grouped AND/OR only.
- No value, type, row, null/missing, or backend claims.

## Review Focus

- Exact authored call and alias survive all public views.
- Only `G` is recorded as a direct group dependency in the actual input scope.
- Malformed arity, nested/computed first arguments, and nonliteral lookup/rewrite remain incomplete.
- A shadowed `replace_string` callee remains incomplete.
- A supported non-count metric retains the same group lineage behavior.

### Task 1: Add one bounded scalar-call group shape

**Files:** `make_series_group.go`, `make_series_lineage.go`, `make_series_scalar_call_group_lineage_test.go`.

- [x] Add independent public and typed-JSON positive cases for `replace_string(G, "_", "x")`, exact bindings, actual input scope, `G` dependency, and grouped positive equality predicates.
- [x] Add a supported non-count metric case and fail-closed controls for malformed arity, nested/computed arguments, nonliteral replacement arguments, and lexical shadowing.
- [x] Run the targeted test first and confirm it fails because this call form is not admitted; the focused regression then passes after implementation.
- [x] Extend the exact-call owner and builtin-shadow guard only for this signature.
- [x] Run focused lineage tests, the full non-race KQL Go suite, all 116 contract evidence hash checks, and configured lint. The local full race suite timed out after ten minutes in the unrelated `TestReachableScalarTabularSubqueriesMakeDataflowIncomplete`; hosted CI remains required.
- [ ] Push the reviewed branch and merge only after review and required hosted CI pass.
