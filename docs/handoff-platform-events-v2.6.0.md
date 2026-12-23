# Hand-off: platform-events v2.6.0 — Release Needed (No Code Change)

| Field | Value |
|---|---|
| **To** | Platform Library Team (platform-events release owners) |
| **From** | IAM / Catalog Admin team |
| **Date** | 2026-12-21 |
| **Priority** | 🟡 Medium — blocked upgrade, no production incident |
| **Action needed** | Cut `platform-events v2.6.0` from current `main` — NO code change required |

---

## Summary

The fix for `platform_dependency_request_seconds` help string alignment is
**already committed** in `platform-events` main branch. It just was not
included in the v2.5.0 release. We need a new release `v2.6.0` to unblock
`iam-catalog-admin` from upgrading `platform-audit` to its latest version.

---

## The Problem

`platform_dependency_request_seconds` is a **shared Tier-1 metric** that both
`platform-events` and `platform-audit` register on the same Prometheus registry.
Prometheus requires both to use the **exact same help string**. If they differ,
the second registration is **silently disabled**.

### Timeline of what happened

```
platform-events v2.5.0 released      ← SHORT help string (no OpenBao)
      │
      │  (AFTER the release)
      │
commit 797b114 merged into main       ← fix(metrics): sync help string
commit e0dc2c3 merged into main       ← docs: update CHANGELOG for fix
      │
      │  (not yet released)
      │
platform-audit v0.1.3 released        ← LONG help string (with OpenBao)
```

Result: `platform-events v2.5.0` (released) and `platform-audit v0.1.3`
(released) **disagree** on the help string → metric disabled in services
using both.

### Current state

| | Released version | Help string |
|---|---|---|
| `platform-events` | v2.5.0 | SHORT (no OpenBao) ❌ behind |
| `platform-events` | **main branch** | LONG (with OpenBao) ✅ already fixed |
| `platform-audit` | v0.1.3 | LONG (with OpenBao) ✅ correct |

---

## Action Required

**Release `platform-events v2.6.0` from current `main`.** No code changes
needed — the fix is already in:

```
commit 797b114
  fix(metrics): sync platform_dependency_request_seconds help string
  with platform-gincommon v2.10.2

commit e0dc2c3
  docs: update CHANGELOG, LLD and observability-config for help string fix
```

---

## Impact of Not Releasing

Services running `platform-events v2.5.0` + `platform-audit v0.1.3` together
have `platform_dependency_request_seconds` **silently disabled** for the
platform-audit side (AL-5 delivery timings not recorded). Currently known
affected services:

| Service | Status |
|---|---|
| `iam-group-mapping` | Running both — metric disabled silently (logs WARN at startup) |
| `iam-catalog-admin` | Blocked at `platform-audit v0.1.2` to avoid the conflict |

---

## How to Verify the Fix

After `v2.6.0` is released, the consumer service runs:

```bash
go get github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2@v2.6.0
go get github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit@v0.1.3
go mod tidy
go test ./internal/adapter/outbound/metrics/... -run TestStandard -v

# Expected:
# --- PASS: TestStandard_ProductionRegistrationOrder (0.00s)
# PASS
```

---

## Final State After Fix

| Library | Version |
|---|---|
| `platform-gincommon/v2` | v2.12.0 ✅ |
| `platform-events/v2` | **v2.6.0** ✅ |
| `platform-audit` | **v0.1.3** ✅ |
| `platform-pgcommon/v2` | v2.2.1 ✅ |

All four platform libraries at their latest versions with zero metric conflicts.

---

*Raised by: Sharmila Dayalan — sharmila.dayalan@bcbpsolutions.com*
*Service: `github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`*
