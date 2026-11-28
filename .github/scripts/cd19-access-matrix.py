#!/usr/bin/env python3
"""Assert the CD-19 access matrix on a rendered Helm chart.

Reads the output of `helm template` (one values combination) and checks what
the Istio AuthorizationPolicy and the NetworkPolicy actually ALLOW, not just
that they render:

Istio AuthorizationPolicy (L7):
  - the Entitlements principal <trustDomain>/ns/commercial/sa/commercial-entitlements
    gets exactly GET /api/v1/internal/plans (CAT-I2 bulk) and
    GET /api/v1/internal/plans/* (CAT-I2a single) — nothing else;
  - every planReaders principal (workflow-app / workflow-definition-service)
    gets exactly the same two CAT-I2/CAT-I2a paths;
  - the namespace rule (existingCallerNamespaces) is exactly
    [iam, gateway, observability];
  - no other principal or namespace rule exists;
  - Billing (billing / commercial-billing) appears nowhere.

NetworkPolicy (L4):
  - the commercial namespace is admitted only together with pod label
    app.kubernetes.io/name=commercial-entitlements (the server) or
    app.kubernetes.io/name=commercial-entitlements-reconciler (the
    catalog-refresh CronJob's Job pods), and both are admitted;
  - workflow-app only together with the planReaders pod selector;
  - no namespace-only (or all-pods) peer for commercial, billing or bff, and
    Billing is not admitted at all (it is not a Catalog caller);
  - no API-port rule admits everything (missing `from`, ipBlock, or an
    all-namespaces selector without pod labels).

Whether each policy is expected to render depends on the environment (see
ENVIRONMENTS). An environment whose mesh is off says so explicitly; staging
and prod FAIL if the AuthorizationPolicy is missing.

Usage:
  helm template ... | cd19-access-matrix.py --env prod
  cd19-access-matrix.py --env staging rendered.yaml

Called by .github/scripts/cd19-access-matrix.sh (run from helm-check.sh).
"""
import argparse
import sys

import yaml

TRUST_DOMAIN = "cluster.local"
# Both the bulk (CAT-I2) and single-plan (CAT-I2a) paths are admitted.
CAT_I2_PATHS = ["/api/v1/internal/plans", "/api/v1/internal/plans/*"]
CAT_I2_TO = [{"operation": {"methods": ["GET"], "paths": CAT_I2_PATHS}}]

ENTITLEMENTS_PRINCIPAL = f"{TRUST_DOMAIN}/ns/commercial/sa/commercial-entitlements"
# planReaders (values.yaml): principal -> (namespace, expected pod labels).
PLAN_READERS = {
    f"{TRUST_DOMAIN}/ns/workflow-app/sa/workflow-definition-service": (
        "workflow-app",
        {"app.kubernetes.io/name": "workflow-definition-service"},
    ),
}
CAT_I2_ONLY_PRINCIPALS = {ENTITLEMENTS_PRINCIPAL, *PLAN_READERS}
EXISTING_CALLER_NAMESPACES = ["iam", "gateway", "observability"]

# Namespaces that must never be admitted namespace-wide at L4.
COMMERCIAL_NS = "commercial"
# Each admitted Entitlements pod-label set: the server and the catalog-refresh
# reconciler's Job pods (same ServiceAccount, so one Istio principal).
COMMERCIAL_POD_LABELS = [
    {"app.kubernetes.io/name": "commercial-entitlements"},
    {"app.kubernetes.io/name": "commercial-entitlements-reconciler"},
]
NO_NAMESPACE_ONLY = {"commercial", "billing", "bff"}
# Not a Catalog caller at all.
BILLING_NS = "billing"
BILLING_MARKERS = ("/ns/billing/", "commercial-billing")

