# Messaging Infrastructure — `iam-catalog-admin`

This directory contains the AWS messaging infrastructure definitions needed to
support the `DepartmentCatalogChanged` event (Gap-12 fix).

## Background

By default, department writes (CAT-1 create, CAT-2 rename/retire) take up to
**~10 minutes** to reach downstream consumers (org_membership, group_mapping)
through the two-layer TTL chain:
- `cat:departments` TTL: 60 s (this service's own Valkey cache)
- `om:departments` / `gm:departments` TTL: 600 s (consumer-side caches)

The `DepartmentCatalogChanged` event eliminates this delay — consumers clear
their local caches immediately on receipt.

## Architecture

```
iam-catalog-admin writes dept
        ↓
publishes DepartmentCatalogChanged → iam-catalog-events (SNS topic)
        ↓                                    ↓
catalog-orgm-q (SQS)          catalog-groupmap-q (SQS)   ← future
        ↓                                    ↓
iam-org-membership clears           iam-group-mapping clears
om:departments + stale               gm:departments + stale
```

## Status

| Component | Status |
|-----------|--------|
| `port.EventNotifier` interface | ✅ Done (`internal/core/port/event_notifier.go`) |
| `NoopEventNotifier` (default) | ✅ Done (`internal/adapter/outbound/events/noop_notifier.go`) |
| `SNSEventNotifier` (real impl) | ✅ Done (`internal/adapter/outbound/events/sns_notifier.go`) |
| Wired in `main.go` | ✅ Done — SNSEventNotifier when `CATALOG_SNS_TOPIC_ARN` set, else noop |
| `DepartmentService` emits event | ✅ Done — after every CAT-1 and CAT-2 write |
| `iam-org-membership` consumer | ✅ Done — `catalog_consumer.go` exists and ready |
| `iam-group-mapping` consumer | ✅ Done — `catalog_consumer.go` implemented (Sep-19) |
| **SNS topic + SQS queues (infra)** | ❌ Infra team must provision (apply `sns_infrastructure.tf.example`) |

## Local Development with Floci

`make docker-up` starts `floci/floci:2.1.0-compat` (port 4568 on the host) alongside Postgres and Valkey. `scripts/init-floci.sh` runs automatically as a Floci ready-hook and provisions the full topology:

| Resource | Type |
|----------|------|
| `iam-catalog-events` | SNS topic |
| `catalog-orgm-q` + `-dlq` | SQS queue pair |
| `catalog-groupmap-q` + `-dlq` | SQS queue pair |
| Two SNS→SQS subscriptions | `EventType=DepartmentCatalogChanged` filter |

To test event publishing locally, copy the SNS vars from `.env-example` into your `.env`:
```bash
CATALOG_SNS_TOPIC_ARN=arn:aws:sns:ap-south-1:000000000000:iam-catalog-events
AWS_REGION=ap-south-1
AWS_ACCESS_KEY_ID=test
AWS_SECRET_ACCESS_KEY=test
AWS_ENDPOINT_URL=http://localhost:4568
```

Then run `make run` and create/patch a department (CAT-1/CAT-2). Inspect messages:
```bash
aws --endpoint-url http://localhost:4568 --region ap-south-1 \
  sqs receive-message \
  --queue-url http://localhost:4568/000000000000/catalog-orgm-q
```

Browse the topology at http://localhost:4501 (Floci-UI).

## What Infra Team Must Do

Apply `sns_infrastructure.tf.example` to provision:
1. `iam-catalog-events` SNS topic
2. `catalog-orgm-q` SQS queue + subscription → org_membership
3. `catalog-groupmap-q` SQS queue + subscription → group_mapping

After provisioning, set `CATALOG_SNS_TOPIC_ARN` in this service's Helm values.
`main.go` already switches from `NoopEventNotifier` to `SNSEventNotifier` automatically when the var is set — no code change needed.
