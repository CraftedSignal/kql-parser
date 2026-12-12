# Constructor lineage implementation

1. Add independently authored source-schema controls against the existing
   pinned Microsoft SDK; share fixture data with Go checks, not implementation.
2. Write a failing exact source-owner regression. Implement the shared bounded
   constructor analysis, generated stage/bindings, cloning and strict validation.
3. Run the full root Go suite at the first compiling checkpoint. Classify and
   repair boundary failures; migrate only obsolete opaque-source expectations.
4. Add representative API/JSON, projection/invocation, missing-field, malformed,
   budget/cancellation and constructed-corruption controls. Update contract
   anchors and documentation to the implemented bounded contract.
5. Review the frozen diff independently, run final relevant checks, publish a PR,
   verify all intended exact-head gates, squash merge and compare fetched main
   tree with the approved candidate. Record evidence and remaining gaps.