# Per environment: (Istio AuthorizationPolicy required, commercial NetworkPolicy
# rule required). False = not required; it is still asserted if it renders.
ENVIRONMENTS = {
    "base": (False, False),  # commercialCallers.enabled: false
    "dev": (False, True),  # commercialCallers.istio.enabled: false
    "staging": (True, True),
    "prod": (True, True),
}

errors = []


def fail(msg):
    errors.append(msg)


def walk_strings(node):
    if isinstance(node, dict):
        for k, v in node.items():
            yield str(k)
            yield from walk_strings(v)
    elif isinstance(node, list):
        for v in node:
            yield from walk_strings(v)
    elif node is not None:
        yield str(node)


def check_authorization_policy(ap):
    name = ap["metadata"]["name"]
    spec = ap.get("spec") or {}
    action = spec.get("action", "ALLOW")
    if action != "ALLOW":
        fail(f"AuthorizationPolicy {name}: action {action}, expected ALLOW")
    rules = spec.get("rules") or []
    if not rules:
        fail(f"AuthorizationPolicy {name}: no rules (an ALLOW policy with no rules denies all)")

    namespace_rules = []
    principal_rules = {}
    for i, rule in enumerate(rules):
        where = f"AuthorizationPolicy {name} rule {i}"
        froms = rule.get("from")
        if not froms:
            fail(f"{where}: no `from` — admits every source")
            continue
        if rule.get("when"):
            fail(f"{where}: unexpected `when` condition {rule['when']}")
        for f in froms:
            src = f.get("source") or {}
            extra = set(src) - {"namespaces", "principals"}
            if extra:
                fail(f"{where}: unexpected source fields {sorted(extra)}")
            if "namespaces" in src and "principals" in src:
                fail(f"{where}: one source mixes namespaces and principals")
            if "namespaces" in src:
                namespace_rules.append((where, rule, src["namespaces"]))
            for p in src.get("principals") or []:
                principal_rules.setdefault(p, []).append((where, rule))
            if not src.get("namespaces") and not src.get("principals"):
                fail(f"{where}: empty source — admits every source")

    # Namespace rule: exactly one, exactly [iam, gateway, observability].
    if len(namespace_rules) != 1:
        fail(f"AuthorizationPolicy {name}: {len(namespace_rules)} namespace rules, expected 1")
    for where, rule, namespaces in namespace_rules:
        if sorted(namespaces) != sorted(EXISTING_CALLER_NAMESPACES):
            fail(f"{where}: namespaces {namespaces}, expected {EXISTING_CALLER_NAMESPACES}")

    # Principal rules: only the CAT-I2 callers, each limited to exactly GET CAT-I2.
    for principal, hits in principal_rules.items():
        if principal not in CAT_I2_ONLY_PRINCIPALS:
            fail(f"AuthorizationPolicy {name}: unexpected principal {principal}")
            continue
        for where, rule in hits:
            if rule.get("to") != CAT_I2_TO:
                fail(f"{where}: {principal} gets {rule.get('to')!r}, expected exactly {CAT_I2_TO!r}")
    for principal in sorted(CAT_I2_ONLY_PRINCIPALS):
        if principal not in principal_rules:
            fail(f"AuthorizationPolicy {name}: no rule for {principal} (expected GET {CAT_I2_PATHS})")

    for s in walk_strings(spec):
        if any(m in s for m in BILLING_MARKERS) or s == BILLING_NS:
            fail(f"AuthorizationPolicy {name}: Billing is not a Catalog caller but appears: {s!r}")


def ns_names(peer):
    """Namespace names a NetworkPolicy peer targets; None = all namespaces."""
    if "namespaceSelector" not in peer:
        return set()  # same namespace as the policy
    sel = peer["namespaceSelector"] or {}
    labels = sel.get("matchLabels") or {}
    if sel.get("matchExpressions") or set(labels) - {"kubernetes.io/metadata.name"}:
        fail(f"NetworkPolicy peer {peer}: namespaceSelector not by kubernetes.io/metadata.name")
    if not labels and not sel.get("matchExpressions"):
        return None
    return {labels["kubernetes.io/metadata.name"]} if labels else set()


