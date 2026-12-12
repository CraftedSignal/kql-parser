# Parser engineering rules

- Consult `.github/parser-contract.json` before proposing coverage. Its bounded source anchors establish evidence provenance, not newly executed semantics or vendor execution.
- When `.codegraph/` exists at the repository root, use CodeGraph before grep/find or reading code to understand or locate it: prefer `codegraph_explore`, or `codegraph explore "<symbol names or question>"`. If the service is unavailable, use targeted known paths and text search; do not repeatedly retry a failed service without a state change. Skip CodeGraph when the index is absent.
- Preserve authoritative binding identity, operand kinds, provenance, ordered stages and completeness through every parser pass. Keep best-effort projections distinct from authoritative results.
- Distinguish semantic, shape, syntax and robustness evidence. Meaning tests need independently authored expected results; parser acceptance, round trips and representation equality alone do not prove execution equivalence.
- Exhaust finite domains deterministically; do not add mutation fuzzing to an already exhausted finite domain. Keep mutation for inputs with non-enumerated coverage.
- Give each task one scoped contract gap or minimized failure and one owner. Freeze the candidate for review, then run the relevant final suite once; change and revalidate only when findings justify it. Passing old tests alone does not justify another audit.
- Preserve native Go fuzz failures, raw logs, exact toolchain and replay command. Use shared report fingerprints to deduplicate repeated counterexamples; failures without verified reproducers remain explicit failures.
- Follow user instructions and available tool rules. Add no arbitrary permission gates or unrelated formatting changes.

- Review every Go module inventory change in `.github/parser-contract.json` and ensure CI validates each added module; the inventory checker establishes scope, not execution evidence.
