# Parser conformance implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development. Keep briefs and evidence concise.

**Goal:** Replace recurring manual discovery with generated semantic checks and scheduled mutation across six parsers.

**Architecture:** Extend KQL's existing fixture/oracle contract. Add independent scheduled workflows; keep language-specific semantics local.

**Tech stack:** Go fuzzing, Node, pinned Microsoft Kusto language service, GitHub Actions.

**Spec:** ../specs/2026-12-12-parser-conformance-design.md

## Global constraints

No production changes without a reproducer. Preserve existing PR/release gates.
Bound generated inputs, mutation workers, execution time, and artifact size.
Use each repository's current Go version and pinned actions. Isolate worktrees.

## Review focus

- A no-op or dropped predicate must not make a semantic check pass.
- Shadowing and unused functions must exercise both dependency outcomes.
- Comments and Unicode must not change authored literal/identifier semantics.
- Fuzz commands must perform mutation, select exactly one existing target, and
  retain failures even when a command exits nonzero.
- Empty matrices, skipped checks and stale reference versions must fail clearly.

## Task 1: KQL generated scope conformance

Owner: KQL worker; worktree `kql-scope-conformance-20261212`.
Own test-only scope generator/fixture files, scalar-scope checker, package.json,
and the reference README. Reuse existing fixture consumers where possible.

Generated-case evidence authorized one production correction: bare function
returns were reclassified as physical tables after lexical binding had already
classified them. Carry that existing declaration identity/classification through
`tabular_udf.go`, `source_wrappers.go`, `datasource_patterns.go` and the internal
context in `extractor.go`. Resolve bound tabular returns with the existing
invocation resolver; preserve unknown physical names and source ordering. Add
captured scalar, global/local tabular alias, captured/own formal, declaration
order and repeated-actual controls before the correction.

- [x] Inspect existing scope fixtures and consumers; record the exact chosen matrix.
- [x] Build deterministic cases with independently authored expected sources and
      completeness. Reuse shared query fixtures in Node and Go.
- [x] Add regression checks for matrix identity/bounds and both dependency outcomes.
- [x] Add a bounded semantic fuzz target; prove sensitivity with a temporary
      incorrect expectation, then restore it.
- [x] Add the scalar-scope checker to `npm run check` and document local commands.
- [x] Run focused tests, the root Go suite, the pinned oracle and a mutation smoke.
- [x] Report any actual parser defect separately, with minimized input.

## Task 2: Scheduled fuzzing

Owner: workflow worker; separate `*-scheduled-fuzz-20261212` worktrees.
Own only a new fuzz workflow and concise fuzz instructions in each repository.

- [x] Discover every root fuzz target and current pinned toolchain/action versions.
- [x] Add nightly/manual jobs selecting one target per matrix entry, each using
      `-run=^$ -fuzz=^Target$ -fuzztime=60s -parallel=2` and an explicit timeout.
- [x] Retain failing inputs and useful cache corpus with bounded artifact retention;
      use unique target artifact names and avoid empty/false-success commands.
- [x] Validate YAML and target discovery; run each target for a short local smoke.
- [x] Record existing failures without deleting seeds or weakening assertions.

## Integration

- [ ] One independent review of the complete change set; resolve material findings.
- [ ] Commit and submit focused PRs with actual verification evidence.
- [ ] Merge verified changes under the user's standing authorization, preserving
      required checks. Keep the overall maturity goal active.