def check_network_policy(np, require_commercial):
    name = np["metadata"]["name"]
    commercial_seen = []
    for i, rule in enumerate((np.get("spec") or {}).get("ingress") or []):
        where = f"NetworkPolicy {name} ingress rule {i}"
        peers = rule.get("from")
        if not peers:
            fail(f"{where}: no `from` — admits every pod in every namespace")
            continue
        for peer in peers:
            if "ipBlock" in peer:
                fail(f"{where}: ipBlock peer {peer['ipBlock']} bypasses namespace/pod scoping")
                continue
            pod_labels = (peer.get("podSelector") or {}).get("matchLabels") or {}
            if (peer.get("podSelector") or {}).get("matchExpressions"):
                fail(f"{where}: podSelector.matchExpressions not supported by this check")
            namespaces = ns_names(peer)
            if namespaces is None:
                if not pod_labels:
                    fail(f"{where}: all-namespaces peer without pod labels — admits everything")
                continue
            for ns in namespaces:
                if ns in NO_NAMESPACE_ONLY and not pod_labels:
                    fail(f"{where}: namespace-only peer for {ns!r}")
                if ns == BILLING_NS:
                    fail(f"{where}: Billing ({ns!r}) is not a Catalog caller but is admitted")
                if ns == COMMERCIAL_NS:
                    if pod_labels in COMMERCIAL_POD_LABELS:
                        commercial_seen.append(pod_labels)
                    else:
                        fail(f"{where}: commercial admitted with pod labels {pod_labels}, "
                             f"expected exactly one of {COMMERCIAL_POD_LABELS}")
                for _, (reader_ns, reader_labels) in PLAN_READERS.items():
                    if ns == reader_ns and pod_labels != reader_labels:
                        fail(f"{where}: {ns} admitted with pod labels {pod_labels}, "
                             f"expected exactly {reader_labels}")
    if require_commercial:
        for labels in COMMERCIAL_POD_LABELS:
            if labels not in commercial_seen:
                fail(f"NetworkPolicy {name}: no rule admitting {COMMERCIAL_NS} pods {labels}")
    if not require_commercial and commercial_seen:
        fail(f"NetworkPolicy {name}: commercial admitted although commercialCallers is off")


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--env", required=True, choices=sorted(ENVIRONMENTS))
    parser.add_argument("rendered", nargs="?", help="helm template output (default: stdin)")
    args = parser.parse_args()
    require_istio, require_commercial = ENVIRONMENTS[args.env]

    stream = open(args.rendered, encoding="utf-8") if args.rendered else sys.stdin
    docs = [d for d in yaml.safe_load_all(stream) if isinstance(d, dict)]
    aps = [d for d in docs if d.get("kind") == "AuthorizationPolicy"]
    nps = [d for d in docs if d.get("kind") == "NetworkPolicy"]

    if aps:
        for ap in aps:
            check_authorization_policy(ap)
    elif require_istio:
        fail(f"{args.env}: no Istio AuthorizationPolicy rendered — CD-19 requires the mesh "
             "rules here (commercialCallers.enabled + commercialCallers.istio.enabled)")
    else:
        print(f"  ℹ  {args.env}: no Istio AuthorizationPolicy rendered (commercialCallers or its istio "
              "block is off in these values) — L7 route limits come from the app layer only")

    if not nps:
        fail(f"{args.env}: no NetworkPolicy rendered (networkPolicy.enabled)")
    for np in nps:
        check_network_policy(np, require_commercial)

    if errors:
        for e in errors:
            print(f"::error::CD-19 access matrix ({args.env}): {e}")
        return 1
    print(f"  ✔  CD-19 access matrix holds for {args.env} "
          f"({len(aps)} AuthorizationPolicy, {len(nps)} NetworkPolicy)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
