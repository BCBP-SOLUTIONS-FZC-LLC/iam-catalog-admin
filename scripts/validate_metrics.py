#!/usr/bin/env python3
"""
validate_metrics.py — CI gate for the Enterprise Platform Observability Standard.

Parses internal/adapter/outbound/metrics/metrics.go and validates every
Prometheus metric registration against the naming, suffix, namespace, and
label-governance rules defined in the standard.

Exit codes:
  0  all rules pass
  1  one or more violations found

Rules enforced:
  1. Namespace must be one of:
       iam_catalog_admin_*  (Tier 3 — approved for this service)
       iam_*                (Tier 2 — requires domain registry approval; validated
                            to exist in APPROVED_TIER2 before use)
       platform_*           (Tier 1 — requires governance approval; validated
                            to exist in APPROVED_TIER1 before use)
  2. Counter metrics (gincommon.NewCounterVec / gincommon.NewCounter) MUST end
     with _total.
  3. Histogram metrics (gincommon.NewHistogramVec / gincommon.NewSharedHistogramVec)
     MUST end with _seconds.
  4. Gauge names SHOULD describe the measured quantity (informational warning only).
  5. High-cardinality labels (user_id, tenant_id, email, request_id, event_id,
     session_id) MUST NOT appear as variable labels ([]string{...}) on any metric.
  6. The pre-standard catalog_admin_* names were removed (no compatibility
     period: never deployed) and MUST NOT be registered again.
  7. Collectors MUST be built with platform-gincommon's constructors
     (identity injected, rules enforced at startup); any prometheus.New* call
     is rejected.
  8. Shared metrics (platform_* and iam_*) MUST NOT encode a service name in
     their metric name. Differentiation MUST be achieved through labels.
  9. Variable label names on Tier 3 metrics MUST come from the approved label
     vocabulary for this service.

Usage:
  python3 scripts/validate_metrics.py
  python3 scripts/validate_metrics.py internal/adapter/outbound/metrics/metrics.go
"""

import re
import sys
from pathlib import Path

METRICS_FILE = Path(__file__).parent.parent / "internal" / "adapter" / "outbound" / "metrics" / "metrics.go"

# Namespaces approved for this service without external registry approval.
APPROVED_TIER3_PREFIX = "iam_catalog_admin_"
REMOVED_PREFIX = "catalog_admin_"  # pre-standard twins, removed

# ── Tier 2: IAM domain-shared metrics (ratified in the IAM Domain Registry) ─
#
# This service emits ZERO Tier 2 metrics (it is a leaf service with no
# cross-domain calls). The registry is populated here to prevent accidental
# local re-creation of these names under a different namespace, and to give
# the standard's "shared metric differentiation MUST be done through labels"
# rule a concrete reference.
#
# Source: docs/observability/metric-registry.md §Tier 2 and the IAM HLD §12.
# A new iam_* metric requires a registry PR to platform-gincommon and a
# corresponding entry here before this script will accept it.
APPROVED_TIER2 = {
    # Auth and identity events (iam-org-membership, iam-event-consumer)
    "iam_auth_events_total",
    # Tenant resolution outcomes (iam-org-membership, iam-authz-enrichment)
    "iam_tenant_resolution_total",
    # Identity sync operations (iam-event-consumer → iam-org-membership)
    "iam_identity_sync_total",
    # Keycloak realm lifecycle operations (iam-realm-provisioner)
    "iam_realm_operations_total",
    # RLS policy violations detected at the DB layer (iam-org-membership)
    "iam_rls_violations_total",
    # Failed session-revoke attempts on privilege reduction (iam-org-membership)
    "iam_auth_session_revoke_failed_total",
    # Lifecycle events skipped due to dedup or state mismatch (iam-event-consumer)
    "iam_lifecycle_event_skipped_total",
    # End-to-end propagation lag for lifecycle events (iam-event-consumer)
    "iam_lifecycle_event_lag_seconds",
}

# ── Tier 1: platform-shared metrics (ratified in the Platform Registry) ──────
#
# Every platform_* metric this service either builds or references in alerts/
# dashboards must have a corresponding entry here and in the platform registry.
# A new platform_* metric requires observability governance approval and a
# registry PR to platform-gincommon before this script will accept it.
#
# This service builds exactly one Tier 1 metric:
#   platform_dependency_request_seconds — client-observed wall time of an
#   outbound call (SNS publish, Glue codec, AL-5 delivery), shared across
#   iam-org-membership, iam-catalog-admin and other IAM services. Registry-
#   approved; owned by platform-events/platform-audit.
APPROVED_TIER1 = {
    "platform_dependency_request_seconds",
}

# Service names that must NOT appear in shared (platform_* or iam_*) metric
# names. Rule 8: "Never encode a service name into platform-shared or domain-
# shared metrics. Shared metric differentiation MUST be done through labels."
# (Tier 3 metrics are exempt — the service name IS the prefix there.)
_PROHIBITED_SERVICE_TOKENS_IN_SHARED = {
    "catalog_admin",
    "event_consumer",
    "org_membership",
    "realm_provisioner",
    "group_mapping",
    "authz_enrichment",
    "user_profile",
    "audit_log",
    "tender_acl",
    "delegation",
    "token_service",
}

