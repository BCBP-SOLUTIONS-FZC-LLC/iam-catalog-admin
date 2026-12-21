# Hand-off: platform-audit v0.1.4 — Help String Alignment Required

| Field | Value |
|---|---|
| **To** | Platform Library Team (platform-audit owners) |
| **From** | IAM / Catalog Admin team |
| **Date** | 2026-12-21 |
| **Priority** | 🟡 Medium — blocked upgrade, no production incident |
| **Blocking** | `iam-catalog-admin` upgrading to `platform-audit v0.1.3` |

---

## Summary

`platform-audit v0.1.3` changed the help text of the shared Tier-1 metric
`platform_dependency_request_seconds` without a matching update to
`platform-events v2.5.0`. This breaks services that use **both** libraries
together — the second registration fails silently and the metric is disabled.

We need `platform-audit v0.1.4` to restore the help string to match
`platform-events v2.5.0`.

---

## The Problem

`platform_dependency_request_seconds` is a **shared Tier-1 metric** that both
`platform-events` and `platform-audit` register on the same Prometheus registry.
Prometheus requires that all registrations of the same metric name use an
**identical help string**. If they differ, the second registration is rejected
and the metric is marked as **disabled** (silently — no panic, no error returned
to the caller, just a warning in `InitMetrics`).

### What changed in v0.1.3

`platform-audit v0.1.3` added new dependency types to the help string:

```
# BEFORE (v0.1.2 — matches platform-events v2.5.0)
"Client-observed wall time of one call to an external dependency — SNS
(publish, publish_batch), SQS (receive_message, delete_message,
change_message_visibility, send_message, get_queue_attributes, get_queue_url)
or the configured schema-registry codec (encode, decode) — by outcome.
The _count series counts calls. receive_message is a long poll: its duration
includes up to WaitTimeSeconds (default 20 s) of waiting on an empty queue,
so exclude it from latency views (it stays meaningful for error rates)."

# AFTER (v0.1.3 — does NOT match platform-events v2.5.0)
"Client-observed wall time of one call to an external dependency — SNS
(publish, publish_batch), SQS (receive_message, ...), the configured
schema-registry codec (encode, decode), or a platform-sealing dependency —
OpenBao (login, sign, keys, chain), a timestamp authority (stamp, anchor)
or the revocation augmenter (extend) — by outcome. ..."
```

`platform-events v2.5.0` still uses the **v0.1.2 wording** (without OpenBao /
timestamp / revocation). So when both libraries are present in the same service:

```
Registration order:
  1. platform-events v2.5.0  → registers with SHORT wording  ✅ succeeds
  2. platform-audit  v0.1.3  → tries LONG wording (OpenBao)  ❌ REJECTED
                                → metric disabled silently
```

### Test that catches this

`iam-catalog-admin` has `TestStandard_ProductionRegistrationOrder` which
asserts:
```go
assert.Empty(t, auWarnings, "no platform-audit metric may be disabled")
```

This test **fails** when `platform-audit v0.1.3` is used alongside
`platform-events v2.5.0`. We confirmed this by running:

```bash
go get github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit@v0.1.3
go test ./internal/adapter/outbound/metrics/... -run TestStandard

# Output:
# platform-audit: platform_dependency_request_seconds not registered
# (metric disabled): a previously registered descriptor with the same
# fully-qualified name ... has different ... help string
# FAIL
```

---

## Impact

| Service | Impact |
|---|---|
| `iam-catalog-admin` | Cannot upgrade to `platform-audit v0.1.3` — blocked at v0.1.2 |
| `iam-group-mapping` | Running v0.1.3 + v2.5.0 — **audit dependency metric silently disabled** (warnings logged at startup, not tested) |
| Other services on v0.1.2 + v2.4.0 | Not affected — older versions agree on help string |

**No production incident.** The main platform-audit metrics (`platform_audit_deliveries_total`, `platform_audit_pending_entries`, runner liveness, etc.) are **not affected** — they register and work correctly. Only `platform_dependency_request_seconds` (AL-5 delivery timing) is disabled in affected services.

---

## Requested Fix

**Release `platform-audit v0.1.4`** with the help string of
`platform_dependency_request_seconds` restored to match `platform-events v2.5.0`:

```go
// In platform-audit's InitMetrics (wherever it registers this metric):
// Use this exact help string — same as platform-events v2.5.0:
"Client-observed wall time of one call to an external dependency — SNS " +
"(publish, publish_batch), SQS (receive_message, delete_message, " +
"change_message_visibility, send_message, get_queue_attributes, get_queue_url) " +
"or the configured schema-registry codec (encode, decode) — by outcome. " +
"The _count series counts calls. receive_message is a long poll: its duration " +
"includes up to WaitTimeSeconds (default 20 s) of waiting on an empty queue, " +
"so exclude it from latency views (it stays meaningful for error rates)."
```

> **OR** — if the OpenBao/timestamp/revocation wording is intentional for
> v0.1.3+, then release `platform-events v2.6.0` with the **same LONG wording**
> so both libraries agree. Either approach works, as long as both use the
> **exact same string**.

---

## Coordination Rule Going Forward

`platform_dependency_request_seconds` is owned by **platform-events** (it
registers first). **Any change to its help string must be coordinated** across
all three libraries in a single release:

```
platform-gincommon  →  NewSharedHistogramVec uses this string
platform-events     →  registers it (source of truth)
platform-audit      →  adopts it via AlreadyRegisteredError
```

If the help string changes in one, all three must be updated and released
together. We recommend adding a cross-library integration test that runs all
three `InitMetrics` calls in sequence and asserts no warnings — identical to
`TestStandard_ProductionRegistrationOrder` in `iam-catalog-admin`.

---

## How to Verify the Fix

After the fix is released, the consumer service runs:

```bash
go get github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit@v0.1.4
go mod tidy
go test ./internal/adapter/outbound/metrics/... -run TestStandard -v

# Expected output:
# --- PASS: TestStandard_ProductionRegistrationOrder (0.00s)
# PASS
```

---

## Compatible Version Matrix (for reference)

| platform-gincommon | platform-events | platform-audit | Compatible? |
|---|---|---|---|
| v2.9.0 | v2.4.0 | v0.1.2 | ✅ All agree |
| v2.12.0 | v2.5.0 | v0.1.2 | ✅ All agree ← **current iam-catalog-admin** |
| v2.12.0 | v2.5.0 | v0.1.3 | ❌ audit help string differs |
| v2.12.0 | v2.5.0 | **v0.1.4** | ✅ Expected — pending this fix |

---

*Raised by: Sharmila Dayalan — sharmila.dayalan@bcbpsolutions.com*
*Service: `github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`*
