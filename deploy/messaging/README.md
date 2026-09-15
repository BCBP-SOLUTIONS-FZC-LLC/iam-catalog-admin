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
| `port.EventNotifier` interface | ✅ Done (internal/core/port/event_notifier.go) |
| `NoopEventNotifier` (default) | ✅ Done (internal/adapter/outbound/events/noop_notifier.go) |
| Wired in `main.go` (noop mode) | ✅ Done — set SNS_TOPIC_ARN to activate real publishing |
| `DepartmentService` emits event | ✅ Done — after every CAT-1 and CAT-2 write |
| `iam-org-membership` consumer | ✅ Done — `catalog_consumer.go` ready and waiting |
| **SNS topic + SQS queues** | ❌ Infra team must provision (see `sns_infrastructure.tf.example`) |
| **SNSEventNotifier** (real impl) | ⏳ Add once SNS_TOPIC_ARN is provisioned |

## What Infra Team Must Do

Apply `sns_infrastructure.tf.example` to provision:
1. `iam-catalog-events` SNS topic
2. `catalog-orgm-q` SQS queue + subscription → org_membership
3. `catalog-groupmap-q` SQS queue + subscription → group_mapping (future)

After provisioning, set `SNS_TOPIC_ARN` in this service's Helm values and
swap `NoopEventNotifier` for the `SNSEventNotifier` in `cmd/main.go`.
