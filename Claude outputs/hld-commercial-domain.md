# Commercial Domain High-Level Design

## Tender Management SaaS Platform

| Field | Value |
|---|---|
| Document Type | High-Level Design (HLD), domain level |
| Subsystem | Platform — Commercial domain (Billing, Entitlements, Usage & Metering) |
| Version | 0.10 |
| Date | October 2026 (v0.10 — **§17.2 re-checked**: only open, still-valid inputs kept and grouped by what they block; CD-8, CD-15, CD-36, CD-38, CD-46 and CD-47 removed or merged; CD-7, CD-13, CD-16, CD-21 and CD-28 restated. v0.9 — **CD-5 resolved**: the Entitlements LLD is named `commercial-lld-entitlements-service.md`, replacing `iam-lld-entitlements-service.md`. v0.8 — **CD-3 resolved**: the domain is named `commercial` and Entitlements and Usage & Metering share the `commercial` Kubernetes namespace; Billing stays in `billing`. Where the domain's documents live remains open as CD-3a. v0.7 — **aligned with the LLM subsystem** (`XPertPMS/LLM`: LLM Service HLD v0.3 and the Retrieval & Generation Service LLD): dispatch-only token quota confirmed against the LLD (LD-13), superseding the LLM HLD's reserve-and-reconcile ledger; a new **`TenantQuotaRestored`** event so quota-suspended generations resume without a manual call; token-accounting scope, plan-dependent model access, the Workflow engine's `past_due` refusal and the LLM's tenant-state behaviour reconciled (§1.4, §6.2, §8.6, §9, §10.2, §10.9, CD-39 to CD-47). v0.6 — **aligned with the Tender Service HLD v0.8** (`XPertPMS/Tender`; the only Tender artefact — no service repo or LLD exists yet): the concurrent-tender gate stays in the Tender Service, counted at workflow assignment, with the limit from Entitlements rather than Catalog's `plans.tender_limit` and its `tender_limit_reached` code kept; with no caller left, `entitlements/check` is deferred; Tender's departure export grace, two hosting models, quota-suspended generation signal and fail-closed rule A69 are reconciled (§1.3, §6.2, §6.5, §8.8, §8.11, §10.4, CD-33 to CD-38). v0.5 — **aligned with the as-built Workflow services** in `XPertPMS/Workflow` (Definition Service LLD, Workflow Models and Connectors library LLDs, Workflow-Events Consumer, Execution Service skeleton): the workflow-template gate stays in the Definition Service's own serializable transaction and takes only its limit from Entitlements, keeps its `403 PLAN_QUOTA_EXCEEDED` response, and stops hard-coding 5 / 50 / unlimited; the Enterprise-only tenant-isolated Temporal task queue becomes a catalog grant; tenant-state handling runs through the Workflow-Events Consumer to the Execution Service; Workflow's `x-internal-token` service auth is recorded against IAM's mTLS model (§1.2, §6.2, §6.5, §8.11, §10.4, CD-27 to CD-32). v0.4 — **aligned with the as-built IAM services** in `XPertPMS/IAM` (eleven service repos and their LLDs, read October 2026): real route paths, physical SNS topic and Glue registry names, the platform-events envelope, queue names, payload fields, NetworkPolicy and observability conventions, the seat-overage hand-off to Billing, the as-built lapse timeline, and a register of IAM gaps the Commercial domain depends on (§1.1, §10.1, CD-9 resolved, CD-17 to CD-26). v0.3 — **CD-1 decided**: the `plans` catalog stays with the IAM Catalog / Admin Config Service (`iam-catalog-admin`), which already owns it after its ADR-0007 extraction from Org & Membership; Entitlements reads it through `CAT-I2` and invalidates on `PlanCatalogChanged`. §2.3, §3.2, §4.2, §4.4, §5.2, §5.4, §6.1, §7.1, §9, §10.1, §17 updated; new CD-16 for the catalog's missing metered-quota columns and seed drift. v0.2 — **document restructured to the IAM HLD v1.53 template**: eighteen sections with the same headings, numbering pattern and level of detail as the IAM HLD. Content from v0.1 is carried over unchanged in substance and redistributed: the four-concern model moves to §6.1, the Entitlements design to §5.2, the domain flows to §8, the event topology to §9, cross-cutting design to §7 and §11–§15, phasing to §16, open decisions to §17. New sections drawn from the IAM HLD's commercial facts: business context and personas (§2), goals and SLOs (§3), plan matrix and enforcement-point model (§6.2–§6.6), indicative Entitlements schema (§7.3), per-event mapping and event catalog (§9.1.1, §9.4), integration contracts (§10), security, observability, DR, capacity and CI/CD (§11–§15). One correction: the v0.1 changelog said "seven new queues"; §9.2 lists six. v0.1 — initial draft) |
| Status | Draft for review |
| Audience | Platform engineering, Finance, Product, Security (PCI), SRE |
| Parent document | IAM HLD v1.53 §5.9, §6.6, §8.10, §10.6, §10.7 |
| Service HLDs under this domain | `hld-billing-service.md`, `hld-usage-metering-service.md`; the Entitlements Service is designed in §5.2 here, and its LLD is `commercial-lld-entitlements-service.md` (to be written) |
| Not in this domain | Notification (`hld-notification-service.md`) is a shared platform service; the Model Gateway (IAM HLD §10.9) and ingress Envoy are platform components this domain feeds and reads |

---

## Table of Contents

1. Document Overview
2. Business Context
3. Goals, Non-Goals, and Constraints
4. Architecture Overview
5. Service Inventory
6. Plan and Entitlement Model
7. Data Architecture
8. Key Domain Flows
9. Event Architecture
10. Integration with IAM and Platform Services
11. Security
12. Observability
13. Disaster Recovery and Compliance
14. Capacity and Sizing
15. Deployment and CI/CD
16. Build Roadmap
17. Open Decisions
18. Appendices

---

## 1. Document Overview

This document describes the high-level design for the Commercial domain of the tender management SaaS platform. It covers the three services that make up the domain — **Billing**, **Entitlements** and **Usage & Metering** — the seams between them, their contracts with the IAM stack (Org & Membership, Realm Provisioner, AuthZ Enrichment, Audit Log), the enforcement points they feed (the Model Gateway and the ingress Envoy), the shared Notification Service, and Stripe as the external payment provider.

The Commercial domain answers three questions about every tenant, none of which are identity questions:

1. **What has the tenant bought, and has it paid?** — Billing.
2. **What is the tenant therefore allowed to have?** — Entitlements.
3. **How much has the tenant consumed against that?** — Usage & Metering.

IAM answers *who a user is and what they may do*. The Commercial domain answers *what a tenant is entitled to and what it owes*. The two meet at a small number of events and APIs (§4.4, §9, §10.1), and neither reads the other's database.

**In scope:** subscription state and payments (Billing); the effective entitlement set and numeric limits per tenant (Entitlements); consumption measurement, quota evaluation and limit rendering (Usage & Metering); the events and contracts between the three, and between them and the rest of the platform.

**Out of scope:** authentication, authorization and tenant/realm lifecycle (IAM); the *delivery* of notifications (Notification); the Model Gateway's request-time enforcement (a platform component, IAM HLD §10.9, which this domain feeds and reads); tender and workflow business logic.

**Why a domain, not three loose services.** Before this document the three services were described in four places that did not quite agree: IAM treated Entitlements as its ninth service and Usage & Metering and Billing as peers; each of the latter had its own draft. The seams between them (who computes a limit, who rolls a billing period, who closes a quota loop) are the risky part, and they need one owner and one document. Splitting into services stays right for deployment, data and compliance reasons (§7, §11.1, §15.1); the domain HLD exists so the seams are designed once.

This document is the input to the Entitlements Service LLD (`commercial-lld-entitlements-service.md`) and the parent of the Billing and Usage & Metering service HLDs. Where those documents own a detail, this HLD points to them rather than restating it.

### 1.1 Relationship to the IAM Services

The IAM HLD (v1.53) describes eight services; the as-built IAM subsystem is **eleven repositories**, because Org & Membership was decomposed under ADR-0007/ADR-0008 into Core plus Catalog / Admin Config, Group Mapping, Tender ACL and Delegation. Where an IAM LLD or its `api/asyncapi.yaml` disagrees with the IAM HLD, this document follows the **as-built LLD and code** and records the difference (§10.1, §17.2).

| IAM service (repo) | LLD version read | Relevance to this domain |
|---|---|---|
| Org & Membership — Core (`iam-org-membership`) | Post-decomposition end state | **High.** Consumes `billing.events` on `billing-orgm-q`; holds the `tenants` projection (`plan`, `status`, `licensed_seats`, `cancelled_at`, `suspension_source`, `overage_since`); serves I-11 seat-usage; emits `TenantSeatOverageStarted/Resolved` to Billing and the `TenantStateChanged` relay to Workflow; owns `tenants.feature_flags` (O-4) |
| Realm Provisioner (`iam-realm-provisioner`) | 1.23 | **High.** RP-2 direct provisioning, RP-3 convert and RP-4 revert-conversion (Billing is a named caller), RP-10 reactivate, RP-14 operator suspend; runs the RP-C3 lapse and offboard sweep; publishes `iam.tenant.events`; consumes `TenantReactivated` on `billing-realm-q` |
| Catalog / Admin Config (`iam-catalog-admin`) | 1.46 | **High.** System of record for `plans` (CD-1); CAT-I2 and `PlanCatalogChanged` |
| AuthZ Enrichment (`iam-authz-enrichment`) | 1.33 | **Medium.** `billing-authz-q` evicts `ae:tenant:{tenant}`; injects `x-plan`, `x-feature-flags`; denies mutations with `DENY_TENANT_READ_ONLY` (403) for a cancelled tenant |
| Audit Log (`iam-audit-log`) | 0.28 | **Medium.** Owns `billing-audit-q` and `usage-audit-q`; AL-5 direct-write ingest for operator actions; retention tiers |
| Event Consumer (`iam-event-consumer`) | 0.9.18 | Low. No commercial contract; its realm→tenant map follows `TenantConverted` |
| Token Service (`iam-token-service`) | 1.x | Low. The per-tenant automation principal; carries no tenant role, so it can never change a plan or seat count |
| User Profile (`iam-user-profile`) | 0.69 | Low. Reserves a future `billing-user-profile-q` for a locale/currency projection; nothing subscribed today |
| Group Mapping, Tender ACL, Delegation | 2.28 / 2.46 / 2.21 | None directly. Their tenant purge runs off Core's `TenantMembershipsPurged`, the same pattern this domain's purge follows (§8.8) |

The conventions these services share — and which this domain adopts — are listed in §3.3.

### 1.2 Relationship to the Workflow Services

The Workflow subsystem (`XPertPMS/Workflow`) is six repositories. Only three carry an LLD in their own `docs/lld/` folder; the Execution Service and Stream Gateway LLDs (`execution_service.md`, `workflow_stream_gateway.md`) live only in the design repo, so for those this document relies on the contract files that are in the repos — chiefly `workflow-definition-service/api/contracts/execution-internal-openapi.yaml` and the consumer's `config/topology.example.yaml`.

| Workflow repo | Design source read | Relevance to this domain |
|---|---|---|
| `workflow-definition-service` | `docs/lld/definition_service.md`, `api/`, code | **High.** The **workflow-template capacity gate** (§5.6 `PLAN_QUOTA_EXCEEDED`, hard-coded 5 / 50 / unlimited from `x-plan`); the **Enterprise tenant-isolated Temporal task queue** chosen from `x-plan` at publish; reads `x-plan` and `x-feature-flags` |
| `workflow-execution-service` | README, migrations, `execution-internal-openapi.yaml` (LLD in design repo only; repo is a Tier-0 skeleton) | **Medium.** Receives `TenantStateChanged` on `POST /api/v1/internal/events/tenant` and pauses or resumes instances (initiator `tenant_state`); terminates a tenant's instances on `TenantMembershipsPurged` |
| `workflow-event-consumer` | README, `ARCHITECTURE.md`, `config/topology.example.yaml`, `docs/runbook.md` | **Medium.** The only Workflow bus subscriber: SNS → SQS → HTTP bridge over `membership-workflow-q`, `user-wf-q`, `wf-workflow-dash-q`; routes `TenantStateChanged` and `TenantMembershipsPurged` to Execution. Subscribes to no Commercial topic |
| `workflow-models` | `docs/lld/workflow_models_lib.md` (rev 2.30) | Low. Compiled-plan DSL; carries the `task_queue` the Definition Service resolves from the plan; confirms `platform-models` was dropped |
| `workflow-connectors` | `docs/lld/workflow-connectors-library-lld.md` (rev 1.19) | Low. Email, storage, REST and SQL connector tasks; neither plan-gated nor metered today (§3.2) |
| `workflow-stream-gateway` | Empty repo (`.gitignore` only) | None |

What the Workflow services need from this domain, and what they already do on their own, is in §10.4.

### 1.3 Relationship to the Tender Service

`XPertPMS/Tender` holds one document: the **Tender Service HLD v0.8** (`tender-service-hld-v0.8-iam-aligned.md`, 7 October 2026, draft for review). It covers the Tender Service and the Domain Profile Service; there is no Tender repo or LLD yet, so its names are marked "proposed" and this domain aligns to them as such. It describes itself as authoritative for the Tender domain and raises conflicts as change requests, which this document follows.

| Tender HLD topic | Section | Relevance to this domain |
|---|---|---|
| Concurrent-Tender limit | §6.2, §14.1, A102, A69 | **High.** The gate is Tender's, counted at workflow assignment; limit read today from Catalog `plans.tender_limit`; fail closed |
| Identity context | §10.1, §10.4 | Medium. Reads `x-plan` and `x-feature-flags`; AuthZ policy 6 makes a cancelled tenant read-only |
| API conventions | §3.3 | Medium. `gincommon.ErrorResponse`, snake_case codes (`tender_limit_reached`), `503 <dependency>_unavailable`, `Idempotency-Key`, own `429 rate_limited` limiters |
| Tenant departure | §20.2, A107, TND-Q8, TND-Q12 | **High.** Purge on `TenantMembershipsPurged` (`membership-tender-q`); a departure grace with a verifiable export, whose opening signal is open |
| Hosting models | §15.2, §19, A92, TND-Q9 | **High.** Tender may run in the tenant's own AWS estate; enforcement points and metering then cross estates |
| Real-time relay | §13.7 | Low. A "quota-suspended generation" signal is open with the generation side |
| Automation mode | §8.1–§8.2 | None. Eligibility comes from the Domain Profile and the per-request choice; not plan-gated |
| LLM | §14.3, A76 | None directly. Tender has no relationship with the Model Gateway; its generation is metered there under the user or the automation principal |

### 1.4 Relationship to the LLM Subsystem

`XPertPMS/LLM` holds two documents and no code: the **LLM Service HLD v0.3** (August 2026, draft) and the **Retrieval & Generation Service LLD** (draft for TL review, written against an LLM HLD v0.6 that is not in the folder). The Ingestion, Worker Pool and Model Gateway LLDs are not written. The LLD is newer and records its disagreements with the HLD explicitly, so where they differ this domain follows the **LLD**, and the IAM HLD v1.50 Model Gateway decision both depend on.

| LLM topic | Source | Relevance to this domain |
|---|---|---|
| Token quota | HLD §5.3 (reserve, reconcile, `llm_gateway` ledger); LLD LD-13, §5.6 (dispatch-only, no reservation API) | **High.** This domain follows LD-13; the HLD's ledger and reservation are superseded (§17.6) |
| Usage handover | HLD D-7 ("Gateway owns the ledger until Usage & Metering exists"); LLD §2.2 ("Billing Service eventually") | **High.** Usage & Metering is the system of record; Billing receives totals only and never prices tokens |
| Quota exhausted mid-document | HLD §4.8; LLD §4.3 run state `suspended`, `run_failure_reason = quota_exhausted`, W-7 manual resume | **High.** Answered by `TenantQuotaRestored` (§8.6.1) |
| Tenant state | LLD §12.4, LD-46 | Medium. Serves `trial`/`active`/`past_due`; on `cancelled` serves retrieval and refuses generation; freezes on `suspended`/`trial_expired`; purges on `TenantOffboarded` |
| Plan inputs | LLD API-12, §22 | Medium. Reads `x-plan` (model allow-list, eligibility) and `x-feature-flags` (`read_only`, refiner flags `llm.refiner.query`, `llm.refiner.instruction`) |
| Residency and model tier | HLD §5.3 (Gateway owns per-tenant `residency_mode` and model tier, set by the Tenant Owner); LLD §18.5 | Medium. Model access by plan is an unlisted grant (CD-41); residency joins CD-37 |
| Engine admission | LLD OQ-79 | **High.** The Workflow engine's `409 TENANT_NOT_ACTIVE` refuses `past_due` tenants this domain gives full access (CD-42) |
| Cost | HLD §17.4, R-10; LLD §16 `llm_tokens_total{task_class,model_profile,capability}` | Medium. What counts against a tenant's quota (CD-40) |
| Stack | HLD §5 | Low. Python 3.12 / FastAPI / `fastapicommon`, not the Go baseline of §3.3 |
| Gateway product | LLD OQ-54a (Bifrost under consideration) vs IAM HLD v1.50 (Agent Router adopted) | Medium. The quota spikes this domain depends on are product-specific (CD-43) |

---

## 2. Business Context

### 2.1 Product Summary

The platform sells a tender-preparation product to engineering, consulting and construction firms (IAM HLD §2.1). Commercially, every customer is a **tenant** on one of three plans — **Starter**, **Pro** or **Enterprise** — billed **per seat**, monthly or annually. Every tenant either starts in a free trial and converts, or signs up directly as paid (IAM HLD §8.10).

A plan does three things: it **unlocks features** (federated SSO on Pro and Enterprise, custom branding), it sets **capacity limits** (workflow templates, concurrent active tenders), and it grants **metered quotas** (LLM tokens and API requests per billing period). Every quota is a **hard stop** on every plan: there is no metered overage, so consumption never turns into a charge. The tenant pays for seats and tier; it consumes within limits.

The commercial model has to hold up against three operational realities: payment confirmation is asynchronous (Stripe webhooks), a lapsed payment is usually a recoverable billing glitch rather than a churn signal, and the numbers a plan grants change more often than code is deployed.

### 2.2 User Personas

| Persona | Commercial interaction |
|---|---|
| Tenant Owner | Buys and changes the plan, changes seat count, owns the payment method, reactivates a lapsed subscription. The only tenant role that can change billing (IAM HLD §6.4) |
| Tenant Admin | Views the plan-and-limits page and current usage; manages users within the seat cap; cannot change the plan |
| Billing contact | Receives invoices, payment-failure and dunning emails; may be the same person as the Tenant Owner |
| Member (any role) | Experiences limits indirectly: a quota upgrade prompt in the LLM UI, a `429` on the API, a capacity refusal when creating a template or tender |
| Operator | Platform vendor staff; runs the Phase 1 conversion stub, sets per-tenant numeric overrides for custom deals, issues adjustments and refunds, runs reconciliation |
| Finance | Consumes invoices, period totals and reconciliation reports; owns revenue recognition outside the product |
| Sales | Negotiates custom Enterprise deals; the operator turns the outcome into overrides (Entitlements) and price adjustments (Billing) |

### 2.3 Domain Glossary

- **Plan**: the commercial tier — `starter`, `pro` or `enterprise`. A plan is four concerns with different owners (§6.1).
- **Grants**: what a plan unlocks — feature flags and numeric quotas per tier. Held in the `plans` table owned by the IAM Catalog / Admin Config Service (`iam-catalog-admin`, CD-1), served by `GET /api/v1/internal/plans` (CAT-I2).
- **Price**: what a plan costs per seat, the annual discount and trial length. Owned by Billing and Stripe.
- **Subscription**: which plan a tenant has, how many seats, which interval, and whether it is paid. Owned by Billing; projected into IAM as `tenants.plan`, `subscription_status`, `licensed_seats`.
- **Effective entitlement set**: grants plus per-tenant overrides, derived from the subscription state — the flags and numbers that apply to this tenant now. Served by Entitlements, carries a monotonically increasing `version`.
- **Override**: an operator-set, per-tenant deviation from the plan default for a custom deal. Numeric overrides are owned by Entitlements; boolean flag overrides by Org & Membership (`tenants.feature_flags`).
- **Entitlement state**: `active`, `read_only` (cancelled grace period) or `suspended`, derived from `subscription_status`.
- **Consumption**: tokens and API requests used in the current billing period. Owned by Usage & Metering.
- **Billing period**: the interval between renewals, set by Billing and announced by `BillingPeriodRolled`. Quota counters reset at its boundary.
- **Enforcement point**: a component that refuses work when a limit is reached — the Model Gateway (tokens), the ingress Envoy (API requests), Org & Membership (seats), the Workflow and Tender services (capacity gates).
- **Limit rendering**: Usage & Metering's sync job writing effective limits into the Model Gateway and ingress Envoy rate-limit configuration.
- **Dunning**: Stripe's retry schedule after a failed renewal payment; the tenant is `past_due` throughout and keeps full access.

---

## 3. Goals, Non-Goals, and Constraints

### 3.1 Goals

The Commercial domain must:

- Be the **single system of record** for each commercial fact — price and subscription in Billing, effective limits in Entitlements, consumption in Usage & Metering — with every other component holding a projection or cache (§4.1).
- Convert a trial to paid, or provision a direct paid signup, **only after Stripe confirms payment** by webhook, never on client-side submission (IAM HLD §10.7).
- Deliver a plan, seat or override change to **both metered enforcement points within 60 seconds** of `TenantEntitlementsChanged`, without a deployment.
- Give every capacity gate on the platform **one source of the limit** — the Entitlements effective set — while each gate counts its own entities atomically in the service that owns them (the Workflow Definition Service for templates, the Tender Service for concurrent Tenders).
- Enforce every quota as a **hard stop** with overshoot bounded to the calls in flight at the moment of crossing.
- Handle a lapsed payment with a **graduated** response — full access while `past_due`, read-only grace when `cancelled`, then suspension and offboarding — never an abrupt lockout (IAM HLD §8.10.7).
- Keep **PCI-DSS scope confined to Billing**, with card entry on Stripe-hosted pages only.
- Stay **off the authentication and request hot path**: login and `ext_authz` never call a commercial service.
- Keep all plan grants **configuration, not code** (IAM HLD §6.6).

### 3.2 Non-Goals

- **Metered overage billing.** Nothing is priced from consumption (IAM HLD §17.2, resolved May 2026).
- **Owning identity or tenant/realm lifecycle.** Realm creation, migration, suspension and offboarding are IAM actions; this domain triggers or reacts to them.
- **Request-time quota enforcement.** The Model Gateway and the ingress Envoy enforce; this domain renders their limits and records the outcome.
- **Owning the plan catalog.** The `plans` table stays with the IAM Catalog / Admin Config Service (CD-1, decided v0.3). This domain reads it and never writes it.
- **Pre-dispatch token reservation.** Quota is checked at dispatch by the Model Gateway and nowhere else (IAM HLD §10.6, §10.9).
- **Tax automation, customer-portal depth and sales-led invoicing in Phase 1/1.5** (Phase 2, §16).
- **Delivering notifications.** This domain emits events; Notification renders and sends them.
- **Gating Automation mode or Tender's own limiters by plan.** Tender's Automation mode is bounded by Domain Profile eligibility and a per-request choice (Tender HLD §8.2), and its generation, extraction and upload limiters (`429 rate_limited`) are operational, not commercial; neither reads the plan.
- **Metering Workflow activity.** Workflow instances, tasks and connector calls (email, storage, REST, SQL) are neither plan-gated nor metered; the Workflow services publish no event this domain consumes. Adding a metered Workflow resource is a plan-matrix change (Phase 3, §16).

### 3.3 Technical Constraints

The domain follows the platform baseline in IAM HLD §3.3, **as the IAM services actually implement it**:

- **Language and module path**: Go 1.26 (the IAM repos pin 1.26.6–1.26.9; new repos start on the newest of these). Modules under `github.com/BCBP-SOLUTIONS-FZC-LLC/<repo>`.
- **Shared libraries**: `platform-gincommon` v1.6.0, `platform-events/v2` v2.1.0, `platform-pgcommon/v2` v2.0.x, plus `platform-schemagov` for schema governance and the `platform-audit` client for Audit Log's AL-5 ingest. (The IAM HLD's `platform-models` is not used by any IAM repo; shared payload schemas live in each producer's `api/asyncapi.yaml` and the Glue registry.)
- **HTTP**: Gin behind `gincommon.DefaultMiddlewares`; three route prefixes — `/api/v1/*` (tenant-facing via the gateway), `/api/v1/internal/*` (mesh-only) and `/api/v1/operator/*` (`platform_operator`) — with errors as `gincommon.ErrorResponse`, `Idempotency-Key` required on mutating internal calls, and `record_version` optimistic locking (`409 optimistic_lock_conflict`).
- **Identity on internal calls**: no JWT parsing; services trust `x-user-id`, `x-tenant-id`, `x-tenant-roles` under mesh mTLS. Service-to-service calls carry the reserved system principal (`x-user-id=…00a1`, `x-tenant-roles=iam-system`) and the **target** `x-tenant-id`; cross-tenant bulk reads omit `x-tenant-id`.
- **Events**: SNS-to-SQS fan-out, one queue per consumer, `<queue>-dlq`, `maxReceiveCount=5`; transactional outbox via `platform-events` (`outbox.Runner`, 500 ms poll); consumer idempotency via `processed_events` keyed on the envelope `id`; **AWS Glue Schema Registry wire format** with one registry per topic; the envelope and SNS attributes in §9.3.
- **Cache**: AWS ElastiCache Valkey (`go-redis/v9`), read-through with a stale-if-error key, as Core and Catalog do.
- **Database**: AWS RDS PostgreSQL Multi-AZ, one logical database per service, `tenant_id`-leading keys, `FORCE ROW LEVEL SECURITY` with the `app.tenant_id` GUC bound by `platform-pgcommon`, app role without `BYPASSRLS`, `golang-migrate`.
- **Edge**: Envoy Gateway (`envoy-gateway-system`) with `HTTPRoute` and `SecurityPolicy` (CORS, global rate limit) per service chart.
- **Deployment**: AWS EKS, multi-AZ, Mumbai `ap-south-1` (interim; UAE `me-central-1` later); GitHub Actions and Helm.
- **Observability**: the IAM Platform Observability Standard's three metric tiers and const labels (§12.2); `/metrics` on a dedicated port 9090 reachable only from the `monitoring` namespace.
- **Secrets**: OpenBao via the External Secrets Operator.
- **Payment provider**: **Stripe** (confirmed May 2026), integrated by Billing only.
- **Metered enforcement points**: Agent Router (Model Gateway) for tokens and Envoy `rate_limit` for API requests, both backed by Valkey counters via Envoy's global rate-limit API.

### 3.4 Service Level Objectives

| SLO | Target |
|---|---|
| Entitlements read availability | 99.9% monthly; consumers tolerate unavailability by caching |
| Plan or override change reaching both enforcement points | Within 60 seconds of `TenantEntitlementsChanged` |
| Entitlement skew after a plan change (flags versus limits) | Seconds to a minute; bounded in the Entitlements LLD |
| Event end-to-end propagation (producer outbox → consumer) | 5 seconds p99, as in IAM HLD §3.4 |
| Webhook-to-conversion, Stripe confirmed to `TenantConverted` | 30-minute alert threshold (`hld-billing-service.md` §11); realm provisioning itself is 60 seconds p99 (IAM HLD §3.4) |
| Quota overshoot | Bounded to the calls in flight at the moment of crossing |
| Usage ingest | At-least-once, idempotent on `call_id`; loss budget set with the feed decision (§17.2) |
| Period rollover | Every tenant's period closed and the next opened within one hour of `BillingPeriodRolled` *(proposed; confirm in `hld-usage-metering-service.md`)* |
| Availability per service | 99.9% monthly |

---

## 4. Architecture Overview

### 4.1 Architectural Principles

**One owner per fact.** Each concern of a plan (§6.1) has exactly one system of record. Everyone else holds a projection or a cache and treats the owner's event as an invalidation trigger, not as authoritative payload.

**Events carry facts, the owner answers questions.** Consumers re-read the owner rather than trusting a payload for anything that gates access or money. This is the same rule IAM already applies to its own consumers (IAM HLD §9.3).

**Nothing here is on the authentication or request hot path.** Login, `ext_authz` and header injection never call a commercial service. Enforcement points (Model Gateway, ingress Envoy, capacity gates) run from the last-rendered configuration or last-known-good cache when a commercial service is down.

**Fail closed for new capacity, fail open for running work.** If a limit has never been cached and Entitlements is unreachable, creating a *limited* resource is refused (`503`); work already running is not killed.

**Hard stops, no overage.** There is no path from consumption to a charge. Usage & Metering hands period totals to Billing for reference only.

**Payment confirmed before provisioning.** Billing calls Realm Provisioner only after a verified Stripe webhook; the conversion is a saga that Billing owns and confirms on `TenantConverted`.

**Database per service, `tenant_id`-leading keys, Row-Level Security** on tenant-scoped tables, as everywhere on the platform (IAM HLD §7.1–7.2).

**PCI scope is a deployment boundary.** Billing runs in its own namespace with its own network policy; no other service touches Stripe or card data.

### 4.2 Architecture Diagram

```mermaid
flowchart LR
    subgraph IAM["IAM domain"]
        OM["Org & Membership<br/>tenant projection"]
        CAT["Catalog / Admin Config<br/>plans table (grants)"]
        RP["Realm Provisioner"]
        AZ["AuthZ Enrichment"]
        AU["Audit Log"]
    end

    subgraph COM["Commercial domain"]
        BILL["Billing<br/>subscriptions · Stripe<br/>ns billing"]
        ENT["Entitlements<br/>effective limits<br/>ns commercial"]
        USG["Usage & Metering<br/>consumption · quota<br/>ns commercial"]
    end

    SIGN["Signup Service<br/>(edge BFF)"]
    STRIPE(("Stripe"))
    NOTIF["Notification<br/>(shared platform)"]
    GW["Model Gateway<br/>(Agent Router)"]
    ENV["Ingress Envoy<br/>rate_limit"]
    CAP["Workflow Definition · Tender<br/>capacity gates (own count)"]
    UI["Tenant admin UI<br/>(via ingress)"]

    SIGN -->|"authorize + charge"| BILL
    SIGN -->|"I-1, RP-2 provision-direct"| RP
    STRIPE -->|"webhooks"| BILL
    BILL -->|"Checkout · subscriptions"| STRIPE
    BILL -->|"RP-3 convert, RP-4 revert"| RP
    BILL -->|"I-11 seat-usage"| OM
    OM -->|"TenantSeatOverage*"| BILL
    BILL -->|"billing.events"| OM
    BILL -->|"billing.events"| AZ
    BILL -->|"billing.events"| ENT
    BILL -->|"BillingPeriodRolled"| USG
    ENT -->|"plan context (read)"| OM
    ENT -->|"CAT-I2 plans (read)"| CAT
    CAT -->|"PlanCatalogChanged"| ENT
    ENT -->|"entitlement.events"| USG
    CAP -->|"effective limit read"| ENT
    UI -->|"plan & limits, usage"| ENT
    UI --> USG
    USG -->|"limits rendered"| GW
    USG -->|"limits rendered"| ENV
    GW -->|"per-call usage"| USG
    ENV -->|"request counts"| USG
    USG -->|"UsagePeriodClosed"| BILL
    USG -->|"usage.events"| NOTIF
    BILL -->|"billing.events"| NOTIF
    RP -->|"iam.tenant.events"| ENT
    RP -->|"iam.tenant.events"| USG
    RP -->|"iam.tenant.events"| BILL
    BILL -.-> AU
    ENT -.-> AU
    USG -.-> AU

    classDef iam fill:#f4ede0,stroke:#c9a96b,color:#1a1a1a;
    classDef com fill:#ecf4ee,stroke:#6b9c7a,color:#1a1a1a;
    classDef ext fill:#f5ecf2,stroke:#b07ba0,color:#1a1a1a;
    classDef edge fill:#eef2f7,stroke:#94a3b8,color:#1a1a1a;
    class OM,CAT,RP,AZ,AU iam;
    class BILL,ENT,USG com;
    class STRIPE ext;
    class SIGN,NOTIF,GW,ENV,CAP,UI edge;
```

The diagram highlights six things that matter for understanding the domain:

**Stripe talks only to Billing.** Card entry happens on Stripe-hosted pages; Stripe confirms payment by webhook; Billing is the only service with a Stripe credential or a Stripe network route. This is what keeps every other box out of PCI scope (§11.1).

**Billing is the only commercial service that calls IAM to change state.** It calls Realm Provisioner to convert (RP-3) or revert a conversion (RP-4) and Core for a read-only seat pre-check (I-11). For direct paid signup the Signup Service, not Billing, calls Core I-1 and Realm Provisioner RP-2 after Billing has charged (as built). Core sends Billing the seat-overage hand-off on `membership-billing-q`. Everything else it tells IAM goes out as `billing.events`, which Org & Membership projects locally.

**Entitlements is a read model.** It reads the plan catalog from the Catalog / Admin Config Service and the tenant's plan context from Org & Membership, holds numeric overrides itself, and publishes `TenantEntitlementsChanged` whenever the effective set moves. It never reads Billing directly.

**Usage & Metering closes the quota loop.** It renders the effective limits into the two metered enforcement points, ingests what they measured, emits warnings and exceeded events, and hands period totals to Billing.

**The capacity gates and the tenant admin UI call Entitlements synchronously.** These are the only synchronous inbound calls into the domain from outside it, and neither is on the authentication path.

**Audit is a subscriber to all three.** Every commercial event reaches the IAM Audit Log Service on its own queue.

### 4.3 Three Commercial Paths

The domain has three paths. Most incidents can be located by asking "which path is this?":

The **subscription path** changes what the tenant has bought. Tenant owner (or Signup Service, or operator) → Billing → Stripe Checkout or subscription update → Stripe webhook → Billing verifies and records → Billing calls Realm Provisioner (conversion, direct signup) or emits `billing.events` (plan, seats, past-due, cancelled, reactivated, period rolled) → Org & Membership updates `tenants.plan`, `subscription_status`, `licensed_seats` and `feature_flags`; AuthZ Enrichment invalidates its cache. Latency is dominated by Stripe and is measured in seconds to minutes.

The **limit path** propagates what the tenant is allowed. A trigger (`billing.events`, `iam.tenant.events`, an operator override, a plan-catalog refresh) → Entitlements re-reads plan context from Org & Membership → recomputes the effective set and bumps `version` → emits `TenantEntitlementsChanged` → Usage & Metering's sync job re-renders the Model Gateway and ingress Envoy rate-limit configuration; capacity-gate callers drop their cached copy on TTL. Target: both enforcement points updated within 60 seconds.

The **consumption path** measures what the tenant used. A metered call passes the Model Gateway or ingress Envoy, which count against the rendered limit and refuse at 100% → each Gateway call produces a usage record Usage & Metering ingests (idempotent on `call_id`); API request counts arrive from the ingress rate-limit service → Usage & Metering updates period totals, emits `TenantQuotaWarning` at 80% and `TenantQuotaExceeded` at 100% → on `BillingPeriodRolled` it closes the period, emits `UsagePeriodClosed` and opens a new one.

The three paths share no synchronous call. They meet only through events and the Entitlements read API, which is why a failure in one path degrades it without stopping the others.

### 4.4 Dependency Rules with IAM

| Direction | Allowed | Examples |
|---|---|---|
| Commercial → IAM, synchronous | Yes, off the hot path | Billing → Realm Provisioner RP-3 `convert` and RP-4 `revert-conversion`; Signup → Core I-1 and RP-2 `provision-direct`; Billing → Core I-11 `seat-usage` (and `plan-change-check` once built, CD-20); Entitlements → Org & Membership plan-context read; Entitlements → Catalog / Admin Config `GET /api/v1/internal/plans` (CAT-I2) |
| IAM → Commercial, synchronous | **No** | IAM never calls Billing, Entitlements or Usage & Metering. Anything IAM needs from them arrives as an event and is projected locally |
| Either direction, asynchronous | Yes | Events on the topics in §9 |
| Any service → another's database | **No** | Billing never writes into IAM's database; Entitlements reads `plans` through Org & Membership's API, not SQL |

The one exception to "IAM never calls commercial" that people will ask about is the tenant admin's plan-and-usage page: it calls the Entitlements and Usage APIs from the **UI through the ingress**, not from an IAM service. AuthZ Enrichment keeps injecting `x-plan` and `x-feature-flags` from its own cached projection; that header path never calls Entitlements (IAM HLD §5.4, §5.9).

---
## 5. Service Inventory

Three services make up the Commercial domain. Billing and Usage & Metering have their own service HLDs; this section gives each one's role in the domain and points there for detail. Entitlements has no separate service HLD, so its home design is §5.2.

| Service | Owns | Design | Namespace | Phase |
|---|---|---|---|---|
| **Billing** | Price, subscription state, payments, Stripe, invoices, dunning | `hld-billing-service.md` | `billing` | Operator stub in 1; Stripe in 1.5 |
| **Entitlements** | Effective entitlement set, numeric overrides | §5.2 here, then `commercial-lld-entitlements-service.md` | `commercial` | **1 (MVP)** |
| **Usage & Metering** | Consumption, period totals, quota events, limit rendering to the enforcement points | `hld-usage-metering-service.md` | `commercial` | 1.5 (minimal) |

### 5.1 Billing Service

| Field | Value |
|---|---|
| Tech | Go · Gin · pgx/v5 · Stripe Go SDK |
| Storage | RDS PG `billing` database (subscriptions, accounts, invoices, Stripe event ledger, saga state, outbox) |
| Replicas | 2 minimum (Deployment) |
| Namespace | `billing` (PCI scope containment, `hld-billing-service.md` B-10) |
| Owns | Price, subscription state, payment methods (as Stripe references), invoices, dunning, adjustments, refunds |
| Detailed design | `hld-billing-service.md` |

**Role in the domain.** Billing is the system of record for *what the tenant bought and whether it has paid*. Everything downstream — the IAM projection, the entitlement state, the billing period — starts from a Billing decision.

**Responsibilities**

- Create Stripe Checkout sessions for trial conversion and direct paid signup; receive and verify Stripe webhooks; record every webhook in a Stripe event ledger for idempotency and reconciliation.
- Run the **conversion saga**: on a verified `payment_intent.succeeded` or `invoice.paid`, call Realm Provisioner **RP-3** `POST /api/v1/internal/tenants/:id/convert` with `{plan, billing_subscription_id, payment_method_id}` and an `Idempotency-Key`, then confirm the saga when `TenantConverted` carrying the same `billing_subscription_id` arrives on `tenant-billing-q`.
- For **direct paid signup**, authorize and charge on the Signup Service's request and return the `billing_subscription_id`; the Signup Service, not Billing, then calls RP-2 (as built, §8.3). Billing confirms on `TenantConverted(direct_signup=true)`.
- Request **conversion reversal** (RP-4 `POST /api/v1/internal/tenants/:id/revert-conversion`, within 7 days) on fraud or chargeback — Billing is a named RP-4 caller (CD-10).
- Own plan and seat changes: pre-check with Org & Membership (I-11 `GET /api/v1/internal/tenants/:id/seat-usage` for seat reductions; the `plan-change-check` for downgrades once Core builds it, CD-20), apply in Stripe, then emit `TenantPlanChanged` or `TenantSeatsChanged`.
- Own **seat-overage enforcement**: consume `TenantSeatOverageStarted/Resolved` from Core on `membership-billing-q` and decide what happens if an overage outlives the grace window (§8.5, CD-22).
- Own the subscription status transitions `active → past_due → cancelled` and reactivation, emitting `TenantPaymentPastDue`, `TenantSubscriptionCancelled` and `TenantReactivated` (with `source: billing`). Suspension and offboarding are executed by IAM — Core computes the grace, Realm Provisioner's RP-C3 sweep acts — on IAM's clock (§8.8).
- Announce each billing-period boundary with `BillingPeriodRolled`; keep `UsagePeriodClosed` totals for reference.
- On `TenantOffboarded`, cancel any live subscription and close the account.
- Own auto-renewal (preference, saved payment method, scheduled charge) entirely; IAM has no `auto_renew` field (IAM HLD §10.7).
- Expose operator endpoints for adjustments (`POST /internal/adjustments`), refunds and reconciliation; all mesh-only, role-gated and audit-logged with a reason.

**Phase 1 stub.** Until Stripe integration lands in Phase 1.5, an operator marks a tenant converted through a Billing operator endpoint that drives the same Realm Provisioner `convert` call. The IAM-side conversion flow is identical regardless of how the payment event is triggered (IAM HLD §16).

### 5.2 Entitlements Service

This section is the home design for the service. It was previously §5.9 of the IAM HLD, as the ninth IAM service, and moved here in IAM HLD v1.53 on the decision that an entitlement is a commercial concept. The behaviour is unchanged; the topic name and the LLD file name changed (§9, §17).

| Field | Value |
|---|---|
| Tech | Go · Gin · pgx/v5 · Valkey (read cache) |
| Storage | RDS PG `entitlements` database (per-tenant limit overrides, effective-entitlement snapshots, consumed-event ledger) + Valkey cache |
| Replicas | 2 (Deployment) |
| Namespace | `commercial` |
| Owns | The **effective entitlement set** per tenant (a read model) and the **per-tenant numeric limit overrides** for custom deals |
| Phase | **1 (MVP)**; built in IAM roadmap week 7, after Org & Membership and the `plans` table it reads exist |

**Why it exists.** Metered quotas have two enforcement points that need the same numbers — LLM tokens at the Model Gateway and the API budget and rate at the ingress Envoy — plus the capacity gates the Workflow and Tender services apply at create time. Without a single source, each would read the `plans` table and invent its own rule for per-tenant overrides.

**Boundary — who owns what.** The service takes no ownership of data that completed IAM services already own, so none of them is rewritten to adopt it:

| Data | System of record | Entitlements |
|---|---|---|
| Plan catalog (`plans` table) | Catalog / Admin Config Service (`iam-catalog-admin`) | Reads through CAT-I2 and caches; invalidates on `PlanCatalogChanged` (`catalog-entitlements-q`) with a TTL backstop. Never writes it |
| `tenants.plan`, `subscription_status`, `licensed_seats` (Billing projections) | Org & Membership | Reads, through the same plan-context lookup AuthZ Enrichment uses on a cache miss |
| Boolean flag overrides (`tenants.feature_flags`) and the `x-feature-flags` header | Org & Membership computes; AuthZ Enrichment injects | Reads; the header path is **unchanged** |
| **Per-tenant numeric limit overrides** (custom Enterprise quotas) | **Entitlements** | **Owns**: keys `llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`, `workflow_template_limit`, `concurrent_tender_limit` |
| **Effective numeric limits** | **Entitlements** | **Computes and serves** |
| Seat hard cap (`licensed_seats`) | Org & Membership | Not involved; enforcement stays in Org & Membership |
| Subscription state and price | Billing | **Never reads Billing directly**; learns of changes from `billing.events` and re-reads the tenant's state from Org & Membership |

**Responsibilities**

- Serve the **effective entitlement set** for a tenant: plan tier, an entitlement state derived from subscription status (`active`, `read_only` during the cancelled grace period, `suspended`), effective feature flags, effective numeric limits. A limit of `null` means unlimited. The set carries a monotonically increasing `version`.
- Hold **operator-set numeric overrides** for custom deals, each with a reason, who set it and an optional expiry; every change is audited.
- Emit `TenantEntitlementsChanged` whenever a tenant's effective set changes (plan change, subscription-state change, override change, override expiry, plan-catalog refresh) so enforcers re-render without polling.

**Endpoints** (shapes are indicative; the LLD owns the contract)

| Endpoint | Caller | Purpose |
|---|---|---|
| `GET /api/v1/internal/tenants/:id/entitlements` | Mesh services (system principal, target `x-tenant-id`) | The effective set. Callers cache it with a short TTL |
| ~~`POST /api/v1/internal/tenants/:id/entitlements/check`~~ | — | **Deferred (v0.6).** Both capacity gates count atomically in their own service and read only the limit, so the endpoint has no caller. Reinstated only if a gate appears that cannot count for itself |
| `GET /api/v1/internal/plans` | Mesh services | Cached pass-through of Catalog CAT-I2; never a source (CD-1) |
| `PUT` / `DELETE /api/v1/operator/tenants/:id/entitlement-overrides/:key` | `platform_operator` only | Set or remove an override; `reason` required; `record_version`-locked; audited through AL-5 (§11.6) |
| `GET /api/v1/tenants/:id/entitlements` | Tenant admin UI via ingress | Plan-and-limits page. `tenant_owner` / `tenant_admin` only, and `x-tenant-id` must equal `:id` |

**Indicative response — effective set**

```json
{
  "tenant_id": "3fa85f64-5717-4562-b3fc-2c963f66afa6",
  "version": 42,
  "plan": "pro",
  "state": "active",
  "feature_flags": ["sso_enabled", "llm_enabled"],
  "limits": {
    "llm_token_quota_monthly":    {"value": 5000000, "source": "plan"},
    "api_request_budget_monthly": {"value": 2500000, "source": "plan"},
    "api_rate_limit_rps":         {"value": 50,      "source": "plan"},
    "workflow_template_limit":    {"value": 80,      "source": "override", "expires_at": "2027-03-31T00:00:00Z"},
    "concurrent_tender_limit":    {"value": 250,     "source": "plan"}
  },
  "computed_at": "2026-10-14T09:12:03Z"
}
```

**Events.** Consumes `TenantPlanChanged`, `TenantSubscriptionCancelled` and `TenantReactivated` from `billing.events` (`billing-entitlements-q`); `TenantConverted`, `TenantSuspended` (both `source` values), `TenantReactivated` (`source=operator`, the RP-10 un-suspend) and `TenantOffboarded` from `iam.tenant.events` (`tenant-entitlements-q`); and `PlanCatalogChanged` from `iam-catalog-events` (`catalog-entitlements-q`). Each is an invalidation trigger: the service re-reads the tenant's plan context from Org & Membership rather than trusting the payload, and consumption is idempotent. Core has **no tenant-scoped plan-context route today** — I-8 is per-user and P-1 is tenant-facing — so this read needs a new Core internal route (CD-13(a)). Produces `TenantEntitlementsChanged` on `entitlement.events`, consumed by Audit Log (`entitlement-audit-q`) and Usage & Metering (`entitlement-usage-q`).

**Availability.** Not on the authentication or request hot path. Consumers keep the last-known-good value, and the Gateway and ingress Envoy keep enforcing from their last-rendered configuration if the service is down. A caller that has never cached a tenant's limits and cannot reach the service refuses creation of a limited resource with `503`, never treating it as unlimited. The LLD confirms this rule.

**Consistency.** Boolean flags (computed by Org & Membership, injected by AuthZ Enrichment) and numeric limits (served here) derive from the same plan by two paths, so for a short window after a plan change they can disagree. The skew is bounded by event delivery plus the plan-context re-read, is acceptable for entitlements (seconds to a minute), and is bounded in the LLD.

**Detailed design:** `commercial-lld-entitlements-service.md`. It owns the API contract, the `TenantEntitlementsChanged` payload, the plan-context re-read, the fail-closed rule, override expiry and the cache TTLs.

### 5.3 Usage & Metering Service

| Field | Value |
|---|---|
| Tech | Go · Gin · pgx/v5 · Valkey |
| Storage | RDS PG `usage` database (`usage_events`, period totals, limit sync state, consumed events) |
| Replicas | 2 minimum (Deployment); ingest scaled on queue depth or ingest rate per its HLD |
| Namespace | `commercial` |
| Owns | Consumption per tenant per billing period, quota events, rendering of effective limits into the enforcement points |
| Detailed design | `hld-usage-metering-service.md` |

**Role in the domain.** Usage & Metering is the system of record for *how much the tenant has consumed*, and the component that turns Entitlements' numbers into enforcement-point configuration. It does not enforce; the Model Gateway and the ingress Envoy do (IAM HLD §10.6, §10.9).

**Responsibilities**

- **Ingest** a per-call usage record from the Model Gateway (`{tenant_id, task_class, model, tokens_in, tokens_out, timestamp, call_id}`), at-least-once and idempotent on `call_id`, and API request counts from the ingress rate-limit service. The feed mechanism is open (§17.2).
- **Aggregate** usage per tenant per billing period and expose `GET /api/v1/tenants/:id/usage` (tenant admin UI) and `GET /api/v1/internal/tenants/:id/usage` (mesh) with current-period consumption and remaining quota per metered resource (the IAM HLD's `GET /usage/:tenant_id` restated in the platform route convention). The UI meter reads it; it is never the enforcement path.
- **Emit** `TenantQuotaWarning` at 80% and `TenantQuotaExceeded` at 100% of any quota. Neither blocks anything; the enforcement point has already begun refusing at 100%.
- **Emit `TenantQuotaRestored`** when an exhausted quota has headroom again — a new period opened, or a raised limit (plan upgrade, override) — **after** the new counter or limit has been rendered into the enforcement point, so a consumer that resumes work on it is not refused again (§8.6.1).
- **Render limits**: a sync job writes each tenant's effective `llm_token_quota_monthly`, `api_request_budget_monthly` and `api_rate_limit_rps` into the Model Gateway and ingress Envoy rate-limit configuration, re-run on every `TenantEntitlementsChanged` (`entitlement-usage-q`). The sync job never reads the `plans` table or computes overrides itself.
- **Roll periods**: on `BillingPeriodRolled` close the period, emit `UsagePeriodClosed` with totals and the limits that applied, and open the next period with fresh counters.
- **React to tenant lifecycle**: start a fresh period on `TenantConverted`; stop rendering limits for a suspended tenant (no tokens are issued anyway) on `TenantSuspended`; on `TenantOffboarded` purge raw usage and keep period totals as financial records.

### 5.4 Adjacent Components (Not in This Domain)

| Component | Owner | Relationship to the domain |
|---|---|---|
| Catalog / Admin Config Service | IAM (`iam-catalog-admin`) | System of record for the `plans` catalog (grants); serves CAT-I2; publishes `PlanCatalogChanged` on `iam-catalog-events`; operator edits through CAT-5 |
| Org & Membership | IAM | Holds the tenant projection and the boolean override delta (`tenants.feature_flags`); caches the plan catalog (`om:plans`); enforces the seat cap; answers I-11 `seat-usage`; emits the seat-overage hand-off and the `TenantStateChanged` relay |
| Realm Provisioner | IAM | Executes conversion, direct provisioning, suspension and offboarding; emits `iam.tenant.events` |
| AuthZ Enrichment | IAM | Injects `x-plan` and `x-feature-flags`; folds `read_only` in during the cancelled grace period |
| Audit Log | IAM | Subscribes to all three commercial topics |
| Model Gateway (Agent Router) | Platform / LLM subsystem | Enforces the token quota at dispatch; measures every call |
| Ingress Envoy | Platform edge | Enforces API rate and monthly budget with `rate_limit` |
| Workflow Definition Service | Workflow | Template capacity gate (own count, Entitlements limit); Enterprise tenant-isolated task queue at publish |
| Workflow Execution Service, Workflow-Events Consumer | Workflow | Pause, resume and terminate instances on `TenantStateChanged` / `TenantMembershipsPurged` relayed by Core |
| Tender Service | Tender | Concurrent-Tender gate at workflow assignment (own count, Entitlements limit); purges on `TenantMembershipsPurged`; departure export grace |
| Notification | Shared platform | Sends billing, seat-overage and quota emails from `billing-notification-q`, `membership-notification-q` and `usage-notification-q` |
| Signup Service | Web / growth team (edge BFF) | Calls Billing for direct paid signup |
| Stripe | External | Payment provider; webhooks to Billing only |

---

## 6. Plan and Entitlement Model

Roles (IAM HLD §6.1–6.2) decide *what a user may do*. The plan decides *what the tenant has access to and how much it may consume*. The two are orthogonal: a `tenant_admin` on a Starter tenant still cannot configure SSO, because SSO is a plan feature, not a role permission (IAM HLD §6.6).

### 6.1 Four Concerns of a Plan

A "plan" is four different things owned by different parties, plus the consumption measured against it. Keeping them apart is the main design rule of this domain.

| Concern | Meaning | System of record | Where it lives |
|---|---|---|---|
| **Grants** | What a tier unlocks: feature flags and numeric quotas per tier (the `plans` table, IAM HLD §7.3, §6.6) | Catalog / Admin Config Service (CD-1, decided v0.3) | `plans` table in the `catalog_admin` database |
| **Price** | What a tier costs per seat, annual discount, trial length | Billing | `billing` database and Stripe |
| **Subscription** | Which plan a tenant has, seats, interval, paid or unpaid | Billing, with a projection in IAM (`tenants.plan`, `subscription_status`, `licensed_seats`) | `billing` database; projection in Org & Membership |
| **Effective entitlement** | Grants plus per-tenant overrides, derived from the subscription state: the numbers and flags that actually apply to this tenant now | Entitlements | `entitlements` database and cache |
| **Consumption** | Tokens and API requests used in the billing period | Usage & Metering | `usage` database |

The three commercial services map cleanly to these: Billing owns price and subscription, Entitlements owns the effective set and the numeric overrides, Usage & Metering owns consumption. Grants stay with the IAM Catalog / Admin Config Service, which owns them as a global, tenant-free reference catalog (CD-1).

**No metered overage.** Every quota is a hard stop on every plan (IAM HLD §10.6). This keeps the domain simple: nothing is priced from consumption, so Usage & Metering never feeds an invoice calculation. It hands period totals to Billing for reference only.

### 6.2 Plan Feature Matrix (Grants)

Carried from IAM HLD §6.6 (draft values; all are configuration in the `plans` table and change without a deployment):

| Capability | Starter | Pro | Enterprise | Enforced by |
|---|---|---|---|---|
| User seats | hard cap at licensed seats | hard cap at licensed seats | hard cap at licensed seats | Org & Membership |
| Local accounts + social login | ✓ | ✓ | ✓ | Keycloak / Realm Provisioner |
| Federated SSO (SAML / OIDC) | ✗ | ✓ | ✓ | Realm Provisioner, from `x-feature-flags` |
| MFA | per-role default | per-role default | configurable; can mandate all users | Keycloak |
| Workflow templates | 5 | 50 | Unlimited | Workflow Definition Service — own count, limit from Entitlements (§8.11) |
| Tenant-isolated workflow task queue (`wf-queue-<tenant_id>`) | ✗ | ✗ | ✓ | Workflow Definition Service at publish (§10.4); a grant the Definition Service hard-codes today, not yet in the catalog (CD-28) |
| Concurrent active tenders (Tenders with an assigned workflow) | 25 | 250 | Unlimited | Tender Service at workflow assignment — own count, limit from Entitlements (§8.11) |
| LLM token quota / month | 500K | 5M | 25M (custom available) | Model Gateway |
| Selectable models per task class (`preferred_model` allow-list) | per plan | per plan | per plan | Model Gateway route configuration keyed by `x-plan` — an unlisted grant held outside the catalog today (CD-41) |
| API request budget / month | 250K | 2.5M | 25M (custom available) | Ingress Envoy |
| API sustained rate limit | 10 rps | 50 rps | 200 rps | Ingress Envoy |
| Audit log query window (UI) | 1 year | 3 years | 7 years | Audit Log |
| Custom branding | ✗ | logo + colours | logo + colours | Owning UI service, from `x-feature-flags` |
| Dedicated Keycloak realm | on conversion | on conversion | on conversion | Realm Provisioner |
| Support | email | email + chat | dedicated CSM + 99.9% SLA | Outside the product |

Compliance-mandated records (tender approval and signature events) are kept 7 years on every plan; the plan-gated query window governs only general activity in the UI (IAM HLD §6.6, §13.3).

### 6.3 Price, Trial and Seats

| Item | Value | Owner |
|---|---|---|
| Price per seat per month | Starter $35 · Pro $69 · Enterprise $179 | Billing (recorded in IAM HLD §17.2 as a pointer only) |
| Annual-billing discount | 15% | Billing |
| Trial duration | Starter 14 days · Pro 30 · Enterprise 30 (longer for sales-qualified leads by operator override) | Grant (`plans.trial_duration_days`); Billing for the commercial terms |
| Trial seat allowance | Configurable; written to `tenants.licensed_seats` at trial start | Org & Membership |
| Billing interval | Monthly or annual; makes no difference to the lapse flow | Billing |

**Seats are per-seat-billed with a hard cap.** There is no fixed per-tier seat number. `licensed_seats` is a projection of Billing state: Billing changes it by `TenantSeatsChanged`, and Org & Membership always accepts the value — a projection cannot overrule its system of record. Org & Membership enforces the cap at invitation time (`409` at or above `licensed_seats`) and never deactivates a user to enforce it. A tier change never changes the seat count (IAM HLD §8.10.5).

### 6.4 Entitlement States

Entitlements derives one state from `subscription_status`:

| `subscription_status` (IAM projection) | Entitlement state | Effect |
|---|---|---|
| `trial` | `active` | Plan grants apply at trial values (CD-6) |
| `active` | `active` | Full grants |
| `past_due` | `active` | **Access unchanged** during dunning; banner only |
| `cancelled` | `read_only` | Reads allowed, writes denied across the platform; AuthZ Enrichment folds `read_only` into `x-feature-flags`; in-flight workflows paused |
| `suspended` (`suspension_source=billing_lapse`) | `suspended` | Dedicated realm disabled by the RP-C3 sweep; no token is issued, so no request reaches an enforcement point |
| `suspended` (`suspension_source=operator`) | `suspended` | RP-14 emergency suspension; never auto-offboarded; reverted only by RP-10 (`TenantReactivated`, `source=operator`). Billing is not involved and keeps the subscription as it is (CD-24) |
| `trial_expired` | `suspended` | Users disabled in the shared trial realm |
| `offboarded` | — | Terminal (IAM Invariant PAID-1); overrides and snapshots dropped after the retention window |

Core stores this state in the column **`tenants.status`** (type `subscription_status`), not a column named `subscription_status`; this document keeps the IAM HLD's name for the concept.

### 6.5 Enforcement Model

| Gate type | Examples | Where the number comes from | Where it is enforced | When |
|---|---|---|---|---|
| Boolean feature gate | SSO, custom branding | `plans` + `tenants.feature_flags` → `x-feature-flags` | Owning service reading the header | Request time |
| Seat cap | Users | `tenants.licensed_seats` (Billing projection) | Org & Membership | Invitation time |
| Capacity gate — templates | Workflows with a `DRAFT` or `PUBLISHED` version | Entitlements effective `workflow_template_limit` | Workflow Definition Service, inside its own serializable create transaction (`POST /workflows`, clone) | Create time |
| Capacity gate — tenders | Tenders with an assigned workflow | Entitlements effective `concurrent_tender_limit` (Catalog `tender_limit`) | Tender Service, in its own assignment transaction | Workflow assignment — never at enquiry intake |
| Metered quota — tokens | LLM tokens per period | Entitlements → rendered by Usage & Metering | Model Gateway, at dispatch | Every inference call |
| Metered quota — API | Monthly budget, sustained rps | Entitlements → rendered by Usage & Metering | Ingress Envoy `rate_limit` | Every API request |
| Subscription state | Read-only, suspended | `subscription_status` (Billing projection) | AuthZ Enrichment; Realm Provisioner | Request time; realm disable |

Enforcement points refuse with a status the UI turns into an upgrade prompt: `429 quota_exhausted` from the Model Gateway, `429 Too Many Requests` with `Retry-After` and an upgrade hint from Envoy, `403 PLAN_QUOTA_EXCEEDED` (RFC-9457 Problem Details) from the Workflow Definition Service's template gate — kept as built — `tender_limit_reached` from the Tender Service (`gincommon.ErrorResponse`; status set in the Tender LLD, proposed `409`), and `409 seat_limit_reached` from the seat cap.

### 6.6 Commercial Permission Matrix

| Action | tenant_owner | tenant_admin | tender_admin / member | Operator | Enforced by |
|---|---|---|---|---|---|
| Start a paid subscription / convert trial | ✓ | | | ✓ (Phase 1 stub) | Billing |
| Change plan tier | ✓ | | | ✓ | Billing (role from `x-tenant-roles`) |
| Change seat count | ✓ | | | ✓ | Billing |
| Update payment method | ✓ | | | | Stripe-hosted page via Billing |
| View invoices | ✓ | | | ✓ | Billing |
| View plan, limits and usage | ✓ | ✓ | | ✓ | Entitlements, Usage & Metering |
| Set or remove a numeric override | | | | ✓ (reason required) | Entitlements |
| Issue adjustment or refund | | | | ✓ (reason required) | Billing |
| Run reconciliation | | | | ✓ | Billing, Usage & Metering |

All operator actions are mesh-only, role-gated and audit-logged (§11.4).

---

## 7. Data Architecture

### 7.1 Database Topology

The three databases sit on the platform's RDS PostgreSQL Multi-AZ instance pattern (IAM HLD §7.1), as separate logical databases owned by this domain:

| Database | Owner Service | Notable Tables |
|---|---|---|
| `billing` | Billing | subscriptions, billing_accounts, invoices, stripe_event_ledger, conversion_sagas, outbox_events, processed_events |
| `entitlements` | Entitlements | entitlement_overrides, entitlement_override_history, entitlement_snapshots, plan_catalog_cache (copy of CAT-I2, not a source), outbox_events, processed_events |
| `usage` | Usage & Metering | usage_events (partitioned), usage_periods, period_totals, limit_sync_state, outbox_events, processed_events |

Billing's database is the only one in PCI-adjacent scope (§11.1), which is one reason it is not shared. It holds Stripe references (customer, subscription and payment-method ids), never a card number.

PgBouncer fronts every connection, as on IAM. Pool sizes are set in each service's LLD; indicative starting points are Billing 10, Entitlements 10 (reads served mostly from Valkey), Usage & Metering 20 (ingest-heavy).

### 7.2 Multi-Tenant Isolation

The domain applies the IAM HLD §7.2 layers that apply to it:

**Application column + RLS.** Every tenant-scoped row carries `tenant_id`, indexed and required, as the leading key. Row-Level Security policies enforce `tenant_id = current_setting('app.tenant_id')::uuid`. For calls from the tenant admin UI the GUC is set from the gateway-injected `x-tenant-id`. For internal and event-driven work (sync jobs, consumers, Stripe webhooks) the service sets the GUC per tenant from the event or the resolved Stripe customer, never from a request body. The connection role lacks `BYPASSRLS`.

**Cross-tenant jobs.** Period rollover, limit sync and reconciliation iterate over many tenants. They run under a separate role and write a `cross_tenant_access`-style audit entry per run (not per tenant), so the bulk path is visible but not noisy. *(Confirm the audit shape with the Audit Log owner — §17.2.)*

**Global tables.** The plan catalog cache in `entitlements` is global configuration and has no RLS, like `plans` itself.

### 7.3 Entitlements Core Schema (Indicative)

Indicative only; the Entitlements LLD owns the final DDL.

```sql
CREATE TYPE entitlement_limit_key AS ENUM (
  'llm_token_quota_monthly', 'api_request_budget_monthly', 'api_rate_limit_rps',
  'workflow_template_limit', 'concurrent_tender_limit');

CREATE TYPE entitlement_state AS ENUM ('active', 'read_only', 'suspended');

-- Operator-set numeric overrides for custom deals (system of record).
CREATE TABLE entitlement_overrides (
  tenant_id     uuid NOT NULL,
  limit_key     entitlement_limit_key NOT NULL,
  value         bigint,                      -- NULL = unlimited (explicit)
  reason        text NOT NULL,
  set_by        uuid NOT NULL,               -- operator principal
  expires_at    timestamptz,                 -- NULL = no expiry
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, limit_key)
);

-- Append-only history of every override change (audit and reconstruction).
CREATE TABLE entitlement_override_history (
  id            bigserial PRIMARY KEY,
  tenant_id     uuid NOT NULL,
  limit_key     entitlement_limit_key NOT NULL,
  old_value     bigint,
  new_value     bigint,
  action        text NOT NULL CHECK (action IN ('set','removed','expired')),
  reason        text NOT NULL,
  actor_id      uuid NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);

-- Last computed effective set per tenant (read model; rebuildable).
CREATE TABLE entitlement_snapshots (
  tenant_id     uuid PRIMARY KEY,
  version       bigint NOT NULL,             -- monotonically increasing
  plan          text NOT NULL,
  state         entitlement_state NOT NULL,
  feature_flags text[] NOT NULL DEFAULT '{}',
  limits        jsonb NOT NULL,              -- {key: {value, source, expires_at}}
  cause         text NOT NULL,               -- plan_change | subscription_state | override | catalog_refresh | lifecycle
  computed_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_override_expiry ON entitlement_overrides(expires_at) WHERE expires_at IS NOT NULL;

ALTER TABLE entitlement_overrides ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON entitlement_overrides
  USING (tenant_id = current_setting('app.tenant_id')::uuid);
-- (similar policies on entitlement_override_history and entitlement_snapshots)

-- outbox_events and processed_events follow the platform shapes (IAM HLD §9.2, §9.3).
```

The snapshot is a cache of a computation, not a source of truth: it can be rebuilt from the plan catalog, the tenant's plan context and the overrides. The `NULL` semantics of a plan limit ("unlimited or custom") must be pinned in the LLD so that a custom tenant without an override is not silently unlimited (§17.2).

### 7.4 Billing and Usage Data

The Billing and Usage & Metering schemas are owned by their service HLDs. At domain level the rules are:

- **Billing** stores Stripe identifiers and the subscription state machine; it never stores PAN, CVV or full card data. Every received Stripe event is written to `stripe_event_ledger` keyed on the Stripe event id before it is acted on, which is both the idempotency key and the reconciliation record. Conversion saga state is persisted so a crashed saga resumes rather than double-calls Realm Provisioner.
- **Usage & Metering** stores raw `usage_events` (partitioned by period) carrying no content and no user identifier — `{call_id, tenant_id, task_class, model, tokens_in, tokens_out, timestamp}` — plus `period_totals` per tenant per period, which are financial records and outlive the raw rows (§13.3). `limit_sync_state` records the Entitlements `version` last rendered into each enforcement point, which is how limit freshness is measured (§12).

### 7.5 Projections Held Outside the Domain

| Projection | Held by | Source event | Rule |
|---|---|---|---|
| `tenants.plan`, `feature_flags` | Org & Membership | `TenantPlanChanged` | Always accepted; `feature_flags` recomputed as plan defaults + overrides |
| `tenants.licensed_seats`, `overage_since` | Org & Membership | `TenantSeatsChanged` | Always accepted (SEAT-2); an overage opens Core's grace clock and hands enforcement to Billing (SEAT-3 to SEAT-5) |
| `tenants.status` (type `subscription_status`), `cancelled_at`, `suspension_source` | Org & Membership | `TenantPaymentPastDue`, `TenantSubscriptionCancelled`, `TenantReactivated` | Always accepted, except any move off `offboarded` (PAID-1) |
| Cached plan context and read-only flag | AuthZ Enrichment (Valkey) | `billing-authz-q` events | Invalidate and re-read |
| Cached effective set | Capacity-gate callers | TTL | Last-known-good on failure; fail closed if never cached |
| Rendered limits | Model Gateway, ingress Envoy | `TenantEntitlementsChanged` via Usage & Metering | Last-rendered stays in force if the sync job is down |

---
## 8. Key Domain Flows

### 8.1 Commercial Entry Points Overview

A tenant enters the paid state by one of two routes and then moves between tiers. This section is a map; each flow is below.

| Entry | Commercial trigger | IAM outcome | Specified in |
|---|---|---|---|
| Self-serve trial signup | None — no payment; Billing not involved until conversion | Tenant in shared `trial` realm; `subscription_status='trial'` | IAM HLD §8.2.1 |
| Trial → paid conversion | Stripe-confirmed payment → Billing saga | Dedicated realm; `active` | §8.2 |
| Direct paid signup | Signup Service → Billing charge → Stripe-confirmed | Dedicated realm from first login; `active` | §8.3 |
| Operator conversion (Phase 1 stub) | Operator action in Billing | Same as conversion | §8.2 |

### 8.2 Trial → Paid Conversion

1. The `tenant_owner` picks a plan, seat count and interval; Billing creates the Stripe Checkout session. The upgrade screen warns that the workspace URL will change and users sign in once more (IAM HLD §8.10.2 Conversion UX).
2. Stripe confirms payment by webhook (`payment_intent.succeeded` or `invoice.paid`). Billing verifies the signature, writes the event to its ledger and starts the conversion saga. **Only then** does Billing call Realm Provisioner **RP-3** `POST /api/v1/internal/tenants/:id/convert` with `{plan, billing_subscription_id, payment_method_id}`, headers `x-user-id=…00a1`, `x-tenant-roles=iam-system`, `x-tenant-id=<tenant>` and `Idempotency-Key: convert:<tenant_id>:<billing_subscription_id>`. RP dedups on its `provisioning_operations` ledger, so a retried saga step never converts twice.
3. Realm Provisioner provisions the dedicated realm, migrates users, re-mints the automation principal and emits `TenantRealmReady` and `TenantConverted {tenant_id, realm, plan, billing_subscription_id, users_migrated, direct_signup:false}`.
4. On `TenantConverted`: Core sets `status='active'`, `subscription_started_at`, `plan` (`tenant-orgm-q`); AuthZ Enrichment evicts its tenant slice (`tenant-authz-q`); **Entitlements re-reads plan context and emits `TenantEntitlementsChanged`**; **Usage & Metering starts a fresh period**; **Billing matches `billing_subscription_id` and confirms the saga** (`tenant-billing-q`).
5. Usage & Metering re-renders the limits at the Gateway and ingress Envoy within the 60-second target (`hld-usage-metering-service.md` §2).
6. If `TenantConverted` has not arrived 30 minutes after Stripe confirmation, Billing alerts (`hld-billing-service.md` §11). The saga is resumable and RP-3 idempotent; Billing never charges twice for one conversion.

**Reversal.** RP-4 `POST /api/v1/internal/tenants/:id/revert-conversion` undoes a conversion within 7 days (`409` after that; late reversion is an operator runbook, RP register RP-8). Billing is a named caller. The commercial trigger — which Stripe dispute or fraud signal, and whether automatic — is CD-10.

### 8.3 Direct Paid Signup

As built (Realm Provisioner RP-2 and RP register RP-6; Core §8.1b):

1. The prospect chooses "Subscribe now". The card is tokenized in the browser by Stripe; no PAN reaches the Signup Service, Billing or any IAM service.
2. The Signup Service **pre-allocates the `tenant_id`** and calls Billing to authorize and charge with the client-tokenized payment reference. Billing returns the `billing_subscription_id` once Stripe confirms.
3. The Signup Service creates the tenant row through Core **I-1** `POST /api/v1/internal/tenants` (trial-shaped, caller-supplied `id`), then calls Realm Provisioner **RP-2** `POST /api/v1/internal/tenants/provision-direct` with the same `tenant_id`, the plan and `billing_subscription_id`.
4. Realm Provisioner provisions the dedicated realm directly and emits `TenantRealmReady`, `TenantConverted(direct_signup=true)` and `DirectPaidSignup`; Core settles the row to `active`.
5. Billing confirms its saga on `TenantConverted(direct_signup=true)` by `billing_subscription_id`; Entitlements and Usage & Metering react exactly as in §8.2 step 4.

If step 3 fails after a successful charge, the Signup Service retries RP-2 with the same `Idempotency-Key`; if it cannot complete, Billing's 30-minute unconfirmed-saga alert fires and the charge is refunded by runbook. This closes **CD-9**: the Signup Service owns the post-payment provisioning call, as the IAM services implement it.

### 8.4 Plan Change Between Paid Tiers

1. The `tenant_owner` requests the change. For a **downgrade**, Billing first asks Core whether it is allowed; the IAM HLD v1.53 specifies `GET /tenants/:id/plan-change-check?target_plan=` with a `sso_idp_configured` blocker, but **Core has not built it** (its internal catalogue is I-1…I-16). Until it exists, Billing refuses a downgrade to a non-SSO tier whenever Realm Provisioner's RP-11 `GET /api/v1/internal/tenants/:id/realm` shows a configured IdP (CD-20).
2. Billing applies the change in Stripe (immediately, or scheduled for period end per `hld-billing-service.md` B-2; a scheduled downgrade re-runs the check when it takes effect).
3. On Stripe confirmation Billing emits `TenantPlanChanged` with **`data.plan` = the new plan** (the field Core reads; an absent `plan` leaves the old value in place) and `data.previous_plan` for Audit.
4. Core updates `tenants.plan` and leaves `feature_flags` untouched (T-9 — the effective flag set changes at read time because `planDefaults(plan)` changes); Core relays `TenantStateChanged` to Workflow; AuthZ Enrichment evicts `ae:tenant:{tenant}`; Audit records the change (`security_3y`).
5. Entitlements consumes the event, re-reads, emits `TenantEntitlementsChanged`; Usage & Metering re-renders the Gateway and Envoy limits.
6. The realm does not change; upgrades are never blocked.

### 8.5 Seat Change

1. The `tenant_owner` changes the seat count. For a **reduction**, Billing first calls Core **I-11** `GET /api/v1/internal/tenants/:id/seat-usage` (active users, pending invitations, `licensed_seats`, `over_cap`, `grace_ends_at`).
2. Billing applies the change in Stripe and, on confirmation, emits `TenantSeatsChanged {licensed_seats}`.
3. Core sets `tenants.licensed_seats` unconditionally (SEAT-2); a seat cap counts **active members plus pending invitations** (SEAT-1). Seat count never affects the numeric quotas; Entitlements and Usage & Metering do not react.

#### 8.5.1 Seat overage and Billing enforcement (as built in Core)

A reduction below current usage does not remove anyone. Core implements a graduated overage with the enforcement decision handed to Billing (SEAT-3 to SEAT-5):

1. Core stamps `tenants.overage_since`, blocks new invitations (`409 seat_limit_reached`) and emits **`TenantSeatOverageStarted {tenant_id, licensed_seats, active_users, pending_invitations, overage_since}`** on `iam.membership.events`. Billing consumes it on its own queue **`membership-billing-q`** (filter `TenantSeatOverage{Started,Resolved}`); Notification consumes it on `membership-notification-q`.
2. Existing users keep full access for `SEAT_OVERAGE_GRACE_DAYS` (Core config, default 30). The tenant admin sees `over_cap` and `grace_ends_at` and can buy seats or remove users.
3. When usage falls back to the cap, Core clears `overage_since` and emits **`TenantSeatOverageResolved`**; Billing cancels its grace clock.
4. If the grace expires unresolved, **Billing decides** — force a seat increase at next renewal, require an upgrade, or lapse the subscription through the normal `cancelled` path. Core never removes or suspends a user for an overage, and no IAM endpoint lets Billing suspend directly (RP-14 is operator-only). The policy is CD-22.

### 8.6 Quota Lifecycle

1. The Gateway counts tokens per tenant per period against the limit Usage & Metering rendered from Entitlements; the ingress Envoy does the same for API requests and the sustained rate.
2. Each Gateway call produces a usage record that Usage & Metering ingests (at-least-once, idempotent on `call_id`); request counts arrive from the ingress rate-limit service.
3. At 80% Usage & Metering emits `TenantQuotaWarning`; at 100% the enforcement point has already begun refusing calls and Usage & Metering emits `TenantQuotaExceeded`. Notification tells the tenant; Audit records it. Neither event blocks anything.
4. Because token usage is known only after a response completes, the call that crosses the limit finishes and the next is rejected; the overshoot is bounded to the calls in flight at the moment of crossing.
5. The tenant's options are to upgrade (§8.4) or wait for the period to roll (§8.7). An Enterprise tenant may get a custom override (§8.10).

#### 8.6.1 Quota exhausted mid-generation, and resumption

As the Retrieval & Generation LLD designs it: when the Gateway refuses a long-form section with `429 quota_exhausted`, the in-flight section completes, the remaining sections fail, and the run moves to **`suspended`** (`run_failure_reason = quota_exhausted`) rather than terminating. A synchronous request returns `429 quota_exhausted` with `Retry-After`. Today a suspended run resumes only through `POST /api/v1/generations/{id}/resume` (W-7), "because no event announces" the quota coming back.

This domain supplies that event:

1. A new period opens (§8.7), or Entitlements raises `llm_token_quota_monthly` (§8.4 upgrade, §8.10 override).
2. Usage & Metering renders the reset counter or new limit into the Gateway, confirms the render, and only then emits **`TenantQuotaRestored {resource, limit, period_start, cause}`** on `usage.events`.
3. The Retrieval & Generation Service consumes it on its own queue (`usage-rag-q`) and resumes the tenant's `suspended` runs through its W-7 path; Tender's relay and Notification may consume it too.
4. A resume that is refused again (a race with other consumption) returns the run to `suspended`; no run is resumed twice for one event (idempotent on the event id).

### 8.7 Billing Period Rollover

1. At each renewal Billing emits `BillingPeriodRolled {tenant_id, period_start, period_end}`.
2. Usage & Metering closes the current period, writes `period_totals`, emits `UsagePeriodClosed {tenant_id, period_start, period_end, tokens_total, api_requests_total, limits}` (Billing keeps it for reference) and opens the next period.
3. Usage & Metering resets the Gateway token counter and the Envoy monthly budget counter for the tenant. Whether the enforcement-point window can be anchored to the tenant's billing period or only to a calendar month is a Gateway spike (IAM HLD §10.9, §17.2; UM item).
4. A successful renewal with an unchanged tier produces no IAM action.

### 8.8 Lapse, Suspension and Offboarding

Billing is the authority for `past_due` and `cancelled`; IAM owns the clock after that. As built, the timeline is longer than the IAM HLD's "offboard 90 days from `cancelled_at`":

| Step | Trigger | Billing | IAM (as built) | Entitlements | Usage & Metering |
|---|---|---|---|---|---|
| `past_due` | Renewal fails; Stripe dunning (2–3 weeks) | Emits `TenantPaymentPastDue` | Core sets `status='past_due'`; banner; **no access change** | No change (`active`) | No change |
| `cancelled` | Dunning exhausted, customer cancels, or auto-renew off at period end | Emits `TenantSubscriptionCancelled` | Core sets `status='cancelled'`, `cancelled_at=COALESCE(…, now())`; AuthZ denies mutations (`DENY_TENANT_READ_ONLY`); Core relays `TenantStateChanged` and Workflow pauses | State → `read_only`; emits `TenantEntitlementsChanged` | Re-renders on the event |
| `suspended` | `cancelled_at` + `SUBSCRIPTION_GRACE_DAYS` (Core, 30) — Core's I-16 lists the tenant; RP-C3 suspend phase disables the realm | — | Emits `TenantSuspended {source: billing_lapse, cancelled_at, suspended_at}` | State → `suspended` | Stops rendering limits for the tenant |
| `offboarded` | Suspended + `RETENTION_DAYS` (RP, 90) — **about 120 days after `cancelled_at`** | On `TenantOffboarded`: cancels any live subscription, closes the account | RP exports then deletes the realm, emits `TenantOffboarded {export_s3_key, offboarded_at}`; Core soft-deletes the row and emits `TenantMembershipsPurged` | Drops overrides and snapshots after the retention window | Purges raw usage; keeps period totals as financial records |

The two grace settings (`SUBSCRIPTION_GRACE_DAYS` in Core, `CANCELLED_GRACE_DAYS` in RP) must stay equal; Core's I-16 is the one that decides. The 120-day versus 90-day difference from the IAM HLD is CD-23. Notification emails the tenant owner and billing contact at `past_due` and `cancelled` (with a reactivation link).

**Tender's departure grace.** The Tender Service owes a departing tenant a verifiable export of its records of tender (A107) before it purges on `TenantMembershipsPurged` (`membership-tender-q`). The purge arrives only after offboarding, so the grace has to open earlier; this domain's timeline gives Tender the signal it is missing (its TND-Q8): open the export window on `TenantStateChanged` to `cancelled` (≈120 days before purge as built) and keep it open through `suspended`, during which users cannot log in, so the export is delivered out of band. A reactivation cancels it. Whether a trial tenant's cleanup emits the purge is Tender's TND-Q12 and is unaffected by Billing (CD-35).

**Purge trigger.** The IAM services that hold tenant-scoped data purge on Core's `TenantMembershipsPurged`, not on RP's `TenantOffboarded`, because Core emits it only after its own `offboarded` transition succeeds. Billing keeps `TenantOffboarded` (it closes an account, not purges data); Entitlements and Usage & Metering follow the IAM pattern for their data purge (CD-25).

### 8.9 Reactivation

Two producers, one event name, disambiguated by `data.source` (RP-D13):

- **Paid lapse (`source=billing`).** At any point before offboarding the customer settles payment. Billing emits `TenantReactivated {source: billing}` on `billing.events`. Core restores `status='active'` and clears `cancelled_at` and `suspension_source` (rejected as a no-op if already `offboarded`, PAID-1); AuthZ evicts its slice; Realm Provisioner re-enables the realm if it was suspended (`billing-realm-q`, RP-EVT-7); Entitlements returns to `active` and emits `TenantEntitlementsChanged`; Usage & Metering re-renders.
- **Operator un-suspend (`source=operator`).** RP-10 reverses an RP-14 suspension and emits `TenantReactivated {source: operator}` on `iam.tenant.events`. Entitlements must consume it on `tenant-entitlements-q`; Billing ignores it.

Core's recency guard (EVT-14) applies last-writer-wins on the producer's envelope `time` across both topics, so Billing must stamp `time` from its own clock at the moment the state change commits (§9.3).

### 8.10 Operator Override for a Custom Deal

An operator sets a numeric override through Entitlements (`PUT /api/v1/operator/tenants/:id/entitlement-overrides/:key`, `platform_operator`, reason required, optional expiry, audited through AL-5). Entitlements writes the override and its history row, recomputes the set, bumps `version` and emits `TenantEntitlementsChanged`; Usage & Metering re-renders the Gateway and Envoy limits. Billing is not involved unless the deal also changes price, which is a Billing adjustment (`POST /internal/adjustments`). When an override expires, Entitlements removes it, records `expired` in the history and emits the same event.

### 8.11 Capacity Gate at Create Time

**Workflow templates (as built in the Definition Service, LLD §5.6, adjusted here).**

1. A tenant admin calls `POST /workflows` (or clones a version, §3.3.10). The Definition Service needs the tenant's `workflow_template_limit`.
2. **Target:** it reads the limit from its cached copy of the Entitlements effective set (`GET /api/v1/internal/tenants/:id/entitlements`, short TTL) instead of the hard-coded map in `version_types.go` (`workflowQuotaLimit`: starter 5, pro 50, enterprise unlimited, unknown or missing `x-plan` → starter). This is what makes per-tenant overrides and catalog edits reach the gate (CD-27).
3. Inside **one serializable transaction** it counts the tenant's workflows that have a `DRAFT` or `PUBLISHED` version and inserts the new workflow only if the count is below the limit — the atomic check Entitlements' `check` endpoint cannot give, which is why Definition reads the limit rather than calling `check`.
4. Over the limit it rolls back and returns **`403 PLAN_QUOTA_EXCEEDED`** as RFC-9457 Problem Details — the as-built contract, kept. Archived workflows, reusable modules and starters do not count.
5. If Entitlements is unreachable it uses the last-known-good limit; if it has never cached the tenant it refuses with `503` (§4.1), replacing today's silent fall-back to Starter (CD-30).

**Concurrent Tenders (Tender Service, Tender HLD §6.2 and A102, adjusted here).**

1. An active Tender is one with an assigned workflow. Recording an arriving enquiry is **never** refused; the cap is checked only when the Tender Admin assigns a workflow (§12.4 of the Tender HLD).
2. **Target:** the Tender Service reads `concurrent_tender_limit` from its cached Entitlements effective set instead of Catalog's `plans.tender_limit`, so an Enterprise override applies (CD-33). `null` means unlimited.
3. It counts the tenant's Tenders with an assigned workflow and records the assignment in one transaction, the same pattern as the template gate.
4. Over the limit it refuses with **`tender_limit_reached`** (`gincommon.ErrorResponse`).
5. If the limit cannot be read within its freshness bound it refuses with `503 entitlements_unavailable` — Tender's rule A69 ("no cached answer past its bound, no local default"), which is stricter than, and compatible with, §4.1.

---

## 9. Event Architecture

### 9.1 SNS/SQS Topology

The domain follows the event conventions the IAM services implement (Core LLD §7.3.2, RP LLD §7.3, Audit LLD §7.1): SNS topics fanned out to one SQS queue per consumer, each queue created and owned by its consuming service, each with a `<queue>-dlq` and `maxReceiveCount=5`, subscribed with an SNS filter policy on the `EventType` message attribute, and protected by an SQS queue policy that only accepts the topic's ARN (`aws:SourceArn`) — idempotency does not protect against forged messages; the queue policy does.

**Logical versus physical names.** Documents use dotted logical names; SNS topics and their Glue Schema Registry registries use hyphens. Queue naming is `<topic-short>-<consumer-short>-q`, where topic-short drops `iam.` and `.events`.

| Logical topic | SNS topic / Glue registry | Owner | Events |
|---|---|---|---|
| `billing.events` | `billing-events` | Billing | `TenantPlanChanged`, `TenantSeatsChanged`, `TenantPaymentPastDue`, `TenantSubscriptionCancelled`, `TenantReactivated` (`source=billing`), `BillingPeriodRolled` |
| `entitlement.events` | `entitlement-events` | Entitlements | `TenantEntitlementsChanged` |
| `usage.events` | `usage-events` | Usage & Metering | `TenantQuotaWarning`, `TenantQuotaExceeded`, `TenantQuotaRestored`, `UsagePeriodClosed` |

**Topics consumed from IAM**

| Logical topic | SNS topic / Glue registry | Owner | Commercial consumers |
|---|---|---|---|
| `iam.tenant.events` | `iam-tenant-events` | Realm Provisioner, Core | Billing, Entitlements, Usage & Metering |
| `iam.membership.events` | `iam-membership-events` | Core | Billing — `TenantSeatOverageStarted/Resolved` only |
| `iam-catalog-events` | `iam-catalog-events` | Catalog / Admin Config | Entitlements — `PlanCatalogChanged` only |

#### 9.1.1 Per-event producer/consumer mapping

Because this domain owns the three commercial topics, the table lists the **full** fan-out for each event, including IAM and Notification consumers. Status: **built** = the consumer and filter exist in that service's `api/asyncapi.yaml` today; **to build** = specified here, not yet in code.

| Topic | Event type | Consumer(s) and queue | Status |
|---|---|---|---|
| `billing.events` | `TenantPlanChanged` | Core `billing-orgm-q`; AuthZ `billing-authz-q`; Audit `billing-audit-q`; Entitlements `billing-entitlements-q` | Core, AuthZ, Audit built; Entitlements to build |
| `billing.events` | `TenantSeatsChanged` | Core `billing-orgm-q`; Audit `billing-audit-q` | Built |
| `billing.events` | `TenantPaymentPastDue` | Core `billing-orgm-q`; Audit `billing-audit-q`; Notification `billing-notification-q` | Core, Audit built |
| `billing.events` | `TenantSubscriptionCancelled` | Core `billing-orgm-q`; AuthZ `billing-authz-q`; Audit `billing-audit-q`; Entitlements `billing-entitlements-q`; Notification `billing-notification-q` | Core, AuthZ, Audit built |
| `billing.events` | `TenantReactivated` (`source=billing`) | Core `billing-orgm-q`; AuthZ `billing-authz-q`; RP `billing-realm-q`; Audit `billing-audit-q`; Entitlements `billing-entitlements-q` | Core, AuthZ, RP, Audit built |
| `billing.events` | `BillingPeriodRolled` | Usage & Metering `billing-usage-q` | To build |
| `entitlement.events` | `TenantEntitlementsChanged` | Audit `entitlement-audit-q`; Usage & Metering `entitlement-usage-q` | **Audit Log has no such queue in its LLD** (CD-21) |
| `usage.events` | `TenantQuotaWarning`, `TenantQuotaExceeded` | Audit `usage-audit-q` (`access_90d`); Notification `usage-notification-q` | Audit built |
| `usage.events` | `TenantQuotaRestored` | Retrieval & Generation `usage-rag-q`; Audit `usage-audit-q`; Notification `usage-notification-q` | To build (new v0.7) |
| `usage.events` | `UsagePeriodClosed` | Billing `usage-billing-q` | To build |
| `iam.tenant.events` | `TenantConverted` | Billing `tenant-billing-q`; Entitlements `tenant-entitlements-q`; Usage `tenant-usage-q` | To build |
| `iam.tenant.events` | `TenantSuspended` | Entitlements `tenant-entitlements-q`; Usage `tenant-usage-q` | To build |
| `iam.tenant.events` | `TenantReactivated` (`source=operator`) | Entitlements `tenant-entitlements-q`; Usage `tenant-usage-q` | To build (new in v0.4) |
| `iam.tenant.events` | `TenantOffboarded` | Billing `tenant-billing-q` | To build |
| `iam.membership.events` | `TenantMembershipsPurged` | Entitlements `membership-entitlements-q`; Usage `membership-usage-q` | To build (CD-25) |
| `iam.membership.events` | `TenantSeatOverageStarted`, `TenantSeatOverageResolved` | Billing `membership-billing-q` | **Queue defined in Core's AsyncAPI, owned by Billing** |
| `iam-catalog-events` | `PlanCatalogChanged` | Entitlements `catalog-entitlements-q` | To build |

### 9.2 Queues

Queues owned by Commercial services (each `+ -dlq`, `maxReceiveCount=5`):

| Queue | Consumer | Topic | Filter (`EventType IN`) |
|---|---|---|---|
| `billing-entitlements-q` | Entitlements | `billing-events` | `TenantPlanChanged`, `TenantSubscriptionCancelled`, `TenantReactivated` |
| `billing-usage-q` | Usage & Metering | `billing-events` | `BillingPeriodRolled` |
| `entitlement-usage-q` | Usage & Metering | `entitlement-events` | `TenantEntitlementsChanged` |
| `usage-billing-q` | Billing | `usage-events` | `UsagePeriodClosed` |
| `tenant-billing-q` | Billing | `iam-tenant-events` | `TenantConverted`, `TenantOffboarded` |
| `tenant-entitlements-q` | Entitlements | `iam-tenant-events` | `TenantConverted`, `TenantSuspended`, `TenantReactivated`, `TenantOffboarded` |
| `tenant-usage-q` | Usage & Metering | `iam-tenant-events` | `TenantConverted`, `TenantSuspended`, `TenantReactivated`, `TenantOffboarded` |
| `membership-billing-q` | Billing | `iam-membership-events` | `TenantSeatOverageStarted`, `TenantSeatOverageResolved` |
| `membership-entitlements-q` | Entitlements | `iam-membership-events` | `TenantMembershipsPurged` |
| `membership-usage-q` | Usage & Metering | `iam-membership-events` | `TenantMembershipsPurged` |
| `catalog-entitlements-q` | Entitlements | `iam-catalog-events` | `PlanCatalogChanged` |

Queues owned by other services on Commercial topics: `billing-orgm-q`, `billing-authz-q`, `billing-realm-q` (IAM, built), `billing-audit-q`, `usage-audit-q`, `entitlement-audit-q` (Audit Log; the last not yet specified), `billing-notification-q`, `usage-notification-q` (Notification), and **`usage-rag-q`** (Retrieval & Generation, filter `TenantQuotaRestored`, new v0.7). The LLM documents name their own queues `iam-rag-tenant-q` / `iam-llm-tenant-q`; under the platform convention those are `tenant-rag-q` and `membership-rag-q` (CD-44).

**Notification queue spelling.** The as-built IAM services name Notification's queues `<topic>-notification-q` (`membership-notification-q`, `tenant-notification-q`, `delegation-notification-q`); the IAM HLD and Realm Provisioner's LLD write `-notif-q`. This domain uses the as-built spelling, renaming v0.3's `billing-notif-q` and `usage-notif-q` (CD-18).

### 9.3 Envelope, Wire Format and Idempotency

All three services publish and consume through `platform-events/v2`, unchanged from the IAM services:

- **Envelope** (CloudEvents-style, Core `EventEnvelopeBase`): `id` (UUID v7), `type`, `subject`, `source`, `tenant_id`, `time`, `specversion`, `dataschema`, `actor`, optional `trace_id`, `correlation_id`, `ip_address`, `user_agent`, and `data`. Cron- or webhook-originated events carry the system actor and `ip_address:"system"` as RP does (RP-EVT-5).
- **SNS message attributes**: `EventType`, `TenantID`, `Source`, `EventID`, `Subject` — filter policies match on `EventType`.
- **`source`** is the producing service's name (CD-17 proposes `commercial-billing`, `commercial-entitlements`, `commercial-usage-metering`).
- **Glue wire format.** Payloads are Glue-framed against the topic's registry (`billing-events`, `entitlement-events`, `usage-events`), validated on publish (`ValidatingCodec`), and registered with `platform-schemagov`; the Glue schema-version header is authoritative, `dataschema` is informational. Core and RP already consume `billing.events` with `GlueDecodeCodec`, so Billing **must** publish Glue-framed.
- **`time` is load-bearing.** Core applies billing and tenant events last-writer-wins on the producer's `time` (EVT-14) with a future-time clamp (EVT-15). Billing stamps `time` when the state change commits — not the Stripe event's creation time, and never a replayed or batched time.
- **Payloads are self-contained snapshots**, not deltas, so out-of-order delivery converges (RP §7.6).
- **Outbox.** Every state change writes `outbox_events` in the same transaction; `outbox.Runner` polls every 500 ms (`OUTBOX_BATCH_SIZE` 50, `OUTBOX_MAX_ATTEMPTS` 5); published rows are pruned after 8 days.
- **Consumer idempotency.** `processed_events` keyed on `(id, consumer)` via `pkg/inbox` `Store.Process`; DLQ forwarding at receive 4 (`WithDLQForwarding`), decode failures go straight to the DLQ.
- **Re-read, don't trust.** Entitlements treats every inbound event as an invalidation trigger and re-reads the owner (§4.1). Usage & Metering re-renders from the Entitlements read API, using the event's `version` only to skip stale renders.
- **Stripe webhooks are not bus events.** Billing receives them over HTTPS, verifies the signature, dedupes on the Stripe event id in `stripe_event_ledger`, and only then writes domain state and outbox rows.
- **AsyncAPI.** Each service ships `api/asyncapi.yaml` (served at `GET /asyncapi`) as its machine-readable contract, like every IAM repo; payload schemas below are indicative until those files exist.

### 9.4 Event Catalog

| Event Type | Producer | Payload `data` (indicative; **bold** = field an IAM consumer reads today) | Purpose |
|---|---|---|---|
| `TenantPlanChanged` | Billing | `{`**`plan`**`, previous_plan, effective_at, billing_ref}` | Paid tier change. Core reads only `plan`; an absent `plan` leaves the old value |
| `TenantSeatsChanged` | Billing | `{`**`licensed_seats`**`}` (required, ≥ 0) | Seat count confirmed; Core applies it unconditionally (SEAT-2) |
| `TenantPaymentPastDue` | Billing | `{invoice_ref, next_retry_at}` | Renewal failed; Core reads no field |
| `TenantSubscriptionCancelled` | Billing | `{cancelled_at, reason}` | Read-only grace begins; Core reads no field (sets `cancelled_at` itself) |
| `TenantReactivated` | Billing | `{`**`source: "billing"`**`, reactivated_at}` | Lapsed tenant settled payment; `source` separates it from RP's operator un-suspend (RP-D13) |
| `BillingPeriodRolled` | Billing | `{period_start, period_end}` | Usage & Metering's period boundary |
| `TenantEntitlementsChanged` | Entitlements | `{cause, changed_keys, version}` | Effective set changed |
| `TenantQuotaWarning` | Usage & Metering | `{resource, used, limit, period_end}` | 80% of a quota |
| `TenantQuotaExceeded` | Usage & Metering | `{resource, used, limit, period_end}` | 100%; enforcement point already refusing; no billing |
| `TenantQuotaRestored` | Usage & Metering | `{resource, limit, period_start, cause (period_rolled\|limit_raised)}` | **New v0.7.** Headroom is back and already rendered; lets suspended generations resume |
| `UsagePeriodClosed` | Usage & Metering | `{period_start, period_end, tokens_total, api_requests_total, limits}` | Period totals for Billing's records |

`tenant_id` rides the envelope, not `data`. Events carry no personal or card data.

### 9.5 Externally-Owned Events Consumed by the Domain

| Event (topic) | Producer | Payload fields used | Commercial consumer and action |
|---|---|---|---|
| `TenantConverted` (`iam.tenant.events`) | Realm Provisioner | `tenant_id, realm, plan, billing_subscription_id, users_migrated, direct_signup` | Billing: confirm saga by `billing_subscription_id`. Entitlements: re-read, emit change. Usage: start a period |
| `TenantSuspended` (`iam.tenant.events`) | Realm Provisioner | `source (billing_lapse\|operator), cancelled_at, suspended_at, reason` | Entitlements: state → `suspended`. Usage: stop rendering limits |
| `TenantReactivated` (`iam.tenant.events`) | Realm Provisioner | `source: operator, reason` | Entitlements: state → `active`. Usage: re-render. Billing: ignore |
| `TenantOffboarded` (`iam.tenant.events`) | Realm Provisioner | `realm, export_s3_key, offboarded_at` | Billing: cancel any live subscription, close the account |
| `TenantMembershipsPurged` (`iam.membership.events`) | Core | `tenant_id` | Entitlements, Usage: tenant-scoped purge, as Group Mapping, Tender ACL, Delegation and Token Service do |
| `TenantSeatOverageStarted` / `Resolved` (`iam.membership.events`) | Core | `licensed_seats, active_users, pending_invitations, overage_since` | Billing: start or cancel the overage grace clock (§8.5.1) |
| `PlanCatalogChanged` (`iam-catalog-events`) | Catalog / Admin Config | `change_type: updated`, plan code | Entitlements: drop the catalog cache, re-read CAT-I2, recompute affected tenants |

`PlanCatalogChanged` is published best-effort after commit with no outbox (Catalog LLD v1.45), so Entitlements also refreshes the catalog on a TTL (proposed 600 s, matching Core's `om:plans`) and compares CAT-I2's per-tier `record_versions`; a missed event delays a change by at most one TTL. Realm Provisioner's own LLD (§7.4) lists only IAM consumers for `TenantConverted`, `TenantSuspended` and `TenantOffboarded`; the Commercial queues subscribe by filter policy and need no RP change, but RP's consumer table should list them (CD-26).

---

## 10. Integration with IAM and Platform Services

### 10.1 IAM Stack

IAM is the largest counterpart of the domain. The table is the complete contract set, checked against each IAM service's LLD and `api/asyncapi.yaml`. "Built" means present in that IAM repo today.

| # | Contract | Direction | IAM side, as built | Status |
|---|---|---|---|---|
| 1 | Trial → paid conversion | Billing → RP **RP-3** `POST /api/v1/internal/tenants/:id/convert` | Billing is the named caller; `Idempotency-Key` required; emits `TenantConverted` with `billing_subscription_id` | Built |
| 2 | Conversion reversal (≤ 7 days) | Billing → RP **RP-4** `POST /api/v1/internal/tenants/:id/revert-conversion` | Billing or operator; `409` past 7 days | Built; trigger is CD-10 |
| 3 | Direct paid provisioning | Signup → Core **I-1**, then RP **RP-2** | Signup pre-allocates `tenant_id`; Billing only charges | Built (CD-9 closed) |
| 4 | Seat pre-check | Billing → Core **I-11** `GET /api/v1/internal/tenants/:id/seat-usage` | Billing is the named caller; short-TTL cached | Built |
| 5 | Downgrade SSO guard | Billing → Core `plan-change-check` | **Not built** (IAM HLD v1.53 only); interim: RP-11 realm read | CD-20 |
| 6 | Plan, status and seat projection | `billing.events` → Core `billing-orgm-q` | Five types; reads only `plan` and `licensed_seats`; EVT-14 recency on `time` | Built |
| 7 | Read-only gate | `billing.events` → AuthZ `billing-authz-q` | Evicts `ae:tenant:{tenant}`; `DENY_TENANT_READ_ONLY` (403) on mutations | Built |
| 8 | Realm re-enable | `billing.events` → RP `billing-realm-q` | `TenantReactivated` only; Keycloak effect only if suspended | Built |
| 9 | Lapse clock | Core I-16 → RP-C3 sweep | Core computes grace (`SUBSCRIPTION_GRACE_DAYS` 30); RP suspends, then offboards after `RETENTION_DAYS` 90 | Built |
| 10 | Seat-overage hand-off | Core → Billing `membership-billing-q` | `TenantSeatOverageStarted/Resolved`; queue defined by Core, owned by Billing | Built on Core's side |
| 11 | Workflow state relay | Core → Workflow `TenantStateChanged` | Re-emits plan and status changes caused by `billing.events` onto `iam.membership.events` | Built |
| 12 | Tenant lifecycle to Commercial | RP → `tenant-billing-q`, `tenant-entitlements-q`, `tenant-usage-q` | Filter-policy subscriptions; RP's LLD does not list them | To build (CD-26) |
| 13 | Tenant purge | Core `TenantMembershipsPurged` → Entitlements, Usage | Pattern used by every IAM data-holding service | To build (CD-25) |
| 14 | Plan catalog | Entitlements → Catalog **CAT-I2**; `PlanCatalogChanged` | Mesh-only `iam-system`; NetworkPolicy admits same namespace only; metered columns missing | CD-16 |
| 15 | Tenant plan context | Entitlements → Core | **No tenant-scoped internal route** (I-8 is per-user, P-1 tenant-facing) | New Core route needed (CD-13) |
| 16 | Commercial audit | Topics → Audit `billing-audit-q`, `usage-audit-q`, `entitlement-audit-q`; operator actions → **AL-5** | `entitlement-audit-q` and commercial `entry_type`s not in Audit's LLD | CD-21 |
| 17 | Boolean overrides | Operator → Core **O-4** `PATCH /api/v1/operator/tenants/:id/feature-flags` | `platform_operator` only; full replacement of the override delta | Built |
| 18 | Network admission | Billing (`billing` ns), Entitlements (`commercial` ns) → IAM `/api/v1/internal/*` | Core and Catalog NetworkPolicies admit **IAM-namespace callers only** | CD-19 |

**Identity on these calls.** Commercial services call IAM internal routes the way IAM services call each other: mesh mTLS, `x-user-id=…00a1` (system principal), `x-tenant-roles=iam-system`, the target `x-tenant-id`, and an `Idempotency-Key` on mutations. How a non-IAM workload is authorised to present the IAM system principal is part of CD-19.

**AuthZ headers.** AuthZ Enrichment keeps injecting `x-plan` and `x-feature-flags` (comma-separated present flags; `read_only` folded in during the cancelled grace) from its own cache; that path never calls this domain.

### 10.2 Model Gateway (Agent Router)

The Model Gateway (IAM HLD §10.9) is the token-quota enforcement point and the token measurement point.

- **Limits in.** Usage & Metering's sync job renders each tenant's effective `llm_token_quota_monthly` into the Gateway's rate-limit configuration, keyed on `x-tenant-id`. The Gateway is not told about overrides; it receives the effective number.
- **Usage out.** The Gateway emits a per-call usage record per inference call; Usage & Metering ingests it. Feed mechanism (access-log or span export with the tenant header, or a Gateway-side callback) is open and must be lossless enough to bill from (§17.2).
- **No reservation.** The Gateway exposes no reservation API; the LLM Service does not pre-check quota with this domain.
- **Spikes inherited from IAM HLD §10.9.** Quota keyed on `x-tenant-id` with the limit chosen per tenant; a monthly window aligned to the billing period; per-tenant entries rendered without a Gateway restart.
- **What a usage record must carry (from the LLM LLD).** `{call_id, tenant_id, task_class, model_profile, backend, tokens_in, tokens_out, timestamp}`, plus the caller's `capability` and `correlation_id` (generation or ingestion run) when present, so the LLM's own `llm_tokens_total{task_class,model_profile,capability}` and Usage & Metering's totals reconcile and Phase 2's per-task-class breakdown needs no new feed.
- **Product.** The IAM HLD (v1.50) adopted Agent Router; the LLM LLD's OQ-54a still lists Bifrost as under consideration. The capabilities this domain needs — per-tenant monthly token limits rendered without restart, a usage feed, `429 quota_exhausted` — are the product's to prove (CD-43).

### 10.3 Ingress Envoy

- Envoy's `rate_limit` filter enforces two limits keyed on `x-tenant-id`: a sustained rate (`api_rate_limit_rps`) and a monthly request budget (`api_request_budget_monthly`), both rendered by Usage & Metering from Entitlements.
- Counters live in Valkey via the global rate-limit service; the monthly counter rolls over at the billing-period boundary (§8.7).
- At exhaustion Envoy returns `429` with `Retry-After` and an upgrade hint. This commercial quota is separate from the per-IP brute-force limits in IAM HLD §11.4.
- Request counts reach Usage & Metering from the rate-limit service; the mechanism is decided with the Gateway feed (§17.2).

### 10.4 Workflow and Tender Services (Capacity Gates)

**Workflow Definition Service**

- **Template gate** as in §8.11: own serializable count, limit from Entitlements, `403 PLAN_QUOTA_EXCEEDED` kept. The change from the hard-coded map is the Workflow team's (CD-27).
- **Tenant-isolated task queue.** At publish the Definition Service writes `task_queue` into the compiled plan: `wf-queue-<tenant_uuid>` for `x-plan=enterprise`, `wf-queue-default` otherwise (LLD "Task Queue Names"). That is a plan grant, so it should come from the catalog (`feature_set.dedicated_workflow_queue`, surfaced in `x-feature-flags`) rather than from the tier name, and a tier change leaves already-published versions on their old queue until re-published (CD-28).
- **Headers.** It reads `x-plan` and `x-feature-flags` from AuthZ Enrichment like every domain service; it never calls Billing.
- **Internal auth.** Workflow services authenticate to each other with a per-callee shared secret in `x-internal-token` plus NetworkPolicy, not IAM's mTLS-plus-system-principal model. For the Definition Service to read Entitlements, the Entitlements internal routes accept mesh mTLS from the `workflow` caller identity (or the Workflow token convention) — CD-29.

**Workflow tenant-state handling (as built)**

- Workflow subscribes to **no** Commercial or `billing.events` topic. The Workflow-Events Consumer — the subsystem's only bus subscriber — reads `membership-workflow-q` and forwards **`TenantStateChanged`** (Core's EVT-16 relay of every billing- or lifecycle-driven `status`/`plan` change) to the Execution Service's `POST /api/v1/internal/events/tenant`, and **`TenantMembershipsPurged`** to its general ingest.
- The Execution Service pauses running instances when a tenant leaves `active` (initiator `tenant_state`), resumes them on reactivation, and terminates non-terminal instances on `TenantMembershipsPurged`. This is the "in-flight workflows paused" step of §8.8, and the reason Billing never notifies Workflow directly.
- Read-only enforcement for a cancelled tenant comes from AuthZ Enrichment (`DENY_TENANT_READ_ONLY`), not from Entitlements; the Definition Service consumes no tenant-state event.

**Tender Service (Tender HLD v0.8)**

- **Concurrent-Tender gate** as in §8.11: Tender's own count at workflow assignment, `tender_limit_reached`, limit from Entitlements. The Tender HLD's principle — "a capacity gate is enforced by the service that owns the entity, against the limit the identity subsystem publishes" — holds with one change: the limit is published by Entitlements, not by IAM's Catalog, because only Entitlements applies per-tenant overrides (CD-33).
- **Edge to add to Tender §14.1.** `Tender → Entitlements · GET /api/v1/internal/tenants/:id/entitlements · concurrent-Tender limit · cached within a bound · fail closed 503 entitlements_unavailable`, replacing the `Tender → plan` row. The Tender Service must be on Entitlements' mTLS caller allow-list — the same onboarding step it already takes for TAC-4, TS-6 and the User Profile signature read.
- **No billing events.** Tender consumes only `TenantMembershipsPurged` and Workflow events; plan and status reach it as `x-plan` / `x-feature-flags` headers and AuthZ policy 6 (read-only).
- **Generation and quotas.** Tender does not call the Model Gateway; generation it triggers is metered there and counts against the tenant's token quota. When the quota is exhausted mid-generation the Gateway refuses with `429 quota_exhausted`, and Tender's relay has no signal for it (its §13.7 open item). `TenantQuotaExceeded` is tenant-level and carries no recipient, so it cannot fill that gap; the generation side surfaces it instead — the LLM LLD's run moves to `suspended` with `run_failure_reason = quota_exhausted` and carries the principal (§10.9), and `TenantQuotaRestored` resumes it (§8.6.1). Routing that event to the browser is the Stream Gateway's and Tender's item.
- **Hosting models.** Tender can be deployed into the tenant's own AWS estate (A92). The commercial consequences are open (CD-34): whether the tenant-hosted Tender's API traffic still passes the platform ingress Envoy (the API-budget enforcement point) and its generation the platform Model Gateway (the token enforcement point); how usage is fed back across estates; and whether tenant hosting is a priced option or plan feature, which the price list (§6.3) does not include.
- **Residency.** Tender makes residency a tenant-visible property; a strict-residency tier, if it becomes a plan feature, would join IAM's open `residency_mode` question (CD-37).

### 10.5 Notification Service

Notification is a shared platform service. This domain emits; Notification renders and sends.

| Notification | Source event | Queue |
|---|---|---|
| Payment failed — update your card | `TenantPaymentPastDue` | `billing-notification-q` |
| Subscription cancelled — reactivation link | `TenantSubscriptionCancelled` | `billing-notification-q` |
| Over seat limit — buy seats or remove users | `TenantSeatOverageStarted` (Core) | `membership-notification-q` (built in Core's AsyncAPI) |
| Approaching quota (80%) | `TenantQuotaWarning` | `usage-notification-q` |
| Quota reached — upgrade prompt | `TenantQuotaExceeded` | `usage-notification-q` |
| Welcome to the paid plan / workspace moved | `TenantConverted` (IAM topic) | `tenant-notification-q` (IAM's) |

Recipients (tenant owner, billing contact, tenant admins) and templates are owned by `hld-notification-service.md`. Invoices and receipts are sent by Stripe or Billing, not Notification, per `hld-billing-service.md`.

### 10.6 Signup Service

The Signup Service is the web team's edge BFF (IAM HLD §10.8). For direct paid signup it pre-allocates the `tenant_id`, calls Billing to authorize and charge with a client-tokenized payment reference, then — as Realm Provisioner and Core implement it — calls Core I-1 and Realm Provisioner RP-2 itself (§8.3). It holds no card data, emits no events and is rate-limited at 3 signups per IP per hour.

### 10.7 Stripe

| Aspect | Design |
|---|---|
| Integration owner | Billing only; no other service holds a Stripe credential or a network route to Stripe |
| Card entry | Stripe-hosted Checkout and customer pages; card tokenized in the browser |
| Confirmation | Asynchronous webhooks (`payment_intent.succeeded`, `invoice.paid`, subscription and invoice lifecycle events); signature verified; deduped on Stripe event id |
| Dunning | Stripe retry schedule (typically 2–3 weeks); Billing maps exhaustion to `cancelled` |
| Reconciliation | Billing compares its ledger with Stripe on a schedule (operator-triggered in Phase 1.5, automated in Phase 2) |
| Regional providers | Phase 3; Stripe remains behind the same Billing boundary |

### 10.8 Tenant Admin UI

The plan-and-limits page calls `GET /api/v1/tenants/:id/entitlements` and the usage meter calls `GET /api/v1/tenants/:id/usage`, both through the ingress with `tenant_owner` / `tenant_admin` gating and `x-tenant-id == :id`. Plan, seat and payment-method changes go to Billing, which redirects to Stripe-hosted pages where card data is involved. The UI's usage figures are informational and may lag the enforcement points by the ingest delay.

---

### 10.9 LLM Subsystem

**Quota.** Enforced by the Model Gateway at dispatch and nowhere else (LLM LLD LD-13). The Retrieval & Generation Service neither pre-checks nor reserves, and does not report tokens itself; Usage & Metering takes them from the Gateway (§10.2). The LLM HLD's `llm_gateway` token ledger, reservations and "Gateway owns the ledger until Usage & Metering exists" are superseded (§17.6). The LLD's "Billing Service eventually" for metering is corrected to Usage & Metering: Billing never prices tokens.

**What counts against a tenant's quota (proposed, CD-40).** Every Gateway call made on a tenant's behalf counts — `draft`, `extract`, `judge` (verification, which roughly doubles generation cost at tier 3), `embed` and `rerank` on tenant documents and queries, and both refiners — because the Gateway measures them all and a partial count cannot be reconciled. Two exceptions: platform-owned **reference collections** (platform tenant sentinel) and **platform-initiated re-index campaigns** (a model change the tenant did not ask for) are attributed to the platform, not the tenant. A client disconnect after dispatch still consumes quota (LLD LD-18, OQ-18): tokens were spent.

**Tenant state (as the LLD implements it, LD-46).** Serves `trial`, `active` and `past_due`; on `cancelled` serves retrieval and refuses generation (`read_only` in `x-feature-flags`); freezes the corpus on `suspended` and `trial_expired` (from `TenantStateChanged`); purges every store on `TenantOffboarded`. That matches §6.4. Its purge trigger differs from the IAM pattern (`TenantMembershipsPurged`) — CD-25 / CD-44.

**Plan inputs.** `x-plan` selects the model allow-list and eligibility; `x-feature-flags` carries `read_only` and the rollout flags `llm.refiner.query` / `llm.refiner.instruction`. Because `x-feature-flags` is the catalog baseline merged with Core's overrides, those rollout flags must be defined in Catalog's `feature_set` for every tier or they never reach the service (CD-45).

**Asynchronous runs** carry `plan` and `residency_mode` in workflow input, snapshotted at start; a plan change mid-run does not change the model allow-list for that run, while the token limit (keyed on tenant at the Gateway) changes at once. Acceptable; recorded so nobody expects otherwise.

**Workflow admission.** The LLD records (OQ-79) that the Workflow engine instantiates only for `active` or `trial` (`409 TENANT_NOT_ACTIVE`), refusing `past_due` tenants this domain and IAM give full access. This domain's position: `past_due` is full access everywhere, including workflow instantiation (CD-42).

## 11. Security

### 11.1 PCI-DSS Scope Containment

- **PCI-DSS scope is confined to Billing.** Card entry stays on Stripe-hosted pages. No PAN or CVV reaches Billing, the Signup Service, Entitlements, Usage & Metering or any log, and no commercial service other than Billing talks to Stripe (SAQ A style, `hld-billing-service.md` §10).
- Billing runs in its own `billing` namespace with its own access and network policy, its own database, and its own deployment pipeline permissions, so a change to Entitlements or Usage & Metering never touches the PCI-adjacent boundary.
- Billing's logs are scrubbed of Stripe secrets and webhook signatures; card brand and last four digits, if shown, come from Stripe at read time.

### 11.2 Network Security

- Service-to-service traffic is mesh mTLS, as across the platform.
- **IAM admission (CD-19).** Core's and Catalog's NetworkPolicies admit `/api/v1/internal/*` callers from the IAM namespace only (Core LLD §10.2, Catalog chart). Billing (I-11, and RP-3/RP-4 on Realm Provisioner) and Entitlements (CAT-I2, the new Core plan-context route) need explicit ingress rules from the `billing` and `commercial` namespaces, narrowed by pod selector to the calling service account. Until those rules ship, the calls are blocked.
- **SQS queue policies** on every Commercial-owned queue accept messages only from the subscribed topic's ARN (`aws:SourceArn`), as Core's AsyncAPI requires of every subscriber.
- **`billing` namespace**: ingress only from the ingress Envoy (tenant-facing routes), the Signup Service, Stripe webhook source ranges via the edge, and in-mesh callers on internal routes; egress only to Stripe through the NAT allowlist, the event bus, its RDS database, Org & Membership and Realm Provisioner.
- **`commercial` namespace**: no public listener except the tenant-admin routes through the ingress Envoy; egress to Org & Membership, RDS, Valkey, the event bus, and the Model Gateway and Envoy rate-limit configuration endpoints.
- The Model Gateway authenticates to Usage & Metering by mTLS caller identity; an authorization policy admits only the Gateway and the ingress rate-limit service to the ingest endpoint.
- The Stripe webhook endpoint is the only unauthenticated inbound route in the domain; it is protected by signature verification, replay window and a narrow route at the ingress.

### 11.3 Secrets Management

Secrets live in OpenBao and reach pods through the External Secrets Operator, never in env vars, images or git (IAM HLD §11.2):

- Stripe secret API key and webhook signing secret — Billing only, with a stated rotation period.
- RDS credentials per service, rotated quarterly.
- Credentials for the Model Gateway and Envoy rate-limit configuration API — Usage & Metering only.

### 11.4 Internal and Operator Endpoints

- `/api/v1/internal/*` routes are mesh-only and never exposed through the ingress; the system principal (`…00a1`) is accepted only there (IAM AUTH-5).
- `/api/v1/operator/*` routes require `platform_operator` in `x-tenant-roles`, re-checked in the handler before any database access (IAM AUTH-6 / OP-6 pattern).
- Operator-only endpoints (overrides, adjustments, refunds, reconciliation, the operator conversion stub) are role-gated to operator principals, require a `reason`, and are audit-logged with actor and target.
- Tenant-facing routes check `x-tenant-roles` (`tenant_owner` for plan, seat and payment changes; `tenant_owner` or `tenant_admin` for read pages) and `x-tenant-id == :id`.
- The per-tenant automation principal (IAM HLD §11.7) carries no tenant role and cannot change a plan or seat count.

### 11.5 Data Protection

- Entitlements and Usage & Metering store no personal or card data. Usage records carry no prompt or response content and no user identifier.
- Billing holds billing-contact name, email and address as needed for invoices; these are subject to the platform's GDPR handling and to financial-record retention (§13.3).

### 11.6 Audit and Anomaly Triggers

**Operator actions are audited through Audit Log's AL-5 direct-write ingest** (`POST /api/v1/internal/audit-entries`), the way Catalog audits CAT-5: a `pending_audit_entries` row written in the same transaction as the override, adjustment or refund, delivered by an in-pod drainer with a deterministic `Idempotency-Key`. Retention is derived by Audit Log from the `entry_type` (`config.*` and billing lifecycle → `security_3y`); the commercial `entry_type`s must be added to Audit's taxonomy (CD-21).

Asynchronous review triggers (Grafana Alerting → Grafana OnCall):

- Override set to unlimited (`null`) or above a configured multiple of the plan default.
- More than N overrides changed by one operator in a short window.
- Stripe webhook signature failures above a low threshold.
- A refund or adjustment above a configured amount.
- `TenantQuotaExceeded` for a tenant whose rendered limit differs from the Entitlements `version` (limit drift, §12).

---

## 12. Observability

### 12.1 Distributed Tracing

OTel Go SDK in every service with W3C Trace Context end to end. Traces that matter for the domain:

```
trace: conversion saga
  - billing.webhook.receive            (Stripe payment_intent.succeeded)
    - billing.ledger.insert
    - billing.saga.start
      - realm_provisioner.convert      (HTTP, mesh)
  ... async ...
  - billing.consume TenantConverted    (linked span)
    - billing.saga.confirm

trace: limit propagation
  - entitlements.consume TenantPlanChanged
    - org_membership.plan_context      (HTTP)
    - entitlements.recompute           (version 41 → 42)
    - outbox.publish TenantEntitlementsChanged
  - usage.consume TenantEntitlementsChanged   (linked span)
    - entitlements.get                 (HTTP)
    - render.model_gateway
    - render.envoy_rate_limit
```

Async hops use span links carried in the event envelope. Tempo retention follows the platform (14 days hot).

### 12.2 Metrics

Names follow the **IAM Platform Observability Standard** the IAM services enforce in CI: Tier 1 `platform_*` (from the central registry in `platform-gincommon`; the HTTP, SQS/SNS, outbox and DB-pool series are emitted by the libraries themselves), Tier 2 a domain prefix — **`commercial_*`** here, mirroring IAM's `iam_*` — and Tier 3 a service prefix (`commercial_billing_*`, `commercial_entitlements_*`, `commercial_usage_metering_*`). Every series carries the const labels `domain=commercial`, `service`, `environment`, injected by gincommon. Each repo keeps a generated `docs/observability/metric-registry.md`. The names below are indicative and shown with their Tier 3 prefix.

**Billing**
- `commercial_billing_webhooks_total{type, outcome}` and `commercial_billing_webhook_signature_failures_total`
- `commercial_billing_conversion_saga_duration_seconds` (Stripe confirmation → `TenantConverted`)
- `commercial_billing_sagas_in_flight{state}`
- `commercial_billing_subscriptions{status, plan}`

**Entitlements**
- `commercial_entitlements_read_latency_seconds{endpoint}` and `commercial_entitlements_cache_hit_ratio`
- `commercial_entitlements_check_total{resource, allowed}`
- `commercial_entitlements_changes_total{cause}`
- `commercial_entitlements_overrides_active{key}`

**Usage & Metering**
- `commercial_usage_metering_ingest_records_total{source}` and `commercial_usage_metering_ingest_duplicates_total`
- `commercial_usage_metering_ingest_lag_seconds`
- `commercial_usage_metering_limit_render_latency_seconds{target}` (event → rendered)
- `commercial_usage_metering_limit_version_drift{target}` (tenants whose rendered `version` trails Entitlements)
- `commercial_usage_metering_quota_events_total{type, resource}`
- `commercial_usage_metering_periods_overdue` (tenants whose period should have closed)

**Shared**
- `platform_queue_depth{queue}`, `platform_dlq_depth{queue}`, `platform_dlq_messages_total`, `platform_outbox_pending_events` and `platform_event_propagation_seconds` — emitted by `platform-events` for every queue in §9.2, no service code

Tenant id goes on spans and logs, not metric labels; plan tier is a safe label (IAM HLD §12.2).

### 12.3 Logging

Structured `slog` JSON to Loki with `trace_id`, `tenant_id`, `request_id`, and `actor_id` on operator actions. Billing redacts Stripe secrets, webhook signatures and any payment-method detail beyond the Stripe id. Usage logs never include prompt or response content.

### 12.4 Dashboards and SLO Alerts

Grafana "Commercial" folder:

- **Plan-change latency**: Stripe webhook → both enforcement points re-rendered.
- **Limit freshness**: rendered version versus Entitlements `version`, per enforcement point.
- **Event lag per queue** for every queue in §9.2, with DLQ depth.
- **Period rollover health**: tenants whose period is overdue to close.
- **Conversion funnel health**: sagas started, confirmed, stuck.
- **Quota activity**: warnings and exceeded events per day by resource and plan.

Defined alert rules:

- Webhook-to-conversion > 30 minutes for any tenant → SEV-2.
- Limit propagation > 60 seconds p99 over 15 minutes → SEV-2.
- Entitlements availability < 99.5% over 10 minutes → SEV-2 (consumers are caching; not SEV-1).
- Any commercial DLQ depth > 0 → SEV-3.
- Any tenant period overdue to close by more than one hour → SEV-3.
- Stripe webhook signature failures above threshold → SEV-2 (possible spoofing).

---

## 13. Disaster Recovery and Compliance

### 13.1 RTO/RPO

Proposed targets, aligned with the IAM HLD §13.1 data tier; confirm in each service HLD.

| Component | RTO | RPO | Notes |
|---|---|---|---|
| Billing | 30 minutes | 5 minutes | Stripe is the external record of payments; missed webhooks are replayed from Stripe and reconciled |
| Entitlements | 15 minutes | 5 minutes | Snapshots rebuildable from plan catalog, plan context and overrides; overrides are the only unrecoverable data |
| Usage & Metering | 30 minutes | 5 minutes | Enforcement continues from last-rendered limits; ingest backlog drains from SQS |
| RDS databases | 15 minutes (Multi-AZ failover) | 5 minutes | As IAM HLD §13.1 |
| Valkey caches | 10 minutes | N/A | Rebuild from sources |

The enforcement points keep working through any outage of this domain because they hold their own rendered configuration and counters.

### 13.2 Backup Strategy

- RDS automated daily snapshots (30-day retention) and PITR (35-day window), as on IAM.
- Billing: Stripe is the second record; a reconciliation run after any restore closes gaps by replaying Stripe events from the restore point.
- Usage & Metering: period totals are backed up with the database; raw usage beyond the hot window may be archived to S3 per its HLD.
- DR drill: restore each commercial database in a sandbox, replay Stripe events for Billing, rebuild Entitlements snapshots, verify a limit change reaches both enforcement points.

### 13.3 Compliance

- **PCI-DSS**: SAQ A posture, confined to Billing (§11.1).
- **Financial records**: invoices, payments, adjustments and usage period totals are financial records retained per the finance policy and jurisdiction; the retention period is set in `hld-billing-service.md` and confirmed with finance and legal *(open, §17.2)*.
- **Audit**: every commercial event reaches Audit Log. Audit's tiers (Audit LLD §15.2) place billing and tenant lifecycle and `config.*` entries (overrides, adjustments) in **`security_3y`** and quota warnings in **`access_90d`**; neither is plan-dependent. Operator actions carry actor and reason.
- **GDPR**: on tenant offboarding, Usage & Metering purges raw usage; Billing keeps financial records required by law with PII minimised; Entitlements drops overrides and snapshots after the retention window.
- **Data residency**: all commercial data pinned to the active region (Mumbai today, UAE later), as IAM HLD §13.3. Stripe is an external processor; its data location is a contractual matter recorded in the Billing HLD.

---

## 14. Capacity and Sizing

### 14.1 MVP Workload Profile

Derived from the IAM HLD §14.1 operating point (50 tenants, 5,000 users):

| Metric | Value |
|---|---|
| Tenants (MVP) | 50 |
| Authenticated API requests per second (metered at Envoy) | 300 |
| LLM invocations per day | 500, each producing several Gateway calls across task classes |
| Gateway usage records per day | Low thousands *(confirm with the LLM subsystem)* |
| Entitlement reads | Dominated by capacity gates and limit rendering; low tens per second at peak, mostly cache hits |
| Entitlement changes per day | Tens (plan changes, overrides, lifecycle) |
| Stripe webhooks per day | Low hundreds |
| Period rollovers per day | ~1/30 of tenants on monthly plans |

### 14.2 Compute Sizing

| Service | Instance | Replicas | Notes |
|---|---|---|---|
| Billing | `t3.small` | 2 | Low volume; webhook bursts at renewal times |
| Entitlements | `t3.small` | 2 | Read-mostly, Valkey-cached (as sized in IAM HLD v1.52) |
| Usage & Metering | `t3.medium` | 2 (HPA on ingest lag) | Ingest-heavy; sync job is a singleton worker with leader election |

Indicative; final sizing in each service's HLD or LLD. The IAM HLD §14.2 and §15.1 tables gain a `commercial` row and the Entitlements line moves from the IAM stack here.

### 14.3 Data Tier Sizing

- **RDS**: shares the platform instance at MVP; three small logical databases. `usage_events` is the only table with material growth and is partitioned by period.
- **Valkey**: Entitlements read cache (one entry per tenant) is negligible; the enforcement-point counters belong to the Gateway and Envoy rate-limit service sizing.

### 14.4 Cost Estimate

Incremental compute for the three services is small against the IAM HLD §14.4 lines (indicative: under $300 per month at MVP). Stripe fees are a cost of revenue, not infrastructure. Foundation-model spend is outside this estimate; this domain makes it measurable per tenant.

---

## 15. Deployment and CI/CD

### 15.1 EKS Topology

The domain runs in the platform EKS cluster in Mumbai `ap-south-1` across three AZs (IAM HLD §15.1).

| Namespace | Services | Reason |
|---|---|---|
| `billing` | Billing | PCI scope containment and separate access and network policy |
| `commercial` | Entitlements, Usage & Metering | One owning team, no card data, same operational profile |

Neither is in the `iam` namespace (IAM HLD §10.7). Two replicas minimum each, with PodDisruptionBudgets. Production runs in the separate prod cluster, as for IAM.

Each chart follows the IAM service charts: `HTTPRoute` and `SecurityPolicy` for the Envoy Gateway (`envoy-gateway-system`), `NetworkPolicy` admitting the gateway, the `monitoring` namespace on metrics port 9090, and named in-mesh callers; `ServiceMonitor`, `PrometheusRule`, HPA, PDB, a migrate `Job`, and `CronJob`s (rollover, override expiry, reconciliation) that push their metrics to the Pushgateway.

### 15.2 Repository Organization

One repository per service, following the platform policy:

```
Service Repositories
├── BCBP-SOLUTIONS-FZC-LLC/commercial-billing
├── BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements
└── BCBP-SOLUTIONS-FZC-LLC/commercial-usage-metering

Shared libraries consumed (platform-wide, IAM HLD §15.4)
├── platform-gincommon v1.6.0
├── platform-events/v2 v2.1.0
├── platform-pgcommon/v2 v2.0.x
├── platform-schemagov        # Glue registration and schema checks
└── platform-audit            # AL-5 client for operator-action audit

Documentation
└── iam-platform-docs          # this HLD, service HLDs, ADRs (or a commercial docs repo — CD-3a)
```

Commercial services never import `iam-keycloakclient`. Repo name = service name = envelope `source` = Tier 3 metric prefix stem (CD-17); v0.3's `billing-service` becomes `commercial-billing`.

### 15.3 Per-Service Repository Layout

Each repository follows the Clean Architecture layout in IAM HLD §15.3 unchanged, with these adapter variations:

| Service | Inbound adapters | Outbound adapters |
|---|---|---|
| Billing | `http` (tenant, internal, operator routes), `webhook` (Stripe), `consumer` (`tenant-billing-q`, `usage-billing-q`) | `postgres`, `eventbus`, `stripe`, `iamclient` (Realm Provisioner, Org & Membership) |
| Entitlements | `http` (internal, tenant, operator routes), `consumer` (`billing-entitlements-q`, `tenant-entitlements-q`), `scheduler` (override expiry, catalog refresh) | `postgres`, `valkey`, `eventbus`, `iamclient` (Org & Membership) |
| Usage & Metering | `http` (usage API, ingest), `consumer` (`entitlement-usage-q`, `billing-usage-q`, `tenant-usage-q`), `scheduler` (sync, reconciliation) | `postgres`, `valkey`, `eventbus`, `entitlementsclient`, `ratelimitconfig` (Model Gateway, Envoy) |

### 15.4 CI/CD

The four-workflow pipeline of IAM HLD §15.5 applies unchanged (CI on PR; CD to dev on `main`, staging on `rc-*`, prod on `v*` with a required reviewer; Argo Rollouts canary in prod). Differences:

- **AWS OIDC trust**: a separate deploy role per namespace — `github-actions-billing-deploy` trusting `repo:BCBP-SOLUTIONS-FZC-LLC/commercial-billing:*`, and `github-actions-commercial-deploy` trusting `repo:BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements:*` and `…/commercial-usage-metering:*` — so the `commercial` pipelines cannot deploy into `billing`.
- **Billing production deploys** require a second reviewer from the PCI owner group.
- **CI services**: as the IAM repos — testcontainers Postgres, Valkey (`miniredis` in e2e), and **floci** for SNS/SQS/Glue (IAM migrated from LocalStack); Billing adds `stripe-mock`, Usage & Metering a stub rate-limit configuration API. CI gates: `go-arch-lint`, metric-name validation, `schema-check` of `api/asyncapi.yaml` against the Glue definitions, Swagger drift, and a coverage floor.
- **Canary analysis**: Billing on webhook success rate and saga latency; Entitlements on read p99 and error rate; Usage & Metering on ingest lag and render latency.

### 15.5 Database Migrations

`golang-migrate` per service as Helm pre-install / pre-upgrade jobs; backward-compatible two-release migrations only (IAM HLD §15.6). Migrations on the `billing` database go through the stricter `production-data-migrations` environment.

### 15.6 Environment Promotion

As IAM HLD §15.7. Dev and staging Billing use Stripe **test mode** keys; only production holds live keys. Staging mirrors production data with PII scrubbed and no Stripe live identifiers.

---
## 16. Build Roadmap

### Phasing by service

| Phase | Entitlements | Billing | Usage & Metering |
|---|---|---|---|
| **1 (MVP)** | Read model over `plans`, numeric overrides, `entitlement.events` (IAM roadmap week 7) | Operator-driven conversion stub; manual invoices outside the product | Envoy plan-based rate limiting as gateway configuration only |
| **1.5** | Serves limits to the Gateway sync and capacity gates | Stripe Checkout, webhooks, saga, direct signup, plan and seat changes, dunning, `TenantSeatsChanged`, `BillingPeriodRolled` | Minimal: token ingest, period totals, limit sync, 80% and 100% events, usage API, period close |
| **2** | Custom-deal tooling and override expiry polish | Customer portal depth, tax automation, sales-led invoicing | Reconciliation automation, per-task-class breakdown |
| **3** | — | Regional payment methods | Additional metered resources if the plan matrix adds them |

### Phase 1 — MVP

- Entitlements is built in IAM roadmap **week 7**, after Org & Membership and the `plans` table exist (IAM HLD §16).
- Billing ships as a thin operator stub: an operator marks a tenant converted and Billing drives Realm Provisioner `convert`. The IAM-side conversion is identical to the Stripe path.
- Envoy plan-based rate limiting is gateway configuration; no Usage & Metering service yet.

### Phase 1.5 — Self-serve commerce

- Stripe integration end to end, including direct paid signup.
- Minimal Usage & Metering, landing with the Model Gateway's token quota (IAM HLD §16 Model Gateway sequence step 3).
- The eleven Commercial-owned queues in §9.2, the IAM-side changes in §10.1 rows 5, 12–16 and 18, and the IAM HLD corrections in §17.3.

### Phase 2 and 3

As in the table above. Regional payment methods follow the regional expansion in IAM HLD §16 Phase 3.

**Capacity risk.** Phase 1 carries Entitlements in the same week-7 slot as the Audit Log service, and the IAM roadmap has no agreed extension. This is unchanged from the v1.52 note in the IAM HLD; moving the service to a commercial team (CD-4) is the way to relieve it, or the numeric-override API is descoped to Phase 1.5 (CD-7).

---

## 17. Open Decisions

The domain boundary, the four-concern model and the event topology are settled. The items in §17.2 are open; none blocks the Entitlements LLD from starting except CD-5's naming, which is already applied.

### 17.1 Resolved Decisions

**Commercial domain established** — resolved October 2026 (IAM HLD v1.53). Billing, Entitlements and Usage & Metering form one domain with this HLD as parent. IAM is again an eight-service stack.

**Entitlements is commercial, not IAM** — resolved (IAM HLD v1.53). The service stays in the MVP with unchanged behaviour. Topic renamed `iam.entitlement.events` → `entitlement.events`; LLD renamed `commercial-lld-entitlements-service.md`.

**Entitlements is a thin read model** — resolved (IAM HLD v1.52). Org & Membership stays system of record for the plan catalog and tenant plan state; AuthZ Enrichment keeps injecting `x-plan` and `x-feature-flags`; Entitlements owns only effective numeric limits and numeric overrides, off the hot path.

**Payment provider — Stripe** — resolved May 2026. Conversion is event-driven on the verified webhook, never on client submission.

**No metered overage** — resolved May 2026. Hard stop at 100% on all plans; `UsagePeriodClosed` is for records only. The v1.52 IAM line "`TenantQuotaExceeded` for overage billing" was wrong and is removed.

**Token quota enforced at the Model Gateway** — resolved (IAM HLD v1.50). The LLM Service does not pre-check quota; Usage & Metering ingests the Gateway's per-call usage and is the system of record for period totals.

**Seats are per-seat-billed with a hard cap** — resolved May 2026. `licensed_seats` is a Billing projection; IAM never rejects it; Org & Membership enforces the cap at invitation.

**Direct-signup provisioning caller (CD-9)** — resolved October 2026 (v0.4), from the as-built IAM services. The Signup Service pre-allocates the `tenant_id`, has Billing charge, then calls Core I-1 and Realm Provisioner RP-2 itself (RP LLD §5.3 RP-2 caller "Signup Service", register RP-6; Core §8.1b). Billing never calls RP-2; it confirms its saga on `TenantConverted(direct_signup=true)` by `billing_subscription_id` (§8.3). The v0.1–v0.3 diagram edge Billing → `provision-direct` is removed.

**Entitlements LLD name (CD-5)** — confirmed October 2026 (v0.9). The Entitlements Service LLD is **`commercial-lld-entitlements-service.md`**, replacing `iam-lld-entitlements-service.md` (the IAM HLD v1.52 name), in line with the service moving to the Commercial domain and the `commercial-*` naming (CD-3, CD-17). IAM HLD v1.53 §17.2 already uses the new name. Every reference in this document uses it; the LLD itself is still to be written, and where it is stored follows CD-3a.

**Domain name and namespace (CD-3)** — confirmed October 2026 (v0.8). The domain is **Commercial**, and **Entitlements and Usage & Metering share the `commercial` Kubernetes namespace** (§15.1). Billing stays in its own `billing` namespace for PCI scope containment. What follows from it is already in this document: the `commercial` deploy role, the NetworkPolicy rules IAM must add for the `commercial` namespace (CD-19), the `commercial_*` metric tier, and the `commercial-*` repository names (CD-17). Where the documents live is CD-3a.

**Token quota is dispatch-only; `TenantQuotaRestored` added** — decided October 2026 (v0.7). This domain follows the LLM LLD (LD-13) and IAM HLD v1.50: the Model Gateway enforces at dispatch with no reservation, and Usage & Metering is the system of record for totals. Usage & Metering emits `TenantQuotaRestored` once headroom is back and rendered, so quota-suspended generations resume without a manual call.

**Concurrent-Tender gate stays in the Tender Service; `entitlements/check` deferred** — decided October 2026 (v0.6). The Tender HLD places the gate with the entity owner (§6.2, A102), counted at workflow assignment and never at intake, which matches the template gate. Both gates now read only the limit, so the check endpoint has no caller and is deferred. The limit's source moves from Catalog `plans.tender_limit` to the Entitlements effective set (CD-33).

**Workflow template gate stays in the Definition Service** — decided October 2026 (v0.5). The count and insert must be atomic, and only the Definition Service can do that in its own serializable transaction. Entitlements supplies the limit; the Definition Service keeps the gate and its `403 PLAN_QUOTA_EXCEEDED` contract. `entitlements/check` remains for gates that cannot count atomically.

**Workflow receives tenant state only through Core's relay** — confirmed October 2026 (v0.5). The Workflow-Events Consumer subscribes to `membership-workflow-q` and routes `TenantStateChanged` and `TenantMembershipsPurged` to Execution; no Workflow queue is added on a Commercial topic.

**Align to the as-built IAM services** — resolved October 2026 (v0.4). Where the IAM HLD v1.53 and an IAM service's LLD or AsyncAPI differ, this domain follows the as-built service and raises the difference against the IAM HLD (§17.3).

**Plan catalog ownership (CD-1)** — decided October 2026 (v0.3). The `plans` catalog (grants) **stays in IAM, with the Catalog / Admin Config Service (`iam-catalog-admin`)**, and does not move to Entitlements. The v0.1/v0.2 premise was stale: `plans` is no longer in Org & Membership. It was extracted under ADR-0007 Wave 1 into Catalog / Admin Config, which is now its sole system of record (Catalog LLD v1.46 §4.7). Org & Membership, Group Mapping and Audit Log read it through `GET /api/v1/internal/plans` (CAT-I2) and cache it. Reasons:
- **The clean end state CD-1 wanted already exists.** The catalog sits in a small, tenant-free, operator-owned service and is out of Org & Membership. Moving it again would only change which team owns the table.
- **It has three consumers besides Entitlements.** Org & Membership merges it into `feature_flags` for `x-feature-flags`, Audit Log reads `audit_query_window_days`, and Group Mapping uses the same service for departments. Moving it into Entitlements would put a commercial service on the path to IAM's boolean-flag computation, which breaks the rule in §4.4 that IAM never calls this domain synchronously.
- **The split matches the four-concern model.** Grants are a static per-tier catalog, the same for every tenant. Entitlements owns what changes per tenant (overrides, effective set, state). Catalog already refuses tenant data and price, so neither side carries the other's concern.
- **The refresh question is answered.** Catalog publishes `PlanCatalogChanged` on `iam-catalog-events` after every CAT-5 write (code and AsyncAPI v1.45), which closes CD-13(b).

Consequences: Entitlements reads the catalog from Catalog / Admin Config, not from Org & Membership. A new queue, `catalog-entitlements-q`, invalidates its cache, with a TTL backstop because the event has no outbox. `GET /internal/plans` on Entitlements stays a cached pass-through and never becomes a source. The catalog changes Entitlements needs are CD-16.

**Downgrade SSO guard at the Billing boundary** — resolved (IAM HLD v1.53). Billing checks before accepting a downgrade and refuses with `409`; IAM never rejects a confirmed `TenantPlanChanged`. The Core endpoint is not built yet (CD-20).

**Seat and period events** — resolved (IAM HLD v1.53). `TenantSeatsChanged`, `BillingPeriodRolled` and `UsagePeriodClosed` added (§9.4).

### 17.2 Inputs Required Before / During LLD

Re-checked in v0.10 against v0.9: every item below is still open and still needs an answer from outside this document. Items that were resolved, merged or no longer a Commercial input were removed (listed after the tables). Items are grouped by what they block; numbers are kept so references elsewhere stay valid.

**Blocking — Commercial cannot ship without these**

| # | Item | Owner | Notes |
|---|---|---|---|
| CD-13 | **Tenant plan-context read from Org & Membership.** Core has no tenant-scoped internal read (I-8 is per-user, P-1 is tenant-facing), so Entitlements cannot re-read a tenant's plan, status, seats and overrides. Proposed: `GET /api/v1/internal/tenants/:id/plan-context` returning `{plan, status, licensed_seats, feature_flags, record_version}` from the `om:tenant` cache | Core owner + Entitlements LLD author | **Blocks** Entitlements' re-read on every event. Narrowed in v0.10: the catalog refresh closed with CD-1, the Workflow and Tender gate switch moved to CD-27 and CD-33 |
| CD-16 | **Catalog changes needed for Entitlements (from CD-1).** (a) The shipped `plans` table has no metered-quota columns: add `llm_token_quota_monthly`, `api_request_budget_monthly` (`bigint`, `NULL` = unlimited) and `api_rate_limit_rps` (`int NOT NULL`) through CAT-5/CAT-I2, as IAM HLD §6.6/§7.3 already list them. Until then Entitlements has no baseline for the three metered limits. (b) Name alignment: Catalog's and the Tender HLD's `tender_limit` is this domain's `concurrent_tender_limit`; pick one name or map it in the Entitlements LLD. (c) Seed drift against IAM HLD §6.6: Catalog seeds `tender_limit` 10 / 100 (HLD 25 / 250), `trial_duration_days` 30 for Starter (HLD 14), and `sso_enabled=false` for Pro (HLD ✓). These are operator-editable data, so correct them by CAT-5 before launch rather than by migration. (d) Catalog LLD §7.2 still says CAT-5 publishes no event; the v1.45 code and AsyncAPI publish `PlanCatalogChanged` — fix the LLD text | Catalog / Admin Config owner + Entitlements LLD author | **New in v0.3.** (a) blocks Entitlements serving metered limits; Catalog admission is CD-19; (c) is a pre-launch data fix |
| CD-19 | **IAM network admission for Commercial callers.** Core and Catalog admit internal callers from the IAM namespace only. Needed: ingress rules from `billing` (to Core I-11, RP-3, RP-4) and `commercial` (to Catalog CAT-I2, Core plan-context), and a decision on how a non-IAM workload is authorised to present the `iam-system` principal (or a distinct `commercial-system` principal accepted on those routes) | IAM platform + domain owner | **New v0.4. Blocks** every Commercial → IAM call |
| CD-20 | **`plan-change-check` not built.** IAM HLD v1.53 specifies it on Core; Core's internal catalogue ends at I-16. Interim guard in Billing via RP-11 realm read | Core owner + Billing | **New v0.4.** Blocks the server-side SSO downgrade guard |
| CD-29 | **Service-auth convention between Workflow and Commercial.** Workflow uses a per-callee `x-internal-token` shared secret; IAM and this domain use mesh mTLS with the system principal. Decide which the Definition Service presents to Entitlements, and add the `workflow` namespace to Entitlements' NetworkPolicy | Platform + Workflow team + domain owner | **New v0.5.** Blocks the Definition Service's limit read |

**Decisions for the Commercial domain, Product or Finance**

| # | Item | Owner | Notes |
|---|---|---|---|
| CD-2 | **Boolean versus numeric override split.** Boolean overrides stay in `tenants.feature_flags`; numeric overrides live in Entitlements. Consolidate in Entitlements, or keep the split? Also pin the meaning of a `NULL` plan limit so a custom tenant without an override is not silently unlimited | Domain owner | Carried over from IAM HLD §17.2 |
| CD-3a | **Where Commercial documents live.** CD-3's name and namespace are resolved (§17.1); the documents' home — `iam-platform-docs` or a Commercial docs repository — is not | Platform | Narrowed from CD-3 in v0.8 |
| CD-4 | **Owning team.** One commercial team across all three services is proposed; no team is named in any current document | Engineering management | Resolves B-12, UM-5 and the Entitlements ownership together |
| CD-6 | **Trial entitlements.** What a trial tenant is entitled to, how a mid-period conversion changes the period and quotas, and whether `TrialExpired` should reach Entitlements | Product + Entitlements + Usage | Same question as UM-7; decide once |
| CD-7 | **Phase 1 capacity.** Entitlements is an MVP deliverable sharing the IAM roadmap's week-7 slot with the Audit Log service, in a 10-week, 3-engineer plan with no agreed extension | Engineering management | See §16; re-baseline at week 5 or descope the override API to Phase 1.5 |
| CD-10 | **Conversion reversal trigger.** Realm Provisioner RP-4 `revert-conversion` (≤ 7 days) names Billing as a caller; which Stripe dispute or fraud signal triggers it, and whether automatically, is unspecified | Billing + IAM | **New in v0.2** |
| CD-14 | **Financial-record retention** for invoices, payments and usage period totals, per jurisdiction | Finance + Legal + Billing | §13.3 |
| CD-17 | **Service names and envelope `source`.** IAM's convention is repo name = service name = `source` = metric prefix. Proposed: `commercial-billing`, `commercial-entitlements`, `commercial-usage-metering`. Core's AsyncAPI currently documents Billing's `source` as `"iam-billing"`, and Audit Log's integration fixtures use `"billing"` and `"usage-metering"` | Domain owner + Core + Audit Log owners | **New v0.4. Proposed.** Update Core's AsyncAPI descriptions and Audit's fixtures to the chosen names |
| CD-22 | **Seat-overage enforcement policy.** Core hands Billing `TenantSeatOverageStarted` and a 30-day grace (`SEAT_OVERAGE_GRACE_DAYS`); Billing must decide the post-grace action (bill extra seats at renewal, require upgrade, or lapse to `cancelled`). No IAM route lets Billing suspend directly | Billing + Product | **New v0.4** |
| CD-23 | **Offboarding timeline.** As built: suspend at `cancelled_at` + 30 days (Core `SUBSCRIPTION_GRACE_DAYS`, RP `CANCELLED_GRACE_DAYS`), offboard at suspension + 90 days (`RETENTION_DAYS`) ≈ 120 days from cancel. IAM HLD §8.10.7 says 90 days from `cancelled_at` | IAM + Product + Finance | **New v0.4.** Decide which is intended; this HLD documents the as-built behaviour |
| CD-24 | **Operator suspension and billing.** An RP-14 suspension (`source=operator`) is invisible to Billing today; decide whether Billing pauses invoicing, and whether Entitlements' `suspended` state should differ by source | Billing + domain owner | **New v0.4** |
| CD-25 | **Purge trigger for Commercial data.** Follow the IAM pattern — purge on Core's `TenantMembershipsPurged` (`membership-entitlements-q`, `membership-usage-q`) — rather than RP's `TenantOffboarded`, which Billing keeps for account closure | Domain owner | **New v0.4. Proposed** as in §8.8 |
| CD-34 | **Commercial model for tenant-hosted deployments.** With Tender in the tenant's estate (A92, TND-Q9): which enforcement points still apply, how usage reaches Usage & Metering, whether IAM headers (`x-plan`) are trusted across estates, and whether tenant hosting is priced or plan-gated | Product + Platform + Tender + domain owner | **New v0.6** |
| CD-37 | **Residency as a plan feature.** Tender treats residency as tenant-visible; decide whether strict residency is ever sold by plan, joining IAM's open `residency_mode` question | Product + IAM + Tender | **New v0.6** |
| CD-40 | **Token-accounting scope.** Proposed: every inference on a tenant's behalf counts (including `embed`, `rerank`, `judge` and the refiners); reference collections and platform-initiated re-index campaigns are platform-attributed; disconnect-after-dispatch still counts. Needs Product sign-off; decides the attribution rule the Gateway feed carries | Product + AI team + domain owner | **New v0.7. Proposed.** Also closes the LLM LLD's OQ-18 |
| CD-41 | **Model access by plan.** The Gateway accepts a `preferred_model` only from the allow-list for the task class and **plan**, and the LLM HLD lets the Tenant Owner set a "model tier". That is a plan grant held in Gateway route configuration, outside the catalog and the plan matrix. Decide whether it becomes a catalog grant (and an Entitlements value), or stays Gateway configuration documented in §6.2 | Product + AI team + Catalog owner | **New v0.7** |

**Spikes and technical inputs**

| # | Item | Owner | Notes |
|---|---|---|---|
| CD-11 | **Usage feed from the enforcement points.** Access-log or span export versus a Gateway callback for tokens, and the equivalent for Envoy request counts; must be lossless enough to bill from | Usage & Metering + Model Gateway owners | From IAM HLD §17.2 |
| CD-12 | **Quota window and limit rendering.** Calendar month versus the tenant's billing period; per-tenant entries rendered without a Gateway restart; quota keyed on `x-tenant-id` | Usage & Metering + Model Gateway | IAM HLD §10.9 spikes |
| CD-43 | **Model Gateway product.** IAM HLD v1.50 adopted Agent Router; the LLM LLD's OQ-54a still evaluates Bifrost. This domain's quota spikes (CD-12) and usage feed (CD-11) must be proven on whichever is chosen | AI team + IAM HLD owner | **New v0.7** |

**Changes requested of other teams**

| # | Item | Owner | Notes |
|---|---|---|---|
| CD-18 | **Notification queue spelling.** As built: `-notification-q` (Core, Delegation); IAM HLD and RP LLD: `-notif-q`. This HLD uses `billing-notification-q` and `usage-notification-q` | Notification owner + IAM HLD owner | **New v0.4.** The Notification Service owns the queues, so it decides; the IAM HLD should pick one spelling |
| CD-21 | **Audit Log gaps.** (a) No `entitlement-audit-q` in Audit's inbound list. (b) No commercial `entry_type`s (override set, removed, expired; adjustment; refund) in Audit's taxonomy for AL-5 direct-write. (c) The audit shape for cross-tenant jobs — period rollover, limit sync, reconciliation (§7.2): one platform-scope entry per run, using Audit's `platform_tenant` sentinel as Catalog does | Audit Log owner + domain owner | v0.10 merges the former CD-15 into (c); AL-5 now exists, so only the entry types remain |
| CD-27 | **Definition Service template limit source.** Replace the hard-coded `workflowQuotaLimit` (5 / 50 / unlimited by `x-plan`) with the Entitlements effective `workflow_template_limit`, so overrides and catalog edits apply. Also align the count definition (workflows with a `DRAFT` or `PUBLISHED` version) with the plan matrix wording "workflow templates" | Workflow team + Entitlements LLD author | **New v0.5.** Until done, an Enterprise custom limit or a catalog change has no effect on templates |
| CD-28 | **Dedicated Temporal task queues are an unlisted plan grant.** The Definition Service gives Enterprise tenants `wf-queue-<tenant_id>` from `x-plan`; the LLM LLD (WP-10) also needs one for strict-residency tenants, who today share `wf-queue-default` on Starter or Pro. Decide the rule (plan, residency or both), hold it in the catalog `feature_set` (e.g. `dedicated_workflow_queue`) read via `x-feature-flags`, decide what a tier change does to already-published versions, and who provisions the per-tenant worker capacity | Workflow team + AI team + Catalog owner + Product | v0.10 merges the former CD-46; joins CD-37 |
| CD-30 | **Missing or unknown `x-plan` falls back to Starter** in the Definition Service. Under §4.1's rule a never-cached limit must fail closed (`503`), not default to the lowest tier | Workflow team | **New v0.5** |
| CD-31 | **Error model.** Workflow returns RFC-9457 Problem Details (`code`, `invalid_params`); IAM and Tender return `gincommon.ErrorResponse`. The UI's upgrade prompt must recognise `PLAN_QUOTA_EXCEEDED` (403, Workflow), `tender_limit_reached` (Tender), `seat_limit_reached` (409), `quota_exhausted` (429, Model Gateway) and Envoy's 429 | Web team + domain owner | **New v0.5** |
| CD-33 | **Tender's limit source.** The Tender HLD reads Catalog `plans.tender_limit` directly, which ignores per-tenant overrides and needs Catalog CAT-I2 admission Tender does not have. Change Tender §6.2 / §14.1 / A102 to read `concurrent_tender_limit` from Entitlements, and add the Tender Service to Entitlements' caller allow-list | Tender team + Entitlements LLD author | **New v0.6.** Change request to the Tender HLD |
| CD-35 | **Departure export grace signal.** Recommend Tender opens its A107 export window on `TenantStateChanged → cancelled` and cancels it on reactivation; confirm with Tender (TND-Q8) and align with the offboarding timeline decision (CD-23) | Tender team + domain owner | **New v0.6** |
| CD-39 | **LLM HLD v0.3 quota model is superseded.** Its reserve-and-reconcile quota, `llm_gateway` token ledger and quota state, and "Gateway owns the ledger until Usage & Metering exists" (D-7) conflict with LD-13 and with this domain; the LLM HLD should adopt the LLD position | AI team | **New v0.7.** HLD correction |
| CD-42 | **Workflow engine refuses `past_due` tenants.** `409 TENANT_NOT_ACTIVE` for anything but `active`/`trial` contradicts §6.4 and IAM §8.10.7. The engine should admit `past_due` (and refuse `cancelled` writes through AuthZ, as everyone else does) | Workflow team | **New v0.7.** Raised by LLM LLD OQ-79 |
| CD-44 | **LLM queue names and purge trigger.** The LLM documents use `iam-llm-tenant-q` / `iam-rag-tenant-q` / `iam-rag-membership-q` and purge on `TenantOffboarded`; the platform convention gives `tenant-rag-q` / `membership-rag-q`, and IAM data-holders purge on `TenantMembershipsPurged`. Align with CD-25 | AI team | **New v0.7** |
| CD-45 | **Rollout flags in `x-feature-flags`.** `llm.refiner.query` and `llm.refiner.instruction` reach the service only if defined in Catalog `feature_set` (or a tenant override). Decide whether rollout flags belong in the plan catalog at all, and the naming (dotted vs snake_case) | Catalog owner + AI team | **New v0.7** |

**Documentation corrections**

| # | Item | Owner | Notes |
|---|---|---|---|
| CD-26 | **Realm Provisioner consumer table.** RP's LLD §7.4 lists only IAM consumers for `TenantConverted`, `TenantSuspended`, `TenantReactivated`, `TenantOffboarded`; add `tenant-billing-q`, `tenant-entitlements-q`, `tenant-usage-q` for completeness (no code change — filter-policy subscriptions) | RP owner | **New v0.4.** Documentation only |
| CD-32 | **Execution Service and Stream Gateway LLDs are not in their repos.** `execution_service.md` and `workflow_stream_gateway.md` exist only in the design repo; the Execution repo is a Tier-0 skeleton. Confirm the tenant-state pause/resume/terminate behaviour against `execution_service.md` §6.2 when it is published in-repo | Workflow team | **New v0.5.** Documentation |

**Removed from this list in v0.10**

| # | Why |
|---|---|
| CD-8 | A pointer, not an input. Billing's B-1 to B-13 and Usage & Metering's UM-1 to UM-7 stay tracked in their own HLDs |
| CD-15 | Merged into CD-21(c). Audit Log's AL-5 direct-write contract now exists, so only the entry types remain |
| CD-36 | Resolved for this domain: the LLM LLD's `suspended` run with `quota_exhausted` carries the principal, and `TenantQuotaRestored` (v0.7) covers resumption. Routing that event to a browser is the Stream Gateway's and Tender's open item, not a Commercial input |
| CD-38 | Its only Commercial-relevant content, the limit source, is CD-33 |
| CD-46 | Merged into CD-28 |
| CD-47 | Covered by CD-39, which asks the AI team to bring the LLM HLD up to the LLD |

### 17.3 IAM HLD v1.53 Statements That Differ From the As-Built IAM Services

Raised to the IAM HLD owner. This domain follows the right-hand column.

| IAM HLD v1.53 says | As built | Source |
|---|---|---|
| The `plans` table is owned by Org & Membership | Owned by Catalog / Admin Config since ADR-0007 Wave 1 | Catalog LLD §4.7 |
| Billing or Signup calls `POST /tenants/provision-direct` (diagram and §8.10.6 disagree) | Signup calls Core I-1 then RP-2 | RP LLD §5.3, RP-6 |
| Routes `POST /tenants/:t/convert`, `GET /tenants/:id/seat-usage` | `/api/v1/internal/tenants/:id/convert`, `/api/v1/internal/tenants/:id/seat-usage` | RP §5.3, Core §5.3 |
| `GET /tenants/:id/plan-change-check` exists on Org & Membership | Not built | Core §5.3 |
| `TenantPlanChanged {old_plan, new_plan}` | Core reads `data.plan` only | Core AsyncAPI |
| Offboard 90 days after `cancelled_at` | Suspend + 90 days ≈ 120 days after `cancelled_at` | RP §8.8, Helm values |
| `tenants.subscription_status` column | `tenants.status` of type `subscription_status`; plus `suspension_source`, `overage_since`, `last_event_at` | Core §4.2 |
| Seat reduction below usage only blocks new invites | Plus a 30-day overage grace and `TenantSeatOverage*` hand-off to Billing | Core SEAT-3 to SEAT-5 |
| `TenantReactivated` is a Billing event | Also produced by RP with `source=operator`; Billing's carries `source=billing` | RP-D13 |
| Notification queues `-notif-q` | `-notification-q` | Core AsyncAPI |
| `entitlement-audit-q` exists | Not in Audit Log's LLD | Audit LLD §7.1 |
| Shared library `platform-models` | Not used; schemas live in each producer's AsyncAPI and the Glue registry | All IAM `go.mod` |
| Workflow reacts to tenant state from AuthZ / billing events | Workflow consumes Core's `TenantStateChanged` relay | Core EVT-16 |

### 17.4 Earlier Statements in This HLD Corrected by the Workflow Services

| v0.4 said | As built in Workflow | Change in v0.5 |
|---|---|---|
| Workflow calls `entitlements/check` for the template gate | Definition Service counts and inserts in one serializable transaction | Definition reads the limit only (§8.11) |
| Capacity gates answer `409` | Definition answers `403 PLAN_QUOTA_EXCEEDED` (RFC-9457) | `403` kept for templates; `409` for tenders and seats |
| Template limits come from the plan catalog | Hard-coded 5 / 50 / unlimited by `x-plan`; unknown → Starter | CD-27, CD-30 |
| The plan grants are the §6.2 matrix | Enterprise also gets a tenant-isolated Temporal task queue | Added to §6.2; CD-28 |
| "Workflow Service" | Six repos; the gate is in `workflow-definition-service`, tenant state in `workflow-execution-service` via `workflow-event-consumer` | §1.2, §10.4 |
| Internal calls use mTLS and the system principal | Workflow uses `x-internal-token` per callee | CD-29 |

### 17.5 Earlier Statements in This HLD Corrected by the Tender Service HLD

| v0.5 said | Tender HLD v0.8 says | Change in v0.6 |
|---|---|---|
| Tender calls `entitlements/check` | Tender counts and enforces the cap itself | Tender reads the limit only; `check` deferred (§5.2, §8.11) |
| A concurrent tender is checked at creation | Checked at workflow assignment; intake never refused (A102) | §6.2, §6.5, §8.11 |
| Tender's refusal is `409` | `tender_limit_reached` (`gincommon.ErrorResponse`) | §6.5, CD-31 |
| Fail closed only for a never-cached tenant | Fail closed past the cache's freshness bound, no local default (A69) | Adopted for Tender (§8.11) |
| Purge alone covers departure | A departure grace with a verifiable export precedes purge (A107) | §8.8, CD-35 |
| One hosting model | Platform or tenant-estate hosting (A92) | §10.4, CD-34 |

### 17.6 LLM Statements That Differ From This Domain

| LLM document says | This domain | Resolution |
|---|---|---|
| HLD §5.3: Gateway reserves an estimated budget, then reconciles | Dispatch-only, no reservation (LLD LD-13, IAM v1.50) | CD-39 |
| HLD §4.1 / §5.3: Gateway owns the token ledger and quota state in `llm_gateway` | Gateway holds counters; Usage & Metering owns totals | CD-39 |
| HLD D-7: Gateway enforces from `x-plan` until Usage & Metering exists | Limits are rendered per tenant from Entitlements, so overrides apply | §10.2 |
| LLD §2.2: metering and cost belong to "Billing Service eventually" | Usage & Metering; Billing never prices tokens | §10.9 |
| LLD §4.8: a suspended run resumes only via W-7 because no event announces quota reset | `TenantQuotaRestored` announces it | §8.6.1 |
| HLD §12.3: `iam-llm-tenant-q` consumes `TenantSuspended`, `TenantOffboarded` | Platform naming `tenant-rag-q`; IAM purge pattern | CD-44 |
| LLD OQ-54a: Bifrost under consideration | Agent Router adopted by IAM | CD-43 |

---

## 18. Appendices

### 18.1 Glossary

| Term | Definition |
|---|---|
| Billing period | Interval between renewals; announced by `BillingPeriodRolled`; quota counters reset at its boundary |
| Capacity gate | A create-time check against a count limit (workflow templates, concurrent tenders), answered by Entitlements |
| Commercial domain | Billing, Entitlements and Usage & Metering: the services that answer "what is this tenant entitled to, and what does it owe" |
| Conversion saga | Billing's persisted, resumable sequence from Stripe confirmation to `TenantConverted` |
| Dunning | Stripe's payment-retry schedule after a failed renewal |
| Effective entitlement set | Plan grants plus per-tenant overrides, under the current entitlement state; carries a `version` |
| Enforcement point | A component that refuses work at a limit: Model Gateway, ingress Envoy, Org & Membership (seats), Workflow and Tender (capacity) |
| Grants | What a plan unlocks; the `plans` table |
| Hard stop | Quota behaviour on every plan: refuse at 100%, no overage |
| Limit rendering | Writing effective limits into enforcement-point configuration; done by Usage & Metering |
| Override | Per-tenant deviation from the plan default; numeric in Entitlements, boolean in `tenants.feature_flags` |
| PAN | Primary Account Number (card number); never reaches any first-party system |
| Projection | A local, event-updated copy of another service's fact (e.g. `tenants.licensed_seats`) |
| SAQ A | PCI-DSS self-assessment for merchants that fully outsource card entry to a compliant provider |

### 18.2 References

- IAM HLD v1.53 (`iam-hld-tender-saas-v1.53.md`) — §5.9, §6.6, §7.3, §8.10, §9, §10.6, §10.7, §10.8, §10.9, §17.2
- `hld-billing-service.md` (v0.1 draft) — §5.1 conversion saga, §5.5 lapse events, §10 PCI, §11 SLOs; B-1 to B-13
- `hld-usage-metering-service.md` (v0.1 draft) — §2 limit propagation; UM-1 to UM-7
- `hld-notification-service.md` (v0.1 draft)
- LLM subsystem (`XPertPMS/LLM`): LLM Service HLD v0.3 (§2.4, §4.1, §4.8, §5.3, §12, §17.4, D-2, D-7) and Retrieval & Generation Service LLD (§2.2, §4.3, §5.6, §7.5, §9.2, §12.4, §14, §16, §18.5, §20 OQ-18, OQ-54a, OQ-79, LD-13, LD-18, LD-30, LD-46)
- Tender Service HLD v0.8 (`XPertPMS/Tender/tender-service-hld-v0.8-iam-aligned.md`, 7 October 2026) — §3.3 API conventions, §6.2 concurrent-Tender limit, §8.2 policy model, §13.7 relay, §14.1 identity edges, §15.2 residency, §19 hosting models, §20.2 departure, A69, A92, A102, A107, TND-Q8, TND-Q9, TND-Q12
- Workflow services in `XPertPMS/Workflow` (read October 2026): `workflow-definition-service` `docs/lld/definition_service.md` (§1.2, §3.1, §5.6 plan quota, task-queue names) and `api/contracts/execution-internal-openapi.yaml`; `workflow-models` `docs/lld/workflow_models_lib.md` rev 2.30; `workflow-connectors` `docs/lld/workflow-connectors-library-lld.md` rev 1.19; `workflow-event-consumer` README, `config/topology.example.yaml`, `docs/runbook.md`; `workflow-execution-service` README and migrations
- As-built IAM service LLDs and `api/asyncapi.yaml` files in `XPertPMS/IAM` (read October 2026): `iam-org-membership` (Core, post-decomposition), `iam-realm-provisioner` 1.23, `iam-authz-enrichment` 1.33, `iam-audit-log` 0.28, `iam-event-consumer` 0.9.18, `iam-token-service`, `iam-user-profile` 0.69, `iam-group-mapping` 2.28, `iam-tender-acl` 2.46, `iam-delegation` 2.21
- Catalog / Admin Config Service LLD (`iam-catalog-admin/docs/lld/iam-lld-catalog-admin-config-service.md`, v1.46) — §4.2 `plans`, §4.7 ownership, §5.4 CAT-I2, §7.2 events; `api/asyncapi.yaml` (`PlanCatalogChanged`); ADR-0007
- `commercial-lld-entitlements-service.md` (to be written)
- Stripe webhooks: https://docs.stripe.com/webhooks
- PCI DSS SAQ A: https://www.pcisecuritystandards.org/
- Envoy global rate limiting: https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/other_features/global_rate_limiting
- Agent Router (Model Gateway): https://theagentrouter.ai/
- Outbox pattern: https://microservices.io/patterns/data/transactional-outbox.html

### 18.3 Changelog

| Version | Date | Changes |
|---|---|---|
| 0.1 | October 2026 | Initial draft. Establishes the Commercial domain as Billing, Entitlements and Usage & Metering, and moves the Entitlements Service out of the IAM HLD (§5.9 in v1.52) into §5 here. Defines the four-concern model of a plan, dependency rules with IAM, the domain event topology (including the `iam.entitlement.events` → `entitlement.events` rename and the new queues), and the shared-namespace and phasing proposals. No Commercial-domain code or prior design existed beyond the IAM HLD, the Billing draft and the Usage & Metering draft. |
| 0.10 | October 2026 | **§17.2 re-checked.** Kept only items that are still open and need an answer from outside this document, grouped as blocking, decisions, spikes, changes requested of other teams, and documentation. Removed: CD-8 (pointer only), CD-36 (resolved for this domain by the LLM LLD and `TenantQuotaRestored`), CD-38 (covered by CD-33), CD-47 (covered by CD-39). Merged: CD-15 into CD-21(c), CD-46 into CD-28. Restated: CD-7 (current roadmap slot), CD-13 (narrowed to the plan-context read), CD-16 (Catalog admission moved to CD-19), CD-21, CD-28. §10.4 updated for CD-36. |
| 0.9 | October 2026 | **CD-5 resolved:** Entitlements LLD name `commercial-lld-entitlements-service.md` confirmed, replacing `iam-lld-entitlements-service.md`. Decision added to §17.1; CD-5 removed from §17.2. |
| 0.8 | October 2026 | **CD-3 resolved:** domain name `commercial` and the shared `commercial` namespace for Entitlements and Usage & Metering confirmed; Billing stays in `billing`. Decision added to §17.1; the open remainder (where the documents live) narrowed to CD-3a. |
| 0.7 | October 2026 | **Aligned with the LLM subsystem** (LLM Service HLD v0.3 and Retrieval & Generation LLD in `XPertPMS/LLM`). New §1.4 (LLM map), §8.6.1 (quota-suspended generation and resumption), §10.9 (LLM integration: quota, accounting scope, tenant state, plan inputs, async snapshot, engine admission) and §17.6 (LLM statements that differ). New event **`TenantQuotaRestored`** on `usage.events` with queue `usage-rag-q`. §6.2: plan-dependent model access row. §10.2: usage-record fields and the Gateway product question. One decision in §17.1; CD-36 updated; CD-39 to CD-47. |
| 0.6 | October 2026 | **Aligned with the Tender Service HLD v0.8** (the only artefact in `XPertPMS/Tender`). New §1.3 (Tender map) and §17.5 (v0.5 statements corrected). §3.1 goal restated as one limit source with each gate counting its own entities; §3.2 non-goal for Automation mode and Tender's own limiters. §5.2: `entitlements/check` deferred (no caller). §6.2 / §6.5 / §8.11: the concurrent-Tender gate is Tender's, at workflow assignment, `tender_limit_reached`, limit from Entitlements, Tender's fail-closed rule A69. §8.8: Tender's departure export grace and its opening signal. §10.4: Tender edge to Entitlements, no billing events, quota-exhausted generation, hosting models, residency. One decision in §17.1; CD-33 to CD-38; CD-16 and CD-31 updated. |
| 0.5 | October 2026 | **Aligned with the as-built Workflow services** (six repos under `XPertPMS/Workflow`; LLDs in Definition, Models and Connectors; contracts and config elsewhere). New §1.2 (Workflow service map) and §17.4 (v0.4 statements corrected). §3.2: Workflow activity and connectors are not metered. §6.2: template gate owner corrected; Enterprise tenant-isolated Temporal queue added as a grant. §6.5 and §8.11: the template gate stays in the Definition Service's serializable transaction with the limit from Entitlements and `403 PLAN_QUOTA_EXCEEDED` kept; tenders keep `entitlements/check`. §5.2, §5.4, §4.2 updated to match. §10.4 rewritten: Definition gate, task queue, headers, `x-internal-token` auth, and tenant-state handling via the Workflow-Events Consumer to Execution. Two decisions in §17.1; CD-27 to CD-32. |
| 0.4 | October 2026 | **Aligned with the as-built IAM services** (eleven repos under `XPertPMS/IAM`, their LLDs, AsyncAPI files, Helm charts and `go.mod`). Added §1.1 (IAM service map) and §17.3 (IAM HLD statements that differ from the build). Rewrote §3.3 constraints to the real platform conventions (module path, library versions, route prefixes, system principal, Glue wire format, Envoy Gateway, observability tiers). §5: real RP and Core route paths, `Idempotency-Key`, Entitlements routes under `/api/v1/internal` and `/api/v1/operator`, Usage API path, RP-4 reversal and the seat-overage duty for Billing. §6.4: `tenants.status`, operator suspension. §8: conversion with RP-3 headers and `billing_subscription_id` confirmation; direct signup as built (Signup → I-1 → RP-2; **CD-9 resolved**); `TenantPlanChanged.plan`; new §8.5.1 seat overage; lapse timeline as built (≈120 days); reactivation with `source`. §9 rewritten: physical SNS and Glue names, built-versus-to-build status, eleven Commercial-owned queues (adds `membership-billing-q`, `membership-entitlements-q`, `membership-usage-q`, `TenantReactivated(source=operator)` on the tenant queues), notification queues renamed `-notification-q`, envelope, SNS attributes, EVT-14 recency on `time`. §10.1 rewritten as an 18-row contract table with status; Workflow uses Core's `TenantStateChanged`; Signup owns RP-2. §11: IAM NetworkPolicy admission, SQS queue policies, AL-5 for operator audit. §12.2: `platform_*` / `commercial_*` / service-prefix metric tiers. §13.3: Audit retention tiers. §15: `BCBP-SOLUTIONS-FZC-LLC/commercial-*` repos, chart contents, floci, CI gates. New CD-17 to CD-26. |
| 0.3 | October 2026 | **CD-1 decided after reviewing `iam-catalog-admin` (Catalog LLD v1.46 and code): the plan catalog stays with the IAM Catalog / Admin Config Service.** The `plans` table had already moved out of Org & Membership under ADR-0007 Wave 1. Updated: grants owner in §2.3, §6.1 and §5.2; non-goal §3.2; context diagram §4.2 (Catalog node, CAT-I2 read, `PlanCatalogChanged`); dependency rules §4.4; adjacent components §5.4; §7.1 note; `iam-catalog-events` consumed with a new queue `catalog-entitlements-q` (§9.1, §9.2 — now 16 queues, 7 new; §9.5); §10.1 integration; CD-1 moved to §17.1; CD-13(b) closed; new CD-16 (missing metered-quota columns, `tender_limit` naming, seed drift against IAM HLD §6.6, the CAT-I2 caller admission, a stale LLD sentence). |
| 0.2 | October 2026 | **Restructured to the IAM HLD v1.53 template** (eighteen sections, same headings and numbering pattern). All v0.1 content retained: §1 → §1; §2 → §6.1; §3.1 → §4.2; §3.2 → §4.1; §3.3 → §4.4; §4 → §5; §5 → §5.2; §6 → §8; §7 → §9; §8.1 → §7.1; §8.2 → §11.1; §8.3 → §15.1; §8.4 → §3.4; §8.5 → §12.4; §9 → §16; §10 → §17.2; §11 → §18.3. Added: business context and personas (§2), goals, non-goals and constraints (§3), three commercial paths (§4.3), Billing and Usage & Metering summaries and adjacent components (§5.1, §5.3, §5.4), plan matrix, price and seats, entitlement states, enforcement model and commercial permission matrix (§6.2–§6.6), isolation, indicative Entitlements schema and projections (§7.2–§7.5), seat change, period rollover, reactivation and capacity-gate flows (§8.5, §8.7, §8.9, §8.11), per-event mapping, outbox and catalog (§9.1.1, §9.3, §9.4, §9.5), integration contracts (§10), security, observability, DR, capacity and CI/CD (§11–§15), resolved decisions (§17.1), CD-9 to CD-15, glossary and references. Context diagram gains the capacity gates, tenant admin UI, Stripe outbound, Envoy request counts and `iam.tenant.events`. Correction: v0.1 said "seven new queues"; there are six (§9.2). Notification added as consumer of `TenantPaymentPastDue` and `TenantSubscriptionCancelled` on `billing-notif-q`, matching IAM HLD §8.10.7. Values marked indicative or proposed are for confirmation in the service HLDs and LLDs. |

---

*End of document.*
