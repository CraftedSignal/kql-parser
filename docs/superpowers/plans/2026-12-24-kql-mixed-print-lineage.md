# Plan: mixed unnamed and named KQL print lineage

1. Add a public-API regression for the exact Microsoft mixed example followed by positive equality predicates on both output columns; assert ordered generated bindings, exact RHS source, source-stage ownership, and downstream binding identities. Add controls for multiple unnamed and duplicate names remaining opaque.
2. Run the focused test and confirm it fails because the mixed source is currently unsupported.
3. Permit only the evidenced shape in constructor source analysis, retaining existing atomic behavior for unsupported forms.
4. Update README’s bounded guarantee and the corresponding parser-contract evidence digest.
5. Run the full KQL Go suite and repository-configured contract checks; record actual commands and outputs.
6. Freeze for independent review, resolve findings, push and merge only after required gates pass.
