# Project rules

- Write everything in English.
- No comments in handwritten code or tests. Express invariants through names, types and tests. Keep rationale in docs. Delete commented-out code. Preserve tool directives and never edit generated files by hand.
- Prefer idiomatic Go and maintained libraries over custom implementations. Preserve service boundaries and wire compatibility.
- Test changed behavior. Run `just check` locally and `just pr <full-base-sha>` before submitting.
