# Architecture diagrams

Mermaid sources embedded as fenced code blocks in `../../ARCHITECTURE.md`. Kept here as
standalone `.mmd` files too so they can be rendered/edited independently (e.g. in the Mermaid Live
Editor) without pulling the whole markdown file apart — same convention as
`iam-org-membership/docs/architecture/`.

| File | Embedded in `ARCHITECTURE.md` section |
|---|---|
| `mermaid/layer-model.mmd` | "Layer model" |
| `mermaid/package-dependencies.mmd` | "Package dependency graph" |
| `mermaid/request-flow.mmd` | "Request flow" |
| `mermaid/write-flow.mmd` | "Write flow" (CAT-2, incl. the `FOR UPDATE` pre-image + audit enqueue) |
| `mermaid/audit-delivery.mmd` | "Audit delivery" (in-transaction enqueue + the `platform-audit` Runner loop) |
| `mermaid/cache-strategy.mmd` | "Cache strategy" |

To regenerate the embedded copies after editing a `.mmd` file, paste its contents into the
matching ```mermaid fenced block in `ARCHITECTURE.md` — the two must stay byte-identical, and there
is no automated sync script for a service this size (unlike `iam-org-membership`'s `docs-sync`
Makefile target). This service does publish one event, `DepartmentCatalogChanged`, but its
AsyncAPI-derived schema is kept in sync by `make extract-schemas` / CI's `schema-gov extract
--check`, not by a docs target.
