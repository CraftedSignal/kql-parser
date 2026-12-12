# Invocation dataflow implementation plan

1. Root grounds the design in current source, primary specification and bounded
   pinned SDK controls; records the previous turn as verified progress.
2. One worker owns additive public binding types, semantic conversion and global
   structural validation. Another owns the binding session, source/body/actual
   extraction and graph-builder integration. Both use the same spec and coordinate
   only explicit interfaces; no overlapping function ownership.
3. Implement independent ownership/lineage and corruption controls with focused
   RED evidence. Run the full root suite at the first compiling integration
   checkpoint for this shared binding/result change; diagnose failures by their
   common boundary before expanding narrow tests. Preserve unsupported/unknown
   contracts and all request bounds. Keep expensive oracle/fuzz runs separate.
4. Freeze the complete integrated candidate for root review. Resolve findings
   before one final root test suite and configured pinned lint. Update changed
   portable evidence hashes and docs truthfully.
5. One owner commits, pushes, opens a focused PR, waits for all intended hosted
   checks including CodeQL, manually squash merges exact head and verifies the
   fetched main tree. The full six-parser maturation goal remains active.
