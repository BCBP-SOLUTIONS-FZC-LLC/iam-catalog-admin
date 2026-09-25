# Deployment

A single Helm chart (`deploy/helm/`) is the deployment mechanism — no Kustomize, no raw
manifests, no per-environment values files (environment differences are `--set` flags at
install time, e.g. `image.tag`, namespace). Ported from `iam-user-profile`'s `deploy/`
(same chart skeleton, template set, and NetworkPolicy/HPA/PDB/ServiceMonitor conventions),
scaled to this service's actual shape per its LLD (§12/§13).

```bash
helm upgrade iam-catalog-admin ./deploy/helm --install --wait --timeout=5m \
  --namespace iam --set image.tag="$VERSION" \
  --set secretValues.DATABASE_URL="$DATABASE_URL" \
  --set secretValues.MIGRATION_DATABASE_URL="$MIGRATION_DATABASE_URL" \
  --set secretValues.VALKEY_URL="$VALKEY_URL"
```

Or point `existingSecret` at a pre-provisioned Secret (External Secrets Operator, etc.)
instead of passing `secretValues` — see `deploy/helm/templates/secret.yaml`'s header comment.

## What's here

| Piece | Notes |
|---|---|
| `helm/templates/deployment.yaml` | 2 replicas (LLD §13.1), hard pod anti-affinity, distroless nonroot, 45s termination grace (30s HTTP drain + buffer — no outbox to drain) |
| `helm/templates/hpa.yaml` | CPU (70%) + memory (75%) only — LLD §13.3's own scaling triggers name CPU/memory, not a custom RPS metric |
| `helm/templates/pdb.yaml` | `minAvailable: 1` — matches the 2-replica baseline |
| `helm/templates/networkpolicy.yaml` | Egress limited to DNS, Postgres/PgBouncer, Valkey, and (opt-in) OTel — this service makes no AWS SDK calls |
| `helm/templates/httproute.yaml` / `ingress.yaml` | Off by default (`ingress.enabled: false`). Enable for CAT-6/CAT-7 (`GET /api/v1/departments[/:id]`) if those need gateway routing for external/tenant callers — operator and `/internal/*` routes should stay mesh-only regardless (LLD §13.1) |
| `helm/templates/servicemonitor.yaml` / `prometheusrule.yaml` | `catalog_admin_*` alert groups (availability/errors/latency/writes) sized off this service's own LLD §11.1 SLOs, not copied thresholds — `catalog_admin_writes`'s optimistic-lock-conflict alert is the one LLD §11.5 alert that has an actual metric to fire on (`catalog_admin_optimistic_lock_conflicts_total{table}`) |
| `monitoring/app-alerts.yml` | Static mirror of `prometheusrule.yaml` for manual `--rule-files` Prometheus deployment (kept in sync by hand, same as `docs/architecture/`'s precedent for this service's size) |
| `monitoring/schema-registry-alerts.yml` | Alerts on the `glue_schema_registry_*` metrics `schema-registry.yml` emits for the `iam-catalog-events` registry (breaking change blocked, orphans, registration spike, version churn), same as the sibling producers |

## What's deliberately not here (present in `iam-user-profile`'s `deploy/`)

| Dropped | Why |
|---|---|
| `helm/templates/signature-erasure-cronjob.yaml` + `signatureErasure` values | GDPR reconciler pattern — this service has no async batch job (LLD §7) |
| `deploy/iam/` (IRSA policy.json/README/Terraform example) | The only AWS calls are SNS Publish and one startup Glue `GetSchemaByDefinition`, made only once `CATALOG_SNS_TOPIC_ARN` is set. The two IRSA statements live in `messaging/sns_infrastructure.tf.example` beside the topic and registry they scope (no S3/SQS, and still no third-party credential to rotate) |
| `monitoring/prometheus-adapter-rule.yaml` | Only needed for the HPA's RPS custom metric, which this chart doesn't use |
| `catalog_admin_outbox` / `catalog_admin_compliance` alert groups | No outbox, no RLS, no GDPR surface — neither `departments` nor `plans` carries a `tenant_id` (LLD §10) |

CI/CD (`helm upgrade --atomic` + the coverage/arch-lint/Swagger gates + release pipeline)
is handled by `.github/workflows/` (`ci.yml`, `validate-test.yml`, `release.yml`) — a
separate concern from this directory; see `.github/` for the actual gates.
