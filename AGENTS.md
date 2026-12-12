# Parser engineering rules

- Consult `.github/parser-contract.json` before proposing coverage. Its bounded source anchors establish evidence provenance, not newly executed semantics or vendor execution.
- When `.codegraph/` exists at the repository root, use CodeGraph before grep/find or reading code to understand or locate it: prefer `codegraph_explore`, or `codegraph explore "<symbol names or question>"`. If the service is unavailable, use targeted known paths and text search; do not repeatedly retry a failed service without a state change. Skip CodeGraph when the index is absent.
- Preserve authoritative binding identity, operand kinds, provenance, ordered stages and completeness through every parser pass. Keep best-effort projections distinct from authoritative results.
- Distinguish semantic, shape, syntax and robustness evidence. Meaning tests need independently authored expected results; parser acceptance, round trips and representation equality alone do not prove execution equivalence.
- Exhaust finite domains deterministically; do not add mutation fuzzing to an already exhausted finite domain. Keep mutation for inputs with non-enumerated coverage.
- Give each task one scoped contract gap or minimized failure and one owner. For changes to binding, normalization, shared walkers or public result ownership, run the full root Go suite at the first compiling integration checkpoint, before expanding narrow regression tests. Group failures by their shared boundary and repair those causes; do not rewrite expectations merely to make the suite pass. Use focused tests between edits, then freeze for review and the final relevant suite. Repeat broad checks only after changes, failures or unresolved findings justify them. Passing old tests alone does not justify another audit.
- Keep expensive oracle, corpus and mutation runs separate from cheap integration checks. Reuse unchanged reference evidence, and run final expensive gates against the reviewed candidate rather than repeating them during every local correction.
- Preserve native Go fuzz failures, raw logs, exact toolchain and replay command. Use shared report fingerprints to deduplicate repeated counterexamples; failures without verified reproducers remain explicit failures.
- Follow user instructions and available tool rules. Add no arbitrary permission gates or unrelated formatting changes.

- Review every Go module inventory change in `.github/parser-contract.json` and ensure CI validates each added module; the inventory checker establishes scope, not execution evidence.
