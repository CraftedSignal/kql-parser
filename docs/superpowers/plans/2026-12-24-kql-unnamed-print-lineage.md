# KQL unnamed print lineage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Publish the documented generated output name and ownership for a single unnamed scalar `print` argument.

**Architecture:** Extend the existing constructor source classifier by one bounded shape. The existing dataflow builder will continue to own stage and binding creation; unsupported multi-argument and duplicate-name forms remain opaque.

**Tech Stack:** Go, ANTLR-generated KQL parser, repository contract validator.

**Spec:** `docs/superpowers/specs/2026-12-24-kql-unnamed-print-lineage.md`

## Global Constraints

- Support only a single unassigned scalar expression as `print_0`.
- Preserve the exact authored expression and existing constructor source ownership.
- Do not infer scalar values or types or claim endpoint execution equivalence.
- Keep multi-argument forms containing unnamed outputs and duplicate names opaque.

## Review Focus

- Single unnamed expression: `print 1` publishes a closed generated scope containing `print_0`.
- Downstream reference: `print_0` resolves to the generated binding after the source stage.
- Mixed output shape: `print 1, x=2` stays opaque because the generated-name sequence is not in this evidence.
- Existing explicit outputs: named, unique `print z="one", a=1` remains supported and ordered.
- False value claims: the new lineage does not set an inferred declared type or claim physical source provenance.

---

### Task 1: Add a public lineage regression and verify RED

**Files:**
- Test: `constructor_lineage_test.go`

**Interfaces:**
- Consumes: `ExtractConditions` and its `QueryDataflow` projection.
- Produces: an expectation for one generated output and its downstream `FieldBinding`.

- [x] Add a test for `print 1 | where print_0 == 1` asserting the exact `print` stage source/effect, one ordered `print_0` generated binding, retained expression `1`, empty input scope, and downstream binding identity. Assert no declared type, no physical source field, and complete dataflow.
- [x] Keep/add a control that `print 1, x=2` stays opaque.
- [x] Run `GOWORK=off go test . -run '^TestUnnamedPrintPreservesSingleGeneratedOutput$' -count=1 -v` and confirm failure is specifically the missing generated scope.

### Task 2: Implement the bounded constructor shape

**Files:**
- Modify: `constructor_source.go`

**Interfaces:**
- Consumes: one `PrintArg` with an expression and no assignment.
- Produces: `kqlConstructorSource` with one `print_0` column whose expression is the authored source text.

- [x] For exactly one unassigned print argument, add `print_0` through the existing `add` helper. Keep assignment-required behavior for multi-argument unassigned shapes.
- [x] Run the focused regression and existing explicit-print constructor controls.
- [x] At this first compiling implementation checkpoint, run `GOWORK=off go test -count=1 -timeout=15m ./...` before expanding tests; repair shared boundary failures by cause.

### Task 3: Update the bounded documentation and evidence pin

**Files:**
- Modify: `README.md`
- Modify: `.github/parser-contract.json`

- [ ] State that single-expression unnamed print emits `print_0`; keep multi-argument unnamed, duplicate names, scalar type/value evaluation and endpoint execution outside the guarantee.
- [ ] Add the new test as evidence and refresh the changed source/document/test hashes.
- [ ] Run `python3 ../../parser-testkit/scripts/verify_contract.py --root .` (or the matching workspace validator path).

### Task 4: Freeze, review and verify

- [ ] Run the configured full KQL test and build commands once on the frozen candidate.
- [ ] Obtain an independent review against the spec and source fixture; fix only material findings and re-run affected gates.
- [ ] Commit, push, open the PR, wait for required hosted checks, and merge the reviewed head after all checks pass.
