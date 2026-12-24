# Messaging Infrastructure — `iam-catalog-admin`

This directory contains the AWS messaging infrastructure definitions for all
three catalog event types: `DepartmentCatalogChanged`, `PlanCatalogChanged`,
and `RoleCatalogChanged` (ADR-0009).

## Architecture

```
iam-catalog-admin write
        ↓
iam-catalog-events (SNS topic)
        ├── catalog-orgm-q           → iam-org-membership   (Dept + Plan + Role)
        ├── catalog-groupmap-q       → iam-group-mapping     (Dept only)
        ├── catalog-groupmap-roles-q → iam-group-mapping     (Role only)
        └── catalog-realm-q          → iam-realm-provisioner (Role only)
```

## Status

| Component | Status |
|-----------|--------|
| `port.EventNotifier` interface | ✅ Done |
| `NoopEventNotifier` (default) | ✅ Done |
| `SNSEventNotifier` + `ValidatingCodec(GlueCodec)` | ✅ Done |
| Wired in `main.go` | ✅ Done — SNSEventNotifier when `CATALOG_SNS_TOPIC_ARN` set, else noop |
| `DepartmentService` emits `DepartmentCatalogChanged` | ✅ Done — CAT-1/CAT-2 |
| `PlanService` emits `PlanCatalogChanged` | ✅ Done — CAT-5/CAT-5a |
| `RoleService` emits `RoleCatalogChanged` | ✅ Done — CAT-R1/CAT-R3 (ADR-0009) |
| `iam-org-membership` consumer | ✅ Done — handles all three event types on `catalog-orgm-q` |
| `iam-group-mapping` dept consumer | ✅ Done — `catalog-groupmap-q` |
| `iam-group-mapping` role consumer | ✅ Done — `catalog-groupmap-roles-q` (ADR-0009) |
| `iam-realm-provisioner` role consumer | ⬜ Pending — `catalog-realm-q` provisioned, consumer TBD |
| Glue framing + schema governance | ✅ Done — all three schemas in `iam-catalog-events` registry |
| **SNS topic + SQS queues + Glue registry (infra)** | ❌ Infra team must provision (apply `sns_infrastructure.tf.example`) |

## Local Development with Floci

`make docker-up` starts Floci (port 4568) alongside Postgres and Valkey. `scripts/init-floci.sh` provisions the full topology automatically:

| Resource | Type |
|----------|------|
| `iam-catalog-events` | SNS topic |
| `catalog-orgm-q` + `-dlq` | SQS queue pair — org-membership (all 3 event types) |
| `catalog-groupmap-q` + `-dlq` | SQS queue pair — group-mapping departments |
| `catalog-groupmap-roles-q` + `-dlq` | SQS queue pair — group-mapping roles (ADR-0009) |
| `catalog-realm-q` + `-dlq` | SQS queue pair — realm-provisioner roles (ADR-0009) |
| Four SNS→SQS subscriptions | Per-consumer `EventType` filter, raw message delivery |
| `iam-catalog-events` | Glue registry with all three schemas |

To test event publishing locally, copy the SNS vars from `.env-example` into your `.env`:
```bash
CATALOG_SNS_TOPIC_ARN=arn:aws:sns:ap-south-1:000000000000:iam-catalog-events
AWS_REGION=ap-south-1
AWS_ACCESS_KEY_ID=test
AWS_SECRET_ACCESS_KEY=test
AWS_ENDPOINT_URL=http://localhost:4568
GLUE_REGISTRY_NAME=iam-catalog-events
```

Then run `make run` and trigger a write (CAT-1/CAT-2/CAT-5/CAT-R1). Inspect messages:
```bash
aws --endpoint-url http://localhost:4568 --region ap-south-1 \
  sqs receive-message \
  --queue-url http://localhost:4568/000000000000/catalog-orgm-q
```
The body's `data` is base64 of the 18-byte Glue header plus the payload, and `dataschema` is the registered version UUID. Leave `GLUE_REGISTRY_NAME` unset to see plain JSON (dev only).

Browse the topology at http://localhost:4501 (Floci-UI).

## What Infra Team Must Do

Apply `sns_infrastructure.tf.example` to provision:
1. `iam-catalog-events` SNS topic
2. `catalog-orgm-q` + subscription → iam-org-membership (DepartmentCatalogChanged + PlanCatalogChanged + RoleCatalogChanged)
3. `catalog-groupmap-q` + subscription → iam-group-mapping (DepartmentCatalogChanged)
4. `catalog-groupmap-roles-q` + subscription → iam-group-mapping (RoleCatalogChanged)
5. `catalog-realm-q` + subscription → iam-realm-provisioner (RoleCatalogChanged)
6. `iam-catalog-events` Glue registry — `schema-registry.yml` registers all three schemas; run `make schema-verify` before deploy.
7. The two IRSA statements in section 6 (`sns:Publish`, `glue:GetSchemaByDefinition`) on the chart's `serviceAccount.annotations`.

After provisioning, set `CATALOG_SNS_TOPIC_ARN` and `GLUE_REGISTRY_NAME` in this service's Helm values. `main.go` switches from `NoopEventNotifier` to `SNSEventNotifier` automatically — no code change needed.
