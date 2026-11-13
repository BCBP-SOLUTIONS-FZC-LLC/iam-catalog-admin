---
name: ci-preflight
description: Run the fast local quality gates (fmt-check, vet, arch-lint, schema-check, unit tests) before pushing
disable-model-invocation: true
---

Run the following gates in order, stopping and reporting on the first failure:

1. `make fmt-check` — formatting gate (mirrors CI's `validate-quality` step)
2. `make vet` — go vet
3. `make arch-lint` — layer boundary check (go-arch-lint vs .go-arch-lint.yml)
4. `make schema-check` — asyncapi/schema-gov drift gate
5. `make test-unit` — unit tests only (no Docker required, fast)

If all five pass, print: "Preflight clean — safe to push. Run `make test-ci` for the full coverage gate before a merge."

If any step fails, print the step name, its exit code, and the relevant output lines (last 30 lines max), then stop. Do not run subsequent steps after a failure.