# High-cardinality labels prohibited on ALL metrics.
HIGH_CARDINALITY_LABELS = {
    "user_id", "tenant_id", "email", "request_id",
    "event_id", "session_id",
}

# ── Approved variable label vocabulary for Tier 3 (iam_catalog_admin_*) ──────
#
# Labels are part of the observability contract. Any new label must be added
# here and to docs/observability/README.md before the script will accept it.
# Labels without approved values (open-ended, like `route`) are listed with
# an empty set; labels with bounded values are listed with their allowed set
# so the script can optionally warn on unknown values in future iterations.
#
# Inherited from the platform registry (approved for Tier 1 too):
#   dependency, operation, outcome  (platform_dependency_request_seconds)
# Service-specific:
#   key      ∈ {cat:departments, cat:plans}      (cache metrics)
#   table    ∈ {departments, plans, roles, plan_trial_profiles} (writes, conflicts)
#   op       ∈ {insert, update}                  (writes_total)
#   route    — Gin route template, unbounded but low-cardinality in practice
#   status   — HTTP status code string, unbounded but finite
APPROVED_TIER3_LABELS = {
    # Cache metrics
    "key",
    # Write / conflict metrics
    "table",
    "op",
    # HTTP request metrics
    "route",
    "status",
    # Shared with Tier 1 (dependency call tracking)
    "dependency",
    "operation",
    "outcome",
}

# Patterns to extract metric registrations from Go source. Collectors are
# built with platform-gincommon's constructors, e.g.:
#   gincommon.NewCounterVec(reg, "iam_catalog_admin_x_total", "help", "label", ...)
#   gincommon.NewHistogramVec(reg, "..._seconds", "help", []float64{...}, "label")
#   gincommon.NewSharedHistogramVec(reg, "platform_dependency_request_seconds")
# NewSharedHistogramVec adopts an already-registered collector from the
# shared registry; it uses only the metric name (no help/labels args), so a
# separate pattern handles it.
_REGISTRATION_RE = re.compile(
    r'gincommon\.New(Counter|CounterVec|Gauge|GaugeVec|HistogramVec|SharedHistogramVec)'
    r'\(\s*\w+\s*,\s*"([^"]+)"(.*?)\)\)',
    re.DOTALL,
)
# Direct client_golang construction bypasses gincommon's identity injection
# and construction-time checks (iam-org-membership's check-metric-naming.sh
# rule), so it is rejected outright.
_RAW_PROMETHEUS_RE = re.compile(
    r'prometheus\.New(Counter|CounterVec|Gauge|GaugeVec|Histogram|HistogramVec|Summary|SummaryVec)\s*\('
)


def parse_registrations(source: str) -> list[dict]:
    """Return list of {kind, name, help, labels} dicts.

    SharedHistogramVec has no help text or labels (it adopts an existing
    collector); those fields are empty strings / empty lists for it.
    """
    results = []
    for m in _REGISTRATION_RE.finditer(source):
        kind = m.group(1)
        name = m.group(2)
        rest = m.group(3)
        # Extract quoted strings after the metric name as labels (skip the
        # help text — it is the first quoted string in `rest` for non-shared
        # constructors; SharedHistogramVec has no rest beyond the name).
        all_quoted = re.findall(r'"([^"]+)"', rest)
        if kind == "SharedHistogramVec":
            help_text = ""
            labels: list[str] = []
        else:
            # First quoted string in rest is the help text; remainder are labels.
            help_text = all_quoted[0] if all_quoted else ""
            labels = all_quoted[1:]
        results.append({
            "kind": kind,
            "name": name,
            "help": help_text,
            "labels": labels,
        })
    return results


def validate(registrations: list[dict]) -> tuple[list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []

    for reg in registrations:
        kind = reg["kind"]
        name = reg["name"]
        labels = reg["labels"]

        # ── Rule 1: namespace ───────────────────────────────────────────────
        is_tier3 = name.startswith(APPROVED_TIER3_PREFIX)
        is_removed = name.startswith(REMOVED_PREFIX) and not is_tier3
        is_tier2 = name.startswith("iam_") and not is_tier3
        is_tier1 = name.startswith("platform_")

        if not (is_tier3 or is_removed or is_tier2 or is_tier1):
            errors.append(
                f"[NAMESPACE] '{name}': does not match any approved namespace. "
                f"Expected iam_catalog_admin_* (Tier 3), iam_* (Tier 2, registry approval "
                f"required), or platform_* (Tier 1, governance approval required)."
            )

        if is_tier2 and name not in APPROVED_TIER2:
            errors.append(
                f"[NAMESPACE] '{name}': iam_* metrics require domain registry approval. "
                f"Add to APPROVED_TIER2 in this script after ratification, or rename to "
                f"iam_catalog_admin_* (Tier 3)."
            )

        if is_tier1 and name not in APPROVED_TIER1:
            errors.append(
                f"[NAMESPACE] '{name}': platform_* metrics require governance approval. "
                f"Add to APPROVED_TIER1 in this script after ratification, or rename to "
                f"iam_catalog_admin_* (Tier 3)."
            )

        # ── Rule 2: counter suffix ──────────────────────────────────────────
        if "Counter" in kind and not name.endswith("_total"):
            errors.append(
                f"[SUFFIX] '{name}': counter metrics MUST end with _total."
            )

        # ── Rule 3: histogram suffix ────────────────────────────────────────
        if "Histogram" in kind and not name.endswith("_seconds"):
            errors.append(
                f"[SUFFIX] '{name}': histogram metrics MUST end with _seconds."
            )

        # ── Rule 4: gauge naming (informational) ────────────────────────────
        if "Gauge" in kind:
            warnings.append(
                f"[GAUGE] '{name}': verify the name clearly describes the measured quantity."
            )

        # ── Rule 5: high-cardinality labels ────────────────────────────────
        for label in labels:
            if label in HIGH_CARDINALITY_LABELS:
                errors.append(
                    f"[CARDINALITY] '{name}': high-cardinality label '{label}' is prohibited. "
                    f"Prohibited: {sorted(HIGH_CARDINALITY_LABELS)}."
                )

        # ── Rule 6: removed pre-standard names must not come back ───────────
        if is_removed:
            errors.append(
                f"[REMOVED] '{name}': the pre-standard catalog_admin_* names were removed; "
                f"use iam_{name}."
            )

        # ── Rule 8: shared metrics must not encode a service name ───────────
        # "Never encode a service name into platform-shared or domain-shared
        # metrics. Shared metric differentiation MUST be done through labels."
        # (Standard §NAMING RULES, rules 1 and 2)
        # Tier 3 is exempt — the service name IS the prefix by design.
        if (is_tier1 or is_tier2) and not is_tier3:
            for token in _PROHIBITED_SERVICE_TOKENS_IN_SHARED:
                # Match whole-word token with underscore delimiters.
                if re.search(rf'(^|_){re.escape(token)}(_|$)', name):
                    errors.append(
                        f"[ENCODING] '{name}': shared (Tier 1/2) metrics must not encode "
                        f"a service name ('{token}'). Differentiate via labels instead. "
                        f"If this is intentionally service-specific, rename to "
                        f"iam_catalog_admin_* (Tier 3)."
                    )

        # ── Rule 9: label vocabulary compliance (Tier 3 only) ──────────────
        # "Labels are considered part of the API contract. Services MUST NOT
        # introduce custom labels on shared metrics unless approved by the
        # relevant metric registry." (Standard §LABEL GOVERNANCE)
        # For Tier 3, this service owns the vocabulary; validate against
        # APPROVED_TIER3_LABELS so accidental typos or high-cardinality label
        # names are caught before they reach production scrapes.
        if is_tier3:
            for label in labels:
                if label not in APPROVED_TIER3_LABELS and label not in HIGH_CARDINALITY_LABELS:
                    errors.append(
                        f"[LABEL_VOCAB] '{name}': label '{label}' is not in the approved "
                        f"Tier 3 label vocabulary: {sorted(APPROVED_TIER3_LABELS)}. "
                        f"Add it to APPROVED_TIER3_LABELS in this script after review, "
                        f"and document it in docs/observability/README.md."
                    )

    return errors, warnings


def main(argv: list[str]) -> int:
    path = Path(argv[1]) if len(argv) > 1 else METRICS_FILE
    if not path.exists():
        print(f"ERROR: file not found: {path}", file=sys.stderr)
        return 1

    source = path.read_text()
    registrations = parse_registrations(source)

    if not registrations:
        print(f"WARNING: no metric registrations found in {path} — check regex", file=sys.stderr)
        return 1

    errors, warnings = validate(registrations)

    # Rule 7: no raw prometheus.New* constructors.
    for m in _RAW_PROMETHEUS_RE.finditer(source):
        line = source.count("\n", 0, m.start()) + 1
        errors.append(
            f"[CONSTRUCTOR] {path.name}:{line}: prometheus.New{m.group(1)} — build collectors "
            f"with gincommon.NewCounterVec / NewCounter / NewGaugeVec / NewGauge / "
            f"NewHistogramVec / NewSharedHistogramVec, which inject the identity and enforce "
            f"the standard at startup."
        )

    for w in warnings:
        print(f"WARN  {w}")
    for e in errors:
        print(f"ERROR {e}", file=sys.stderr)

    total = len(registrations)
    print(f"\nValidated {total} metric registration(s) in {path.name}.")

    if errors:
        print(f"{len(errors)} violation(s) found. See errors above.", file=sys.stderr)
        return 1

    print(f"All {total} metrics comply with the Enterprise Platform Observability Standard.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
