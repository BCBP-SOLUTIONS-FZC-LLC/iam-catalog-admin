# Frontend Product and Screen Specification — Web App

## Tender Management SaaS Platform

| Field | Value |
|---|---|
| Document Type | Frontend handover: product scope, information architecture, screen catalogue, UX rules and API map |
| Audience | Frontend team (product design, UX, web engineering) |
| Surface | **Web app only** (desktop-first, responsive down to tablet). Mobile apps are out of scope for this version |
| Frontend stack | **React**, composed as **micro-frontends** (shell + seven domain remotes, §12) |
| Version | 0.2 (draft) — adds §12, the React micro-frontend architecture |
| Date | October 2026 |
| Status | Ready for wireframing; API details marked by maturity (§0.2) |
| Built from | IAM HLD v1.53 and the eleven IAM service LLDs; Workflow Definition Service LLD, BPMN Designer Guide, Workflow Models / Connectors LLDs; Tender Service HLD v0.8; LLM Service HLD v0.3 and Retrieval & Generation LLD; Commercial Domain HLD v0.10 |

---

## Table of Contents

0. How to Use This Document
1. Product Overview
2. Users, Roles and What They May Do
3. UX Principles the Backend Depends On
4. Information Architecture and Routes
5. App Shell and Global States
6. Screen Catalogue
7. Shared Components
8. Real-Time Updates and Data Freshness
9. Errors and How to Present Them
10. Plan Gating in the UI
11. API Map
12. Frontend Architecture — React Micro-frontends
13. Build Phasing for the Frontend
14. Open Questions for the Frontend
15. Glossary

---

## 0. How to Use This Document

### 0.1 What this is

This document turns the backend designs into what the frontend needs to start **wireframes and screens**: who uses the product, what they do, which screens exist, what each screen shows and lets a person do, which rules the UI must respect, and which API each screen calls. It is written so a designer can wireframe from §2–§7 without reading the backend documents, and an engineer can wire the screens from §8–§11.

It is **not** a visual design or a component library. Layouts in this document are indicative; the frontend team owns the final information hierarchy, styling and interaction detail.

### 0.2 API maturity labels

Backend services are at different stages. Every API reference in this document carries one of these labels:

| Label | Meaning | What the frontend can do |
|---|---|---|
| **Built** | Implemented in the service repo with an OpenAPI/AsyncAPI contract | Wire against it; mock from the real contract |
| **Designed** | Specified in an approved LLD; code may be in progress | Wire against the LLD shape; expect small changes |
| **Proposed** | Named in an HLD only; paths and shapes may change | Wireframe freely; mock locally; do not hard-code shapes |

Where a service owner still has to confirm something the frontend depends on, it is listed in §14 with an `FE-Q` number.

### 0.3 Source of truth per area

| Area | Backend owner | Where the detail lives |
|---|---|---|
| Sign-up, login, MFA, users, roles, departments, SSO | IAM | IAM HLD v1.53; Org & Membership, User Profile, Realm Provisioner, Group Mapping, Delegation, Tender ACL, Audit Log LLDs |
| Tenders, documents, extraction, sections, review, signing | Tender | Tender Service HLD v0.8 |
| Workflow templates (BPMN), tasks/tickets, live updates | Workflow | Definition Service LLD, BPMN Designer Guide, Execution Service and Stream Gateway LLDs (design repo) |
| AI drafting, extraction, citations, verification | LLM | Retrieval & Generation LLD (reached **through the Tender Service**) |
| Plans, limits, usage, billing | Commercial | Commercial Domain HLD v0.10 |

---

## 1. Product Overview

### 1.1 What the product does

The platform helps a **Main Contractor** (engineering, consulting and construction firms, Middle East first) respond to tenders faster and better. A tender arrives as a package of client documents. The company must extract the obligations hidden in it, decide whether to bid, produce dozens of deliverables across seven departments — each prepared, reviewed and approved — keep them consistent with the client's terms, and submit on time.

The platform:

1. **Receives** the enquiry (by email ingestion or upload) and records it as a Tender immediately.
2. **Reads** the package and extracts about seventy **Key Tender Information** fields, each with evidence of where it came from.
3. **Recommends** bid or no-bid from a derived **Risk Profile**. The recommendation never decides; the Tender Admin does.
4. **Routes** the work to the right people through admin-authored **workflows** (BPMN), one per Stage.
5. **Drafts** content on request (or fully automatically), grounded in the client's documents and the company's history, with **citations** and an **evidence grade** — always for a person to accept.
6. **Tracks** gaps, contradictions and the clarification exchange with the client.
7. **Produces** approved, **signed** deliverables and a **Submission record**.

### 1.2 The core loop in one picture

```mermaid
flowchart LR
    A["Enquiry arrives<br/>(email or upload)"] --> B["Tender recorded<br/>Received"]
    B --> C["Extraction + risk<br/>Assessing"]
    C --> D{"Tender Admin<br/>bid / no-bid"}
    D -- no-bid --> X["Declined"]
    D -- bid --> E["Assign Stage workflows<br/>Active"]
    E --> F["Tickets on dashboards"]
    F --> G["Prepare section<br/>(with AI assist)"]
    G --> H["Review<br/>approve / return"]
    H --> I["Approve + sign<br/>(fresh MFA)"]
    I --> J["Submission record<br/>Submitted"]
    J --> K["Won / Lost"]
```

### 1.3 Tender lifecycle (what the user sees as "status")

| State | Meaning | Terminal |
|---|---|---|
| Received | Ingested and recorded, not yet assessed | |
| Assessing | Extraction, risk assessment, recommendation in progress | |
| Declined | No-bid decided, or rejected at intake | ✓ |
| Active | Bid decided; Stages running | |
| Submitted | Response issued to the client | |
| Won / Lost | Outcome known | ✓ |
| Withdrawn | Client withdrew the enquiry, or the company withdrew after work began | ✓ |

"Where is this tender" is shown as the lifecycle state **plus** the state of each live Stage (several can run at once). Terminal tenders stay readable, with the reason they stopped.

### 1.4 Stages (tenant-configurable)

A Tender runs one workflow per **Stage**. Tenants choose their Stage set; the typical set is:

| Stage | Counterparty | Produces |
|---|---|---|
| Expression of Interest | Consultant / Owner | EOI response |
| Prequalification | Consultant / Owner | Prequalification submission |
| Bid / No-Bid | Consultant / Owner | The decision and a document-completeness acknowledgement |
| Tender Strategy | Internal | Strategy compiled from all departments |
| Clarification and Bid Preparation | Consultant / Owner | Clarifications, departmental content, the submitted offer |
| Subcontractor Procurement | Vendors | Subcontract enquiries and offers received |
| Vendor Bid Evaluation | Vendors | Technical and commercial evaluations |
| Post-Bid Clarification and Award | Consultant / Owner, Subcontractor | Post-bid responses, contract, award record |

### 1.5 Content model (how work is broken down)

| Term | What it is | Where it lives |
|---|---|---|
| Tender | One enquiry and everything produced for it | Tender Service |
| Stage | A phase of the tender, run by one workflow | Tender (state) + Workflow (orchestration) |
| Deliverable | One document a Stage produces (a safety plan, a schedule, a clarification response) | Tender |
| Section | The unit that is drafted, reviewed and approved; a Deliverable has many | Tender |
| Node / step | A workflow step (prepare, review, approve) for a department and role level | Workflow |
| Ticket (task) | A step projected onto its assignee's dashboard | Workflow |
| Artifact | The rendered, immutable, signed document of an approved Deliverable | Tender |

**Important for the UI:** the Workflow Engine holds *no content*. A ticket links into the Tender screens, where the content, comments and review actions live.

### 1.6 Seven departments

Tender / Business Development · Contracts · Engineering · Procurement · Planning · HSE · QA/QC. The global department catalogue is operator-managed; a tenant **activates** departments from it. Department names are display-only — every API uses department **IDs** (FE-Q11).

---

## 2. Users, Roles and What They May Do

### 2.1 Three independent axes

A person's capabilities come from three things the UI must keep separate:

1. **Tenant role** (one or more): `tenant_owner`, `tenant_admin`, `tender_admin`, `member` (default).
2. **Department role level**, per department: `preparator`, `reviewer`, `approver`. A user can be an approver in Engineering and a reviewer in Planning at once.
3. **Plan** of the tenant: `starter`, `pro`, `enterprise` — decides features and limits, never permissions.

Plus two modifiers: **assignment** (only the current assignee of a step can act on it) and **restricted tenders** (visibility only through an individual access grant).

### 2.2 Personas

| Persona | Typical person | Lives in |
|---|---|---|
| Tenant Owner | Managing Director, commercial lead | Billing, plan, tenant settings, everything a Tenant Admin and Tender Admin can do |
| Tenant Admin | IT / operations lead | Users, departments, SSO, workflow templates, Domain Profile overrides |
| Tender Admin | Head of Tendering / BD | Intake, bid/no-bid, assigning workflows, overriding assignees, restricting tenders, abandoning deliverables |
| Preparator | Engineer, Officer | Dashboard → ticket → section editor with AI assist |
| Reviewer | Manager | Dashboard → review screen: approve, return, comment |
| Approver | Head of Department, Director | Dashboard → approval screen: evidence first, MFA re-auth, sign |
| Platform Operator | Vendor staff | Separate operator console (out of scope for this document except where noted) |

### 2.3 Permission matrix for the UI

Show an action only when the user can take it; the backend re-checks every action anyway.

| Action | Owner | Tenant Admin | Tender Admin | Approver* | Reviewer* | Preparator* | Member |
|---|---|---|---|---|---|---|---|
| Change plan / seats / billing | ✓ | | | | | | |
| Promote user to admin | ✓ | | | | | | |
| Invite users, map to department/level | ✓ | ✓ | | | | | |
| Configure SSO, tenant settings | ✓ (settings owner-only) | ✓ (SSO) | | | | | |
| Author workflow templates, modules, starters | ✓ | ✓ | | | | | |
| Domain Profile overrides, skeletons, templates | ✓ | ✓ | | | | | |
| Accept / reject enquiry | ✓ | | ✓ | | | | |
| Bid / no-bid and other Stage decisions | ✓ | | ✓ | | | | |
| Assign tender to workflow, override assignee | ✓ | ✓ (FE-Q7) | ✓ | | | | |
| Mark restricted, request access grant | ✓ | grant only (FE-Q7) | ✓ | | | | |
| Abandon a deliverable | ✓ | | ✓ | | | | |
| Accept a gap | ✓ | | ✓ | | ✓ | | |
| Draft / edit section (assigned) | | | | | | ✓ | |
| Review: approve / return (assigned) | | | | ✓ | ✓ | | |
| Approve and sign (assigned) | | | | ✓ | | | |
| Correct an extracted field (attributed) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ (with standing) |
| View audit log | ✓ | ✓ | | | | | |
| View any tender in tenant | ✓ | ✓ | ✓ | | | | |

\* Department level, applies only in the department owning the work and only to the assigned step. The per-tenant automation principal (shown as "Automation" in history) can never approve.

### 2.4 MFA rules users will meet

- MFA is mandatory for every approver and every tenant admin/owner; WebAuthn/passkeys preferred, TOTP fallback.
- **Approving** needs a *fresh* MFA within the tenant's window (`mfa_freshness_seconds`, default 300 s, range 60–900). The UI triggers a re-authentication before the approval call (§7.11).
- MFA cannot be self-disabled; removal needs current MFA, email verification and a 24-hour cooldown. Admins can reset another user's MFA.

---

## 3. UX Principles the Backend Depends On

These are not style preferences. Each one is a rule some backend design relies on, and breaking it in the UI creates a real defect.

| # | Principle | Why |
|---|---|---|
| UX-1 | **Identity comes from the token, never the form.** Never send tenant, user or role in a request body; the gateway injects them | The services ignore body identity; relying on it fails silently |
| UX-2 | **Hide what the user cannot do, but handle 403 anyway.** Role and plan can change mid-session (≤ 60 s cache) | AuthZ re-evaluates every request |
| UX-3 | **A recommendation never gates a decision.** Show the bid/no-bid recommendation as advice next to the decision controls, never as a pre-selected or blocking value | Tender A48 |
| UX-4 | **Evidence before content.** Show the evidence grade *before* the draft text at review and approval, not at the bottom | Tender §6.5 |
| UX-5 | **Unknown is not acceptable.** An ungraded output shows "Not graded", never a neutral or green state | Tender A59, LLM VER-5 |
| UX-6 | **Gaps and thin evidence never block.** Show them prominently; never disable Submit/Approve because of them | Tender A31, A59 |
| UX-7 | **AI output is always accepted by a person.** No "auto-accept" control anywhere; generated content enters as an unapproved draft | Tender §8.2 |
| UX-8 | **A draft without its verdict is unverified.** While streaming, citations are provisional; if the stream drops before the final frame, label the text "Unverified draft" | LLM GEN-1 |
| UX-9 | **Restricted tenders are invisible, not forbidden.** A tender the user cannot see answers 404; never reveal that it exists | Tender §6.7, LLM OQ-19 |
| UX-10 | **Every mutable record carries `record_version`.** Send it back on save; on `409 optimistic_lock_conflict` show a merge/reload dialog (§7.12) | All services |
| UX-11 | **Every create/side-effect POST carries an `Idempotency-Key`** generated once per user intent and reused on retry | Tender §3.3, IAM, Delegation |
| UX-12 | **Fail closed is visible.** A `503 <dependency>_unavailable` means "we could not check, so we did not do it" — tell the user to retry, never imply success | Tender A69, IAM |
| UX-13 | **Departments are IDs; names are display.** Resolve names from the department catalogue for labels; if that fails, degrade the label, not the permission | IAM §5.4 |
| UX-14 | **Time is UTC on the wire.** Render in the user's profile timezone (`timezone`, IANA) and locale (`locale`, BCP-47) | User Profile |
| UX-15 | **Return can target any earlier step.** The review "Return" action asks which step, not just "send back" | Tender A103 |
| UX-16 | **One person acts.** A step may be visible to several people, but only the assignee gets action buttons | Tender §2.2 |

---
## 4. Information Architecture and Routes

### 4.1 Hosts

| Host | Purpose |
|---|---|
| `www` / marketing site | Public signup (trial or subscribe now) — owned by the web/growth team |
| `app.bcbpsolutions.com` | The web app. Paid tenants live under `/t/<slug>/…`; trial tenants share the trial workspace until conversion |
| `auth.bcbpsolutions.com` | Keycloak login, MFA, password reset, SSO broker (themed per realm) |
| `api.bcbpsolutions.com` | All API calls (ingress Envoy) |

All URLs are region-neutral; do not embed a region anywhere.

### 4.2 Primary navigation

Left navigation, shown items depend on role (§2.3):

| Nav item | Visible to | Contains |
|---|---|---|
| **Dashboard** | Everyone | My work: tickets, reviews, approvals, delegated work |
| **Tenders** | Everyone (filtered to what they may see) | Tender list, intake inbox, tender workspace |
| **Clarifications** | Tender/BD department, Tender Admin | Cross-tender clarification register view (optional, Phase 2) |
| **Workflows** | Tenant Admin, Owner (read-only for Tender Admin) | Workflow templates, modules, starters |
| **Administration** | Tenant Admin, Owner | Users, departments, SSO, group mappings, settings, audit log, Domain Profile |
| **Plan & Billing** | Owner (Admin read-only for plan and usage) | Plan, limits, usage, seats, invoices |

Top bar: global search, notifications bell, help, user menu (My Profile, My Delegations, Security, Sign out).

### 4.3 Route map

Routes are a proposal for the frontend; they are not backend contracts.

| Route | Screen (§6) |
|---|---|
| `/login`, `/login/realm` | A2 Identifier-first login |
| `/onboarding/setup-mfa`, `/onboarding/welcome` | A4, A5 |
| `/t/:slug/dashboard` (default) | B1 Dashboard |
| `/t/:slug/tenders` | C1 Tender list |
| `/t/:slug/tenders/intake` | C2 Intake inbox |
| `/t/:slug/tenders/:tenderId` | C3 Tender overview |
| `/t/:slug/tenders/:tenderId/documents` | C4 Documents |
| `/t/:slug/tenders/:tenderId/key-information` | C5 Key Tender Information |
| `/t/:slug/tenders/:tenderId/assessment` | C6 Risk and bid/no-bid |
| `/t/:slug/tenders/:tenderId/stages` | C7 Stages and workflows |
| `/t/:slug/tenders/:tenderId/deliverables` | C8 Deliverables |
| `/t/:slug/tenders/:tenderId/deliverables/:delId/sections/:secId` | C9 Section workspace (draft / review modes) |
| `/t/:slug/tenders/:tenderId/deliverables/:delId/approval` | C10 Approve and sign |
| `/t/:slug/tenders/:tenderId/generations/:genId` | C11 Automated generation |
| `/t/:slug/tenders/:tenderId/gaps` | C12 Gaps |
| `/t/:slug/tenders/:tenderId/clarifications` | C13 Clarification register |
| `/t/:slug/tenders/:tenderId/decisions` | C14 Decisions |
| `/t/:slug/tenders/:tenderId/submission` | C15 Submission record |
| `/t/:slug/tenders/:tenderId/access` | C16 Restriction and access |
| `/t/:slug/tenders/:tenderId/activity` | C17 Activity |
| `/t/:slug/workflows`, `/workflows/:id`, `/workflows/:id/edit` | D1–D3 |
| `/t/:slug/workflows/modules`, `/workflows/starters` | D4, D5 |
| `/t/:slug/admin/users`, `/admin/users/:userId` | E1, E2 |
| `/t/:slug/admin/departments` | E3 |
| `/t/:slug/admin/sso`, `/admin/group-mappings` | E4, E5 |
| `/t/:slug/admin/settings` | E6 |
| `/t/:slug/admin/audit` | E7 |
| `/t/:slug/admin/domain-profile` | E8 |
| `/t/:slug/billing`, `/billing/usage`, `/billing/seats`, `/billing/invoices` | F1–F4 |
| `/t/:slug/me`, `/me/availability`, `/me/delegations`, `/me/ai`, `/me/notifications`, `/me/security` | G1–G6 |
| `/t/:slug/notifications` | H1 |

Every notification and email deep-links to a route above, normally the ticket's section workspace.

---

## 5. App Shell and Global States

### 5.1 Tenant-wide banners

Shown at the top of every screen; at most one of each kind; dismissible only where noted.

| Condition | Source | Message intent | Audience | Dismissible |
|---|---|---|---|---|
| Trial | `subscription_status = trial` and `trial_ends_at` | "N days left in your trial — Upgrade" | Everyone; Upgrade button for Owner | Per session |
| Payment past due | `past_due` | "Payment issue — update your card" (access unchanged) | Owner (others: none) | No |
| Cancelled (read-only grace) | `x-feature-flags` contains `read_only` | "Your subscription has ended. The workspace is read-only until {date}. Reactivate" | Everyone; Reactivate for Owner | No |
| Over seat limit | seat-usage `over_cap`, `grace_ends_at` | "You are over your seat limit. New invitations are blocked; resolve by {date}" | Owner, Tenant Admin | No |
| Quota at 80% / 100% | Usage events → notifications; usage API | "LLM tokens 80% used" / "LLM token quota reached — Upgrade or wait for {reset date}" | Owner, Tenant Admin; at 100% everyone who hits it | 80%: yes |
| Live updates paused | SSE disconnected > 30 s | "Live updates paused — refreshing every 30 s" | Everyone | Auto-clears |

### 5.2 Read-only mode (cancelled tenants)

When `read_only` is present, every create/edit/approve control is disabled with a tooltip "Workspace is read-only (subscription ended)". Reads keep working. Backend refuses mutations with `403 DENY_TENANT_READ_ONLY`. Generation is refused; retrieval/search still works.

### 5.3 Suspended and offboarded tenants

A suspended tenant cannot log in at all (realm disabled); the login page shows the generic failure. No in-app state is needed.

### 5.4 User menu

Avatar with display name, job title, availability dot (Available / OOO / Busy) and, when delegating, "Delegating to {name} until {date}". Items: My Profile, My Delegations, AI Preferences, Notifications, Security, Sign out.

---

## 6. Screen Catalogue

Each screen lists: **purpose**, **who**, **content**, **actions**, **states** (empty, loading, error), and **APIs** (with maturity). Wireframe priority is in §13; which micro-frontend owns each screen is in §12.3.

### A. Public, Sign-up and Authentication

#### A1. Sign-up (marketing site — web/growth team)

- **Purpose:** start a trial or subscribe now.
- **Content:** plan picker (Starter / Pro / Enterprise with per-seat price $35 / $69 / $179 per month, 15% annual discount — prices come from Billing, never hard-coded); company name, work email, full name, password (client-side check: 12+ chars, upper, lower, digit, special; not containing email); "Start free trial" vs "Subscribe now".
- **Subscribe now:** seat count, interval, card entry in **Stripe-hosted** elements only (no card field in our DOM).
- **Rules:** 3 sign-ups per IP per hour → show a friendly "try later". Duplicate email is rejected only after a CAPTCHA. SSO is not available in trials — show "Need SSO during evaluation? Talk to sales".
- **After submit:** "Check your email to verify" page.
- **APIs:** Signup Service (edge BFF, **Proposed**) → Billing (direct paid, **Proposed**).

#### A2. Identifier-first login

- **Purpose:** find the user's workspace, then hand off to Keycloak.
- **Flow:** user enters work email or company slug → app calls tenant resolve → redirect to the right realm's login (`auth.bcbpsolutions.com/realms/<realm>`), adding the `tenant_id` hint for trial tenants.
- **Rules:** the resolve call always returns 200 with the same shape for match and no-match (anti-enumeration). On no-match show "If an account exists, continue to sign in" and offer the generic path; never say "no account found". 20 lookups per IP per hour, CAPTCHA after repeated misses.
- **APIs:** `GET /api/v1/public/tenants/resolve?identifier=` (Org & Membership, **Built**) → `{found, realm, strategy, tenant_id?}`.

#### A3. Keycloak pages (themed, not built in the app)

Login (local, SSO button per configured IdP), password reset ("we've sent a link if the account exists" always), email verification, invitation acceptance (verify → set password → enrol MFA), MFA challenge, WebAuthn/TOTP enrolment, recovery codes (shown once). The frontend team supplies the **Keycloak theme** (branding per tenant on Pro/Enterprise: logo + colours).

#### A4. MFA set-up (first login)

- Required for the tenant owner at sign-up and for any approver/admin. Explain passkey vs authenticator app; show recovery codes once with download/copy.

#### A5. Welcome / workspace moved (trial → paid conversion)

- **When:** after conversion the workspace moves to `app.bcbpsolutions.com/t/<slug>`; users sign in once more; passkey users re-register their passkey.
- **Rules:** welcome language only — the word "error" never appears. Before purchase, the upgrade screen (F1) must warn "your workspace URL will change and everyone signs in once more".
- **Content:** "Welcome to {plan}", new URL, "Finish setting up your upgraded workspace" step for passkey re-registration, regenerated recovery codes.

#### A6. Trial expired / reactivate

- Reached from the "trial expired" email link (valid 30 days). One-click reactivation (once per tenant) or "Upgrade now".

### B. Dashboard

#### B1. Dashboard (default landing)

- **Purpose:** the place work reaches users; every notification points back here.
- **Tabs (views):**

| Tab | Shows | Who |
|---|---|---|
| My Tickets (default) | Open tickets where I am the assignee, sorted by deadline urgency | Everyone |
| Awaiting My Review | Tickets passed forward where I am the next reviewer | Reviewers |
| Awaiting My Approval | Tickets at the final gate where I am the approver; MFA re-auth banner if my last MFA is older than the tenant window | Approvers |
| Delegated To Me | Tickets routed via an active delegation, with the delegator's name | Delegates |
| All Tenders In Flight | Every running workflow in the tenant, for assignment and overrides | Tender Admin, Owner |

- **Ticket card/row:** tender title + client, Stage, Deliverable / Section, department and role level, due date with SLA state (on track / warning / breached), restricted badge, evidence-grade badge where a draft exists, "delegated from" chip, unread comments count.
- **Header strip:** my availability; "You are delegating to X" or "You are covering for Y"; unread notifications count.
- **Filters:** status, role level, department, deadline window, tender.
- **Freshness:** loads all sources in parallel; target ≤ 2 s for 50 tickets; live updates via SSE (§8); shows "updated {as_of}" if data is cached.
- **States:** empty ("No work assigned — you're all caught up"); partial failure — if the tender batch read fails, show tickets with "Tender details unavailable", never hide tickets.
- **APIs:** Workflow Execution tickets/tasks read (**Designed**, FE-Q2); `GET /api/v1/tenders:batch?ids=` ≤ 50 (Tender, **Proposed**); `GET /api/v1/users/:id` (User Profile, **Built**); `GET /notifications?unread=true` (Notification, **Proposed**); Stream Gateway SSE (**Designed**, FE-Q3).

### C. Tenders

#### C1. Tender list

- **Purpose:** find any tender the user can see.
- **Columns:** reference/title, client, lifecycle state, live Stages with their state, submission deadline (from Key Tender Information), owner department, restricted badge, last activity.
- **Filters:** state, Stage, deadline, client, department, "assigned to me", restricted.
- **Actions:** open; Tender Admin: "Upload enquiry" (creates a tender from documents).
- **APIs:** `GET /api/v1/tenders` (Tender, **Proposed**).

#### C2. Intake inbox (Tender Admin)

- **Purpose:** decide what to do with newly arrived enquiries.
- **Content per enquiry:** received date, source (email/upload), classification proposal (enquiry type and Regime), document list with claimed roles, completeness check result (missing documents become gaps), extraction progress.
- **Actions:** correct classification; **Accept** as a candidate tender; **Reject** (requires reason, moves to Declined, retained). Recording an enquiry is never blocked by plan limits.
- **APIs:** `POST /api/v1/tenders/:id/acceptance`, `.../rejection` (Tender, **Proposed**).

#### C3. Tender overview (tender workspace home)

- **Layout:** tender header (title, client, reference, lifecycle state chip, deadline countdown, restricted badge, tender actions menu) + left sub-navigation for C4–C17.
- **Overview content:** lifecycle timeline; live Stages with each Stage's own state and its workflow's progress; Key Tender Information highlights (submission date, contract type, currency, validity, liquidated damages); open gaps count; open clarifications count; evidence roll-up per Deliverable; my tasks on this tender.
- **Actions (Tender Admin):** assign workflow (C7), mark restricted (C16), record outcome (Won/Lost), withdraw.

#### C4. Documents and addenda

- **Content:** documents grouped by role (instructions to tenderers, conditions of contract, specifications, drawings, BoQ, employer requirements…), versions per document, parse/index status (received → indexed / quarantined), language and translation availability.
- **Upload:** direct-to-storage: request presigned URLs, PUT the file from the browser, then confirm with the SHA-256. Show per-file progress and hash verification; the API never carries bytes.
- **Addendum:** uploading a new version mid-work flags the impact; a material addendum starts its own assessment workflow — show it as a banner on affected Deliverables.
- **Quarantined documents:** clear reason and "replace file" action.
- **APIs:** `GET/POST /api/v1/tenders/:id/documents`, `POST .../documents/upload-urls`, `GET .../documents/:docId/versions` (Tender, **Proposed**).

#### C5. Key Tender Information

- **Content:** ~70 fields in six groups — Submission mechanics; Commercial terms; Risk and liability; Legal and jurisdictional; Delivery obligations; Correspondence (client's required language). Tenants can add fields; added fields look the same.
- **Each field shows:** value; outcome (found / not found / not applicable); **provenance** (document, page/clause — click to open the source excerpt); who corrected it and when; translation indicator where the source language differs.
- **Actions:** correct a value (attributed to me, reason optional); mark not applicable; "re-extract" (Tender Admin). A not-found field that matters raises a gap (link to C12).
- **APIs:** `GET /api/v1/tenders/:id/key-information`, `PATCH .../fields/:fieldKey` (Tender, **Proposed**).

#### C6. Risk and bid/no-bid

- **Content:** Risk Profile (commercial, contractual, delivery risk with the fields that drove each); the platform's **recommendation** with its reasoning and evidence; departmental inputs (one card per department, from the Bid/No-Bid Stage); document-completeness acknowledgement status.
- **Decision panel (Tender Admin):** Bid / No-bid / Reject, rationale (required), named decider. The recommendation sits beside the controls as advice; no control is pre-selected (UX-3).
- **Result:** Bid → tender Active; No-bid → Declined (retained with reasoning).
- **APIs:** `GET/POST /api/v1/tenders/:id/decisions` (Tender, **Proposed**).

#### C7. Stages and workflows

- **Content:** each Stage bound to the tenant's published workflow, its Stage state (tender vocabulary) and its workflow instance state (running, paused, cancelled, terminated, finished), live progress graph (read-only rendering of the BPMN with current steps highlighted), assignee per step.
- **Assign workflow (Tender Admin):** pick a published workflow bound to a Stage type; preview its steps (department, role level, default assignee); override assignees before start (picker filtered by department and level, §7.7); start. **Plan limit:** assigning a workflow is when a tender becomes "active" for the concurrent-tender cap — handle `tender_limit_reached` with the upgrade prompt (§10).
- **Override assignee (Tender Admin):** on a running step, choose a new eligible user and give a reason (audit-trailed).
- **Paused instances:** show why (tenant read-only, membership change, delegation); offer no resume control unless the user is entitled.
- **APIs:** `POST/GET /api/v1/tenders/:id/workflows`, `POST .../steps/:stepId/completion|return|assignee-override` (Tender, **Proposed**); published nodes `GET /workflows/:id/versions/:vid/nodes` (Definition, **Built**); assignee picker `GET /api/v1/tenants/:id/members` with filters (Org & Membership, **Built**).

#### C8. Deliverables

- **Content:** Deliverables grouped by Stage and owning department; each shows contributing departments, tiers (prepare / review / approve — some have fewer), Section count and states, evidence roll-up (sound / complete with gaps / partly insufficient / not graded), open comments, owed corrections, dependency hints ("waiting on: Vendor offers").
- **Actions:** open Section; request automated generation of the whole Deliverable (C11) where eligible; Tender Admin: **Abandon** (reason required; work is retained and the workflow moves past it).
- **APIs:** `GET /api/v1/tenders/:id/deliverables`, `POST .../deliverables/:id/abandon` (Tender, **Proposed**).

#### C9. Section workspace (draft and review)

The most important screen. One screen, two modes depending on the step the user holds.

- **Header:** Section title, Deliverable, Stage, department, my role on this step, due/SLA, **evidence grade badge shown first** (UX-4), version selector, required facts checklist (missing required facts are gaps).
- **Left panel — sources:** citations list; click opens the source excerpt (document, page, highlighted span); retrieval set "why these sources" view.
- **Centre — editor:** rich-text editor with citation markers inline; unsupported claims highlighted and labelled (never removed); gap markers ("[information not found: retention period]").
- **Right panel — comments:** threads anchored to a passage and to the content version; replies; who is speaking (person vs "Drafted by AI"); resolve with who/when; unresolved comments on an approved Section show as "owed corrections".
- **Preparator mode actions:** Save draft (with `record_version`); **Ask AI** (C9a); Regenerate section with instruction; Submit for review (completes the step).
- **Reviewer mode actions:** **Approve** (optional comments, recorded as owed corrections); **Return** — choose the target step (any earlier step, UX-15) and add commentary; accept a gap with assumption; Tender Admin also sees **Abandon**.
- **States:** read-only for viewers; "Unverified draft" label when a stream ended without verdict (UX-8); `409` conflict dialog on stale save; fact-conflict prompt when regeneration finds conflicting facts.
- **APIs:** `GET .../sections`, `GET/PUT .../sections/:id/draft`, `GET/POST .../versions`, `POST .../reviews`, `GET/POST .../comments` (Tender, **Proposed**).

##### C9a. Ask AI / generate (assistance mode)

- **Entry points:** "Draft this section", "Improve with instruction", "Answer a question about this tender", "Extract a table".
- **Options:** instruction text; drafting preference (from G4); scope chips (this tender's documents, company history, reference library).
- **Streaming:** text appears progressively (`draft` frames, provisional citations) then a final `verdict` frame replaces provisional citations with verified ones and adds the evidence grade, completeness (missed items) and any degradation markers ("retrieval ran lexical-only"). Show a subtle "verifying…" state between them. An `error` frame ends the stream.
- **Compliance sections:** may return no progressive text and only the final result (blocking verification) — show "Verifying against sources…" with a spinner.
- **Outcome:** inserted as a new unapproved draft version; never auto-submitted (UX-7).
- **Quota:** `429 quota_exhausted` → upgrade prompt (§10) with reset date.
- **APIs:** Tender generation routes `POST .../sections/:id/generations`, `GET .../generations/:id` (Tender, **Proposed**) relaying the LLM streaming contract (SSE `draft` / `verdict` / `error`, LLM LLD §5.6, **Designed**) — FE-Q1.

#### C10. Approve and sign (approver)

- **Order of the screen is fixed:** (1) evidence summary for the Deliverable — grade roll-up, unsupported claims, open gaps, unresolved comments; (2) the **rendered artifact preview** with its hash (exact bytes that will be signed); (3) Approve & Sign.
- **Before signing:** if MFA is older than the tenant window, run step-up re-authentication (§7.11) first.
- **Failure paths with clear messages:** no signature on file → "Upload your signature to approve" with a link to G1 (`422 signature_missing`); step already completed or reassigned → "This step was completed or reassigned; your approval was recorded for audit only" (`409`); content changed after rendering → preview re-renders and pending approval is invalidated.
- **Note in UI copy:** the signature attests internal approval; it is not a legal execution of the contract.
- **APIs:** `POST /api/v1/tenders/:id/deliverables/:id/approval`, `GET .../artifacts/:id` (Tender, **Proposed**).

#### C11. Automated generation (automation mode)

- **Purpose:** generate a whole Deliverable without a prompt; output arrives unapproved and routed to a person.
- **Flow:** start → **outline** ready (human gate): review outline, edit and resubmit (loops) or approve → sections generate with per-section progress and evidence grade → completed artifact version (unapproved).
- **States:** generating; awaiting outline approval (expires after 30 days by default); **suspended — token quota exhausted** (show "Resumes automatically when quota is restored" plus Upgrade; a manual "Resume" is available); failed (reason: scope revoked, inference unavailable, residency capacity, gate expired); cancelled (completed sections remain).
- **Eligibility:** only Deliverables the Domain Profile marks generatable; partially generatable ones allow assistance only — hide automation for them.
- **APIs:** Tender generation routes (**Proposed**) over LLM W-1…W-7 (**Designed**).

#### C12. Gaps

- **Content:** each gap: what is missing or inconsistent, where, how found (intake completeness check, missing Key Tender Information field, missing required fact in a Section, unsupported statement), linked Section/field/clarification, status.
- **Resolve with one of five outcomes:** re-extraction; supplied by a person (value + source note, attributed); awaiting external input (link a clarification or "next document version"); not in scope; **accepted** with a stated assumption (named person; retained permanently).
- **Rule:** no gap blocks work (UX-6); open gaps are carried to the Submission record.
- **APIs:** `GET /api/v1/tenders/:id/gaps`, `POST .../gaps/:id/resolution` (Tender, **Proposed**).

#### C13. Clarification register

- **Columns:** question, raising department, round, issued date, response, response status (accepted / pursuing further), linked gap.
- **Actions:** raise clarification (becomes Tender/BD work to issue), record the client's response, accept, or follow up (creates the next round). Sized for up to ~100 rounds.
- **APIs:** `GET/POST /api/v1/tenders/:id/clarifications`, `PATCH .../:id` (Tender, **Proposed**).

#### C14. Decisions

- List of Stage decisions (bid/no-bid, EOI, prequalification, strategy approval, vendor selection, award outcome) with decider, rationale, inputs, time. Create decision (Tender Admin) with required rationale.

#### C15. Submission record

- Sealed record of what went to the client: included Deliverables with artifact hashes, external inputs, open gaps and clarifications at submission, issuer, time, channel. Issuing it moves the tender to Submitted. Download artifacts.
- **APIs:** `GET /api/v1/tenders/:id/submission` (Tender, **Proposed**).

#### C16. Restriction and access

- **Mark restricted (Tender Admin, Owner):** irreversible — confirm dialog explains that only named people will see it afterwards.
- **Access grants:** list (user, level view / edit / approve, granted by, reason, expiry); add grant (active tenant members only), revoke. Levels rank: approve ⊃ edit ⊃ view.
- **APIs:** Tender ACL `GET/POST/DELETE /api/v1/tenants/:id/tenders/:tenderId/acl[/:userId]` (**Built**) or Tender-fronted routes (FE-Q6).

#### C17. Activity

- Chronological tender history: decisions, transitions, uploads, reviews, approvals, overrides, AI generations (with actor = person or "Automation"). Read-only.

### D. Workflow Designer (Tenant Admin)

#### D1. Workflow list

- Columns: name, key, status (draft / published / archived), active version, has draft, valid, bound Stage type, last published by/at. Filters: search, status, has draft, valid.
- Actions: New workflow (blank, from a **starter**, or upload BPMN); clone; archive (blocked with `ACTIVE_INSTANCES_EXIST` while instances run).
- **Plan limit:** creating or cloning beyond the plan's workflow-template count returns `403 PLAN_QUOTA_EXCEEDED` → upgrade prompt.
- **APIs:** `GET/POST /workflows`, `POST .../clone`, `POST .../archive` (Definition, **Built**).

#### D2. Workflow detail

- Tabs: Overview (description, active version, Stage binding), Versions (history, promote older version = rollback/rollforward), Diff (between two versions), Nodes (human steps with department, role level, default assignees), Usage (running instances count).
- Actions: open draft in editor; publish; export BPMN; promote version.
- **APIs:** `/workflows/:id`, `/versions`, `/versions/:vid/diff/:target`, `/versions/:vid/nodes`, `/versions/:vid/export`, `/versions/:vid/publish`, `/versions/:vid/promote` (Definition, **Built**).

#### D3. BPMN editor

- **Canvas:** Camunda/bpmn-js based; **palette restricted** to the server's allow-list (`GET /bpmn/allowed-elements`); element templates for user tasks (prepare / review / approve), send/receive tasks, connector tasks (from `GET /connectors/registry`), sub-processes, call activities (modules).
- **Lanes = departments:** lane properties pick an IAM department; tasks must sit in a lane.
- **Properties panel:** task name, stage type, default assignee picker (department + level filtered), SLA timer boundary (ISO 8601 duration), message and error boundaries, call-activity module + version pin, `Depts` / `Assignees` mappings, connector inputs/outputs (never credentials — credentials are entered once via a secure form, `POST /connectors/credentials`).
- **Validation:** live validate (`POST /workflows/validate`) with errors pinned to elements (codes such as `SPLIT_WITHOUT_GATEWAY`, `UNSUPPORTED_ELEMENT`, `INVALID_SLA_DURATION`, `CONNECTOR_SECRET_AUTHORED`, `MULTIPLE_PROCESSES`); publish blocked until valid; every task needs a default person before publish.
- **Draft safety:** autosave with `record_version`; concurrent editors get a lock notice; `DRAFT_CONCURRENCY` on publish → reload.
- **APIs:** `/workflows/:id/draft` GET/POST/PUT/DELETE, `/workflows/validate`, `/bpmn/allowed-elements`, `/connectors/registry`, `/connectors/credentials` (Definition, **Built**).

#### D4. Module library

- Reusable processes (platform-global and tenant's own): list, versions, contract (slots, human tasks by `Assignees` key, messages, error codes), usages ("3 workflows use v2; 1 is behind"), publish new version, archive.
- **APIs:** `/modules…` (Definition, **Built**).

#### D5. Starter gallery

- Ready-made BPMN diagrams by category; preview; "Use this starter" opens D3 with its BPMN; "Save as starter" from a published version.
- **APIs:** `/starters…` (Definition, **Built**).

### E. Administration (Tenant Admin, Owner)

#### E1. Users and invitations

- **Header:** seat usage meter — active users + pending invitations vs `licensed_seats`; over-cap warning with grace end date; "Buy seats" (Owner → F3).
- **Users table:** name, email, tenant roles, departments with level, status (active / suspended), MFA enrolled, last login. Cursor-paginated; filters by department, level, role, status.
- **Invite user:** email, full name, initial tenant roles, initial department/level mappings. Returns `202` (invitation pending). At or above the seat cap → `409 seat_limit_reached` → "No seats left — buy more seats" (Owner) or "ask your account owner" (Admin).
- **Pending invitations tab:** list, expiry (7 days), revoke (frees the seat).
- **APIs:** `GET /api/v1/tenants/:id/members`, `POST .../members`, `GET/DELETE .../invitations[/:invId]`, `GET .../seat-usage` (Org & Membership, **Built**).

#### E2. User detail

- **Tenant roles:** multi-select reconcile (`tenant_owner` changes Owner-only); removing the last owner → `422 last_owner_removal`.
- **Department memberships:** add department at level; change level; remove. A demotion or removal that would strand active workflow work returns `409 workflow_resolution_required` → open the **resolution dialog**: list affected workflows and choose *replace delegate* or *stop workflows* per item, then retry.
- **Other actions:** suspend / reactivate membership; remove from tenant (same resolution gate); **Reset MFA** (fails closed with `503` if the identity provider is unreachable — never show success); view profile (read-only).
- **APIs:** `PUT .../members/:userId/roles`, `PUT/DELETE .../departments/:deptId/members/:userId`, `PATCH/DELETE .../members/:userId`, `POST .../users/:userId/removal-resolution`, `POST .../members/:userId/reset-mfa` (Org & Membership, **Built**).

#### E3. Departments

- Activated departments for the tenant from the global catalogue; activate, deactivate, reactivate. Retired catalogue departments cannot receive new members. Custom display labels for the three role levels (e.g. "Engineer / Manager / Director").
- **APIs:** `GET/POST/PATCH /api/v1/tenants/:id/departments…`, `GET/PATCH .../roles/:roleCode`; catalogue `GET /api/v1/departments` (Catalog, **Built**).

#### E4. Single sign-on (Pro, Enterprise)

- Hidden on Starter (plan gate, §10); show an upgrade card instead.
- Configure SAML or OIDC: metadata upload/URL, attribute mapping. On save the backend runs the **region-portability checklist**: critical failures are listed and block saving; warnings require an explicit "Review and confirm" acknowledgement (recorded with the admin's identity).
- Show the Service Provider values the customer's IdP must use (ACS URL, Entity ID, redirect URI on `auth.bcbpsolutions.com`).
- **Local accounts toggle** (Owner only): turn off password login for everyone except break-glass admins; confirm dialog.
- **APIs:** IdP configuration route on Org & Membership (fronting Realm Provisioner RP-6/RP-7) — **Proposed**, FE-Q8; local accounts via `PATCH /api/v1/tenants/:id` (**Built**).

#### E5. SSO group mappings

- Three tables: IdP group → department + level; IdP group → department; IdP group → tenant role (not `member`). Each saved as a full replacement.
- **APIs:** `GET/PUT /api/v1/tenants/:id/group-mappings/{department-roles|departments|tenant-roles}` (Group Mapping, **Built**).

#### E6. Tenant settings

- Name, default locale; **approver MFA freshness** (60–900 s, Owner only, audited); delegation policy (max duration days, review window days, 1–180); residency mode and model tier display (FE-Q10).
- **APIs:** `GET/PATCH /api/v1/tenants/:id` (Org & Membership, **Built**); `GET/PUT /api/v1/delegations/settings` (Delegation, **Built**).

#### E7. Audit log

- Search the tenant's audit trail: time range, actor, action/entry type, target. The searchable window is **plan-gated** (Starter 1 year, Pro 3, Enterprise 7); show the window and an upgrade hint at its edge. Export to file (async job → signed download link valid 7 days).
- **APIs:** `GET /api/v1/audit/events`, `GET .../events/:id`, `POST /api/v1/audit/exports`, `GET .../exports/:id` (Audit Log, **Built**).

#### E8. Domain Profile (tendering configuration)

- Tenant overrides on the platform's tendering Domain: Key Tender Information field extensions/suppressions, document taxonomy, intake steps order, retrieval source weighting, language. Document **skeletons** per Deliverable (Sections, their order, required facts, review tiers) and **rendering templates** (company letterhead).
- Overrides pass an evaluation gate before taking effect; show gate status. Removing a field something else depends on is refused with the dependency named.
- **APIs:** `GET/PUT /api/v1/domains/:domain/overrides/:layer` (Domain Profile Service, **Proposed**).

### F. Plan and Billing (Owner; Admin read-only for F1–F2)

#### F1. Plan and limits

- Current plan, status (trial with days left / active / past due / cancelled), billing interval, next renewal.
- **Limits panel** from the effective entitlement set: workflow templates used/limit, concurrent active tenders used/limit, LLM tokens this period, API requests this period, API rate, audit query window, SSO, branding. Show "Custom" where an Enterprise override applies; `null` limit = "Unlimited".
- **Change plan:** plan comparison table; upgrade is immediate; **downgrade** to Starter is refused while an SSO identity provider is configured — show the blocker and a "move users to local accounts first" guide. Trial upgrade warns that the workspace URL changes (A5).
- Payment and card changes open **Stripe-hosted** pages.
- **APIs:** `GET /api/v1/tenants/:id/entitlements` (Entitlements, **Proposed**); Billing plan-change and checkout routes (**Proposed**, FE-Q9).

#### F2. Usage

- Current period meters (LLM tokens, API requests) with period start/end and reset date; 80% and 100% markers; history by period; Phase 2: breakdown by capability (drafting, extraction, verification, search).
- Usage figures are informational and may lag enforcement by a few minutes — say so.
- **APIs:** `GET /api/v1/tenants/:id/usage` (Usage & Metering, **Proposed**).

#### F3. Seats

- Licensed seats, active users, pending invitations; buy more seats; reduce seats (pre-checked: if the reduction goes below usage, show the over-cap consequence — 30-day grace, invites blocked, no one removed automatically).
- **APIs:** seat-usage (Org & Membership, **Built**); Billing seat change (**Proposed**).

#### F4. Invoices and payment

- Invoices list with download; payment method summary (brand, last four from Stripe); Stripe customer portal link; reactivate a cancelled subscription.

### G. My Profile and Preferences (every user)

| Screen | Content | APIs |
|---|---|---|
| **G1. Profile** | Display name, job title, phone, timezone, locale, professional credentials (key → value list), **signature** upload (image → presigned upload → confirm hash; replace; remove) | User Profile `GET/PATCH /users/:id`, `POST/PUT/DELETE /users/:id/signature` (**Built**) |
| **G2. Availability** | Available / Busy / Out of office with dates, delegate, note shown to colleagues | `PUT /users/:id/availability` (**Built**) |
| **G3. Delegations** | Active delegations I created (scope: all / department / single tender, start, end or open-ended with review date), create (two membership checks), extend, reassign, cancel; "covering for" list | Delegation `GET/POST/DELETE /api/v1/delegations…`, `/extend`, `/reassign` (**Built**) |
| **G4. AI preferences** | Preferred model (from the allowed list for my plan), writing tone (formal / technical / concise / persuasive / neutral), up to 20 prompt templates (≤ 500 chars each), up to 10 always-included context snippets (≤ 1000 chars each); drafting preference | `GET/PUT /users/:id/llm-preferences` (**Built**); `GET/PUT /api/v1/drafting-preferences` (Tender, **Proposed**) |
| **G5. Notifications** | Per event type: channels (email, SMS, in-app, push) and minimum urgency (any / normal / high / critical); mute | `GET/PUT /users/:id/notification-preferences` (**Built**) |
| **G6. Security** | MFA methods, passkeys, recovery codes, password, active sessions — links to the Keycloak account console | Keycloak (**Built**) |

### H. Notifications

#### H1. Notification centre and bell

- Bell with unread count; panel and full page; each item deep-links (normally to C9). Types include: assigned to you, review requested, approval needed, reassigned to you, SLA warning/breach, role granted/revoked, MFA required (new approver grant), password/MFA changed, seat overage, payment past due, subscription cancelled, quota 80%/100%, quota restored, generation outline ready / completed / failed.
- **APIs:** Notification `GET /notifications?unread=true`, mark read (**Proposed**).

### I. System pages

| Page | When |
|---|---|
| Not found | Unknown route, or a restricted tender the user has no grant on (never "access denied" for tenders) |
| No permission | Role-gated screen reached by URL |
| Service temporarily unavailable | `503 <dependency>_unavailable` on a full-page load, with retry |
| Read-only workspace | Mutation attempted in a cancelled tenant |
| Session expired | Refresh token expired (8 h idle / 12 h absolute) — redirect to login, return to the same route |

---

## 7. Shared Components

| # | Component | Behaviour the backend requires |
|---|---|---|
| 7.1 | **Status chips** | Separate vocabularies, never mixed: tender lifecycle (§1.3); Stage state (tender words: in progress, bid, no-bid…); workflow instance (running, paused, cancelled, terminated, finished); section review (draft, in review, returned, approved, abandoned); ticket SLA (on track, warning, breached) |
| 7.2 | **Evidence grade badge** | Section: `SUPPORTED`, `PARTIAL`, `INSUFFICIENT`, `NOT_COMPUTED` ("Not graded" — never green or neutral). Deliverable roll-up: sound / complete with gaps / partly insufficient / not graded. Tooltip: supported, unsupported, miscited, gaps counts |
| 7.3 | **Citation chip and source viewer** | Inline marker → side panel with document, version, page/clause and highlighted span; "provisional" style until the verdict frame |
| 7.4 | **Claim highlights** | Unsupported (flagged, kept), miscited (shown corrected), gap marker |
| 7.5 | **Streaming text renderer** | Renders `draft` deltas, swaps citations on `verdict`, handles `error`, heartbeats every 15 s, "Unverified draft" on drop |
| 7.6 | **Comment thread** | Anchored to text range + content version; replies; author type (person / AI); resolve; "owed correction" state |
| 7.7 | **Assignee picker** | Server-filtered by department ID and role level, shows availability and delegate; never filters client-side only |
| 7.8 | **Version history and diff** | Section versions with author, cause (which comment), AI vs human; side-by-side diff |
| 7.9 | **File uploader** | Presigned PUT direct to storage, SHA-256 computed in browser and sent on confirm, per-file progress, retry |
| 7.10 | **Upgrade prompt** | One component for all plan limits (§10): what limit, current use, plan that lifts it, Owner gets "Upgrade", others get "Ask your account owner" |
| 7.11 | **Step-up MFA modal** | Before approve/sign: if last MFA is older than the tenant window, redirect to Keycloak re-auth (`prompt=login`, `max_age`) and return to the same action |
| 7.12 | **Conflict dialog** | On `409 optimistic_lock_conflict`: show "Someone else changed this", offer reload (and, for long text, a merge view) |
| 7.13 | **Read-only wrapper** | Disables mutations app-wide when `read_only` is present, with a consistent tooltip |
| 7.14 | **Restricted badge** | Lock icon on restricted tenders; grant level shown to the holder |
| 7.15 | **Gap and clarification item** | Shared card with status, linked records, resolution actions |
| 7.16 | **Freshness indicator** | "Updated {as_of}" for cached or polled data |

---

## 8. Real-Time Updates and Data Freshness

- **Live channel:** the **Workflow Stream Gateway** pushes Server-Sent Events to the browser. Delivery tiers: per user, tenant-wide, per department (there is **no per-tender tier** yet, so tender pages refresh on relevant events or poll). Events include task created / completed / deferred / reassigned / SLA warning / SLA breached and instance paused / resumed / cancelled / terminated / finished; generation progress reaches the user who started it.
- **Fallback:** if the SSE connection drops, poll every **30 s** and show the "Live updates paused" banner (§5.1).
- **Caches the UI should expect:** dashboard data may be up to 60 s old (the tender batch read returns `as_of`); role/plan changes take effect within about 60 s; Domain Profile and plan-catalog changes within minutes.
- **AI streaming** is a separate SSE response on the generation request itself (§6 C9a), not the Stream Gateway.

---

## 9. Errors and How to Present Them

| Status / code | Source | Present as |
|---|---|---|
| `401` | Gateway | Session expired → re-login, return to route |
| `403` (role) | Any | "You don't have permission to do this" — and refresh role-dependent UI |
| `403 DENY_TENANT_READ_ONLY` | AuthZ | Read-only banner + disable controls |
| `403 PLAN_QUOTA_EXCEEDED` | Workflow Definition | Upgrade prompt: workflow template limit |
| `404` on a tender | Tender | Not found page (restricted or missing — never distinguish) |
| `409 optimistic_lock_conflict` | All | Conflict dialog (§7.12) |
| `409 idempotency_key_in_flight` | Tender | "Still processing your previous request" — wait, do not resubmit |
| `409 seat_limit_reached` | Org & Membership | Upgrade prompt: seats |
| `tender_limit_reached` | Tender | Upgrade prompt: concurrent tenders |
| `409 workflow_resolution_required` | Org & Membership | Resolution dialog (E2) |
| `409 workflow_step_conflict` / step reassigned | Tender | "This step has moved on" + refresh |
| `409 ACTIVE_INSTANCES_EXIST` | Workflow Definition | "Cannot archive while workflows are running" |
| `422 signature_missing` | Tender | "Upload your signature to approve" → G1 |
| `422 last_owner_removal` | Org & Membership | "A tenant must keep at least one owner" |
| `429 quota_exhausted` | Model Gateway via LLM/Tender | Upgrade prompt: LLM tokens, with reset date and `Retry-After` |
| `429` (rate limit) | Envoy / Tender | "Too many requests — try again in N seconds" (`Retry-After`); at monthly API budget exhaustion, upgrade prompt |
| `503 <dependency>_unavailable` | Any | "We couldn't check this, so nothing was changed. Try again." |
| `503 residency_capacity` | LLM | "AI drafting is temporarily unavailable in your region" (no retry suggestion beyond later) |

**Error body formats differ by service** (FE-Q5): IAM and Tender return `gincommon.ErrorResponse` (`error`, `code`, `status`, `message`, `trace_id`, `request_id`); Workflow Definition and the LLM return RFC-9457 Problem Details (`type`, `title`, `status`, `detail`, `code`, `invalid_params`). Write one adapter that normalises both into `{status, code, message, fields[], traceId}`; always show `traceId` in a "Copy details" affordance for support.

---

## 10. Plan Gating in the UI

| Capability | Starter | Pro | Enterprise | UI behaviour |
|---|---|---|---|---|
| Seats | per seat bought | per seat bought | per seat bought | Seat meter; invite blocked at cap |
| Federated SSO | ✗ | ✓ | ✓ | Hide E4/E5 on Starter; show upgrade card |
| Custom branding | ✗ | logo + colours | logo + colours | Branding settings hidden on Starter |
| Workflow templates | 5 | 50 | Unlimited | Counter on D1; `PLAN_QUOTA_EXCEEDED` |
| Concurrent active tenders | 25 | 250 | Unlimited | Counter on C1; `tender_limit_reached` at assignment |
| LLM tokens / month | 500K | 5M | 25M (custom) | Usage meter; `quota_exhausted`; suspended generations resume automatically |
| API requests / month, rate | 250K, 10 rps | 2.5M, 50 rps | 25M, 200 rps | Rarely user-visible; 429 handling |
| Audit query window | 1 year | 3 years | 7 years | Date picker bounded; hint at edge |
| MFA for all users | per role | per role | can mandate all | Setting shown on Enterprise only |
| Dedicated workflow queue | — | — | ✓ | Not user-visible |

Rules: read plan and flags from the entitlements API (F1) or the `x-plan` / `x-feature-flags` context the app shell loads at start (FE-Q4); **values are configuration and change without a release — never hard-code the numbers in the UI**. Custom Enterprise limits override the table.

---

## 11. API Map

All calls go to `api.bcbpsolutions.com` with the user's bearer token; the gateway validates it and injects identity. Paths below are as the owning service specifies them.

| Service | Used by screens | Key routes | Maturity |
|---|---|---|---|
| **Org & Membership** (IAM) | A2, E1–E3, E6, C7 picker, F3 | `GET /api/v1/public/tenants/resolve`; `/api/v1/tenants/:id` (P-1/P-2); `/members` (P-4…P-8, P-28, P-34); `/invitations` (P-30/P-31); `/departments` (P-3, P-9…P-11, P-24/P-25); `/roles` (P-12/P-13); `/seat-usage` (P-27); `/users/:userId/removal-resolution` (P-26) | **Built** |
| **User Profile** (IAM) | B1 header, G1, G2, G4, G5, avatars everywhere | `GET/PATCH /api/v1/users/:id`; `POST /api/v1/users:batch`; `/availability`; `/llm-preferences`; `/notification-preferences`; `/signature` | **Built** |
| **Delegation** (IAM) | G3, E6 | `GET/POST /api/v1/delegations`, `DELETE /:id`, `/:id/extend`, `/:id/reassign`, `/settings` | **Built** |
| **Group Mapping** (IAM) | E5 | `/api/v1/tenants/:id/group-mappings/{department-roles,departments,tenant-roles}` | **Built** |
| **Tender ACL** (IAM) | C16 | `GET/POST /api/v1/tenants/:id/tenders/:tenderId/acl`, `DELETE …/acl/:userId` | **Built** (FE-Q6) |
| **Audit Log** (IAM) | E7 | `GET /api/v1/audit/events[/:id]`; `POST/GET /api/v1/audit/exports[/:id]` | **Built** |
| **Catalog** (IAM) | E3 | `GET /api/v1/departments[/:id]` | **Built** |
| **Keycloak** | A3, A4, G6, step-up MFA | OIDC authorization code + PKCE; `prompt=login`, `max_age` for step-up | **Built** |
| **Workflow Definition** | D1–D5, C7 | `/workflows…`, `/modules…`, `/starters…`, `/bpmn/allowed-elements`, `/connectors/registry`, `/connectors/credentials` | **Built** |
| **Workflow Execution** | B1 | Tickets/tasks read for the dashboard; instance and task state | **Designed** (design repo; FE-Q2) |
| **Workflow Stream Gateway** | B1, C7, C9, C11 | SSE stream | **Designed** (FE-Q3) |
| **Tender Service** | C1–C17, G4 | `/api/v1/tenders…` (list, batch, acceptance, documents, key-information, workflows/steps, deliverables, sections, reviews, comments, generations, extractions, gaps, clarifications, decisions, restriction, artifacts, submission), `/api/v1/drafting-preferences` | **Proposed** (Tender HLD v0.8; no LLD yet) |
| **LLM Retrieval & Generation** | C9a, C11 (via Tender) | Streaming contract (`draft` / `verdict` / `error`), artefact and generation shapes, W-1…W-7 semantics | **Designed** (FE-Q1) |
| **Domain Profile** | E8 | `/api/v1/domains/:domain/overrides/:layer` | **Proposed** |
| **Entitlements** (Commercial) | F1, shell | `GET /api/v1/tenants/:id/entitlements` | **Proposed** |
| **Usage & Metering** (Commercial) | F2 | `GET /api/v1/tenants/:id/usage` | **Proposed** |
| **Billing** (Commercial) | A1, F1, F3, F4 | Checkout, plan change, seat change, invoices, portal (Stripe-hosted pages) | **Proposed** (FE-Q9) |
| **Notification** | H1 | `GET /notifications?unread=true`, mark read | **Proposed** |
| **Signup Service** | A1 | Trial and direct paid signup | **Proposed** |

**Request conventions to build once:** bearer token; `Idempotency-Key` on creating POSTs (UUID per user intent, reused on retry); `record_version` echoed on updates; `Accept-Language` from the user's locale; one error adapter (§9); retries only for idempotent calls and `503`, never for `409`/`422`.

---

## 12. Frontend Architecture — React Micro-frontends

The web app is built in **React** as a set of **micro-frontends** composed at runtime by a host **shell**. This section fixes the split, the contracts between the pieces and the rules that keep them consistent. Choices marked *proposed* are defaults for the frontend team to confirm (FE-Q15 to FE-Q18).

### 12.1 Principles

| # | Principle | Why |
|---|---|---|
| MFE-1 | **Split by business domain, not by page type.** Each remote matches a backend bounded context and is owned by one team | The same seams the backend uses (IAM, Workflow, Tender, LLM via Tender, Commercial); a backend change lands in one remote |
| MFE-2 | **The shell owns everything cross-cutting exactly once**: authentication, session context, layout and navigation, banners, notifications, the live-update connection, i18n/RTL, error boundary | The UX rules in §3 and §5 must behave identically everywhere |
| MFE-3 | **Remotes never talk to each other directly.** They communicate through the URL first, then through the shell's typed event bus | Independent deploys stay independent |
| MFE-4 | **No shared global state store.** Each remote owns its server-state cache; the shell exposes read-only session context | Avoids hidden coupling and version lock-step |
| MFE-5 | **Shared code is versioned packages, not copy-paste.** Design system, API client and contracts are published libraries; React and a few runtime singletons are shared at runtime | One evidence badge, one error adapter, one upgrade prompt |
| MFE-6 | **Each remote deploys on its own** and must keep working against the shell's current and previous contract version | Matches the backend's one-repo-per-service, independent-release model |

### 12.2 Composition

```mermaid
flowchart TB
    subgraph SHELL["shell (host) — app.bcbpsolutions.com"]
        AUTH["Auth: OIDC + PKCE with Keycloak<br/>token in memory · refresh · step-up MFA"]
        CTX["Session context<br/>user · tenant · roles · departments · plan · flags · read_only"]
        LAYOUT["Layout · navigation · banners · notifications bell"]
        SSE["Live-update connection<br/>(Stream Gateway SSE, multiplexed)"]
        BUS["Typed event bus"]
        I18N["i18n · locale · RTL"]
    end

    DASH["mfe-dashboard<br/>B1"]
    TEND["mfe-tenders<br/>C1–C8, C12–C17"]
    DRAFT["mfe-drafting<br/>C9, C9a, C10, C11"]
    WF["mfe-workflow-designer<br/>D1–D5"]
    ADMIN["mfe-admin<br/>E1–E8"]
    BILL["mfe-billing<br/>F1–F4"]
    PROF["mfe-profile<br/>G1–G6"]

    SHELL --> DASH & TEND & DRAFT & WF & ADMIN & BILL & PROF

    LIBS["Shared packages<br/>@bcbp/ui · @bcbp/api-client · @bcbp/shell-contract<br/>@bcbp/auth-client · @bcbp/i18n · @bcbp/test-kit"]
    LIBS -.-> SHELL & DASH & TEND & DRAFT & WF & ADMIN & BILL & PROF
```

**Composition mechanism (proposed):** Module Federation (Webpack 5 or Rspack) with a **runtime manifest** — the shell fetches `remotes.json` per environment at start and loads each remote's `remoteEntry.js` lazily on first navigation to its routes. Remotes can also run standalone in development with a mock shell (`@bcbp/test-kit`). FE-Q15.

### 12.3 The pieces

| Piece | Owns screens | Backend it talks to | Heavy dependencies kept inside it |
|---|---|---|---|
| **shell** | A2 identifier-first login, A4–A6 onboarding pages, app shell and banners (§5), H1 notifications, I system pages, step-up MFA modal (§7.11) | Org & Membership (resolve), Keycloak, Notification, entitlements/session context, Stream Gateway | OIDC client |
| **mfe-dashboard** | B1 | Workflow Execution (tickets), Tender batch read, User Profile | — |
| **mfe-tenders** | C1–C8, C12–C17 | Tender, Tender ACL, Org & Membership (pickers), Definition (published nodes) | Document viewer, upload with SHA-256 |
| **mfe-drafting** | C9 section workspace, C9a AI assist, C10 approve and sign, C11 automated generation | Tender (relaying LLM streams) | Rich-text editor, streaming renderer, PDF artifact preview |
| **mfe-workflow-designer** | D1–D5 | Workflow Definition | bpmn-js / Camunda modeler |
| **mfe-admin** | E1–E8 | Org & Membership, Group Mapping, Catalog, Delegation (settings), Audit Log, Domain Profile, IdP configuration | — |
| **mfe-billing** | F1–F4 | Entitlements, Usage & Metering, Billing, Org & Membership (seat usage) | Stripe-hosted redirects only |
| **mfe-profile** | G1–G6 | User Profile, Delegation, Tender (drafting preference), Keycloak account console | Signature image upload |

Not in this app: **A1 sign-up** lives on the marketing site (web/growth team), and **A3 Keycloak pages** are a Keycloak theme (separate repository, FE-Q14).

Why `mfe-drafting` is separate from `mfe-tenders`: it carries the heaviest code (editor, SSE streaming, PDF preview), the highest UX risk and the tightest coupling to the LLM contract, and it changes on a different cadence. It is entered from tender pages and from dashboard tickets by URL.

### 12.4 Routing ownership

The shell owns the top level; each remote owns everything below its mount point with its own nested router.

| Path prefix | Owner |
|---|---|
| `/login`, `/onboarding/*`, `/t/:slug/notifications`, error pages | shell |
| `/t/:slug/dashboard/*` | mfe-dashboard |
| `/t/:slug/tenders/*` except the two below | mfe-tenders |
| `/t/:slug/tenders/:tenderId/deliverables/:delId/sections/*`, `/…/deliverables/:delId/approval`, `/t/:slug/tenders/:tenderId/generations/*` | mfe-drafting |
| `/t/:slug/workflows/*` | mfe-workflow-designer |
| `/t/:slug/admin/*` | mfe-admin |
| `/t/:slug/billing/*` | mfe-billing |
| `/t/:slug/me/*` | mfe-profile |

Rules: one shared router instance (`react-router` as a runtime singleton); remotes navigate with `shell.navigate()` or `<ShellLink>` using paths, never by importing another remote; the route table in §4.3 is the cross-team contract, and changing a path is a versioned contract change because notifications and emails deep-link to it.

### 12.5 Shell contract (`@bcbp/shell-contract`)

The only API a remote may use from the shell. Versioned with semantic versioning; the shell supports the current and previous major version.

| Member | Purpose |
|---|---|
| `session` | Read-only: `user` (id, name, locale, timezone), `tenant` (id, slug, plan, status, trial end), `tenantRoles[]`, `departments[]` (`{departmentId, level}`), `featureFlags[]`, `readOnly`, `entitlements` (limits), `mfaFreshnessSeconds`, `lastMfaAt` |
| `onSessionChange(cb)` | Fires when roles, plan, flags or read-only change (refreshed about every 60 s and on relevant events) |
| `getAccessToken()` | For `@bcbp/api-client` only; remotes never store or log tokens |
| `requireFreshMfa(): Promise` | Runs step-up re-authentication if `lastMfaAt` is older than the tenant window, then resolves (§7.11) |
| `navigate(path)`, `<ShellLink>` | Cross-remote navigation by path |
| `showUpgradePrompt({limit, used, max, requiredPlan})` | The one upgrade prompt (§7.10, §10) |
| `toast()`, `confirm()` | Shared feedback |
| `live.subscribe(topics, handler)` | Live-update events from the single Stream Gateway connection (§12.7) |
| `bus.publish / bus.subscribe` | Typed cross-remote events (§12.6) |
| `i18n` | Current language, direction (`ltr` / `rtl`), formatters for dates (user timezone), numbers, currency |
| `telemetry` | Page views, errors with `traceId`, Web Vitals |

Each remote exposes from its `remoteEntry`: `routes` (a lazy React element per mount point), `navItems` (label, icon, path, required roles or plan feature) so the shell builds navigation without hard-coding, and optional `widgets` (for example a "my tasks on this tender" widget the tenders remote embeds from the dashboard remote by contract, not by import).

### 12.6 Cross-remote events

URL first: anything a user could bookmark goes in the URL. The event bus is for "something changed, refresh if you care". Payloads are identifiers only, never full objects.

| Event | Published by | Typical subscribers |
|---|---|---|
| `tender.changed {tenderId}` | mfe-tenders, mfe-drafting | mfe-dashboard |
| `section.reviewed {tenderId, sectionId}` | mfe-drafting | mfe-tenders, mfe-dashboard |
| `deliverable.approved {tenderId, deliverableId}` | mfe-drafting | mfe-tenders, mfe-dashboard |
| `profile.changed {userId}` | mfe-profile | shell (avatar, availability), mfe-dashboard |
| `delegation.changed {userId}` | mfe-profile | mfe-dashboard |
| `entitlements.changed` | mfe-billing | shell (refresh session, banners) |
| `members.changed` | mfe-admin | shell (seat banner) |

Every event type and payload is declared in `@bcbp/shell-contract`; an undeclared event fails the build.

### 12.7 Data and live updates

- **Server state:** TanStack Query (React Query) inside each remote, with query keys namespaced by remote. No Redux-style global store across remotes (MFE-4).
- **API client (`@bcbp/api-client`):** one fetch wrapper used by every remote: bearer token from the shell; `Idempotency-Key` helper bound to a user intent; `record_version` round-trip; `Accept-Language`; the error adapter that normalises `gincommon.ErrorResponse` and RFC-9457 Problem Details (§9) and routes `401` to re-login, `DENY_TENANT_READ_ONLY` to the read-only state, and plan-limit codes to `showUpgradePrompt`. Typed clients are **generated from OpenAPI** for Built services and hand-written against mocks for Proposed ones (regenerated when their specs land).
- **No BFF at launch:** remotes call the domain services through the gateway directly, the same way the backend exposes them. A BFF can be added per remote later if a screen needs aggregation the backend does not provide (the dashboard is the likely first candidate — FE-Q16).
- **Live updates:** the shell holds **one** Stream Gateway SSE connection and fans events out through `live.subscribe`; remotes invalidate their React Query caches on relevant events. If the connection drops, the shell switches every subscriber to 30-second polling and shows the banner (§5.1).
- **AI streaming** is not on that connection: `mfe-drafting` opens its own SSE response per generation request (§6 C9a).

### 12.8 Shared packages

| Package | Content | Notes |
|---|---|---|
| `@bcbp/ui` | Design system: tokens (light/dark, LTR/RTL), primitives, and the domain components of §7 — status chips, evidence badge, citation chip, comment thread, assignee picker, uploader, conflict dialog, read-only wrapper, restricted badge, freshness indicator | Storybook; visual regression; logical CSS properties for RTL |
| `@bcbp/api-client` | Fetch wrapper, error adapter, idempotency and optimistic-lock helpers, generated typed clients | One major version across remotes at a time |
| `@bcbp/shell-contract` | TypeScript types for the shell API, events and live topics | Breaking change = major version, supported for one overlap release |
| `@bcbp/auth-client` | Used by the shell only; remotes get tokens through the contract | Keeps token handling in one place |
| `@bcbp/i18n` | Message catalogues, formatters, RTL helpers | Catalogues per remote, loaded lazily |
| `@bcbp/test-kit` | Mock shell, MSW handlers, fixtures per persona (owner, tender admin, preparator, reviewer, approver) and per plan | Lets every remote run standalone |

**Runtime singletons** shared through Module Federation: `react`, `react-dom`, `react-router`, `@tanstack/react-query`, `@bcbp/ui` (so one theme and one portal root), `@bcbp/shell-contract`. Version ranges are pinned to one major; a remote built against an unsupported major is refused by the shell at load and shows a "module needs updating" placeholder instead of breaking the page.

### 12.9 Security in the browser

- Tokens live **in memory in the shell**, never in `localStorage` or `sessionStorage`; refresh on expiry; remotes never read or log them.
- Strict Content Security Policy; remotes are loaded only from the allow-listed asset origin in the manifest; Subresource Integrity on remote entries where the tooling supports it.
- Card data never enters our DOM — Stripe-hosted pages only (`mfe-billing`).
- Never send identity in request bodies (UX-1); never cache restricted-tender data beyond the page.
- Errors shown to users carry `traceId`, never stack traces or tokens.

### 12.10 Repositories, build and deployment (proposed)

- **One repository per remote plus one for the shell and one for shared packages**, mirroring the backend's one-repo-per-service policy, under the same GitHub organisation (`BCBP-SOLUTIONS-FZC-LLC`): `web-shell`, `web-mfe-dashboard`, `web-mfe-tenders`, `web-mfe-drafting`, `web-mfe-workflow-designer`, `web-mfe-admin`, `web-mfe-billing`, `web-mfe-profile`, `web-packages`. A monorepo (Nx or Turborepo) is the alternative if one team owns most remotes at first (FE-Q17).
- **CI per repo:** type-check, lint, unit tests, contract test against `@bcbp/shell-contract`, Storybook build (packages), Playwright smoke against the composed app in a preview environment, bundle-size budget.
- **Deploy:** static assets to S3 behind CloudFront (region `ap-south-1` today), immutable versioned paths per build; promote by updating the environment's `remotes.json`; roll back by pointing it at the previous version. Environments match the backend: dev → staging → prod.
- **Performance budgets:** shell ≤ 200 KB gzipped initial JS; each remote loaded on demand; `mfe-workflow-designer` and `mfe-drafting` may be larger but load only on their routes; dashboard interactive within the backend's 2-second target.

### 12.11 Team ownership (proposed)

| Remote | Suggested owner | Backend counterpart |
|---|---|---|
| shell, `@bcbp/*` packages | Frontend platform team | IAM, Platform |
| mfe-dashboard, mfe-workflow-designer | Workflow frontend | Workflow team |
| mfe-tenders, mfe-drafting | Tender frontend | Tender team (and AI team for drafting) |
| mfe-admin, mfe-profile | Identity frontend (or platform team) | IAM team |
| mfe-billing | Commercial frontend (or platform team) | Commercial team |

---

## 13. Build Phasing for the Frontend

Ordered by backend readiness and user value. Wireframe all of Phase 1 first. The shell and shared packages come before any remote, because every remote depends on the shell contract (§12.5), the API client and the design system.

| Phase | Screens | Micro-frontends | Backend readiness |
|---|---|---|---|
| **1 — Foundation** | App shell and banners (§5), A2–A6 login and onboarding, B1 dashboard (with mocks for tickets), G1–G6 profile and preferences, E1–E3 users and departments, E5–E7 group mappings, settings, audit, H1 notifications | shell, `@bcbp/*` packages, mfe-dashboard, mfe-profile, mfe-admin | Mostly **Built** (IAM) |
| **2 — Workflow authoring** | D1–D5 workflow designer, modules, starters | mfe-workflow-designer | **Built** (Definition Service) |
| **3 — Tender core** | C1–C8, C12–C17 tender list, intake, overview, documents, Key Tender Information, assessment, stages, deliverables, gaps, clarifications, decisions, submission, access | mfe-tenders | **Proposed** — wireframe now, build against mocks |
| **4 — Drafting and approval** | C9, C9a, C10, C11 section workspace, AI assist, approve and sign, automated generation | mfe-drafting | **Proposed / Designed** — highest UX risk; prototype early with mocked SSE |
| **5 — Commercial** | A1 sign-up, F1–F4 plan, usage, seats, invoices; E4 SSO configuration; E8 Domain Profile | mfe-billing, mfe-admin (E4, E8); A1 on the marketing site | **Proposed** |

Suggested first wireframes, in order: B1 Dashboard → C9 Section workspace (both modes) → C10 Approve and sign → C3 Tender overview → C5 Key Tender Information → C7 Stages → D3 BPMN editor → E1 Users.

---

## 14. Open Questions for the Frontend

| # | Question | Owner to answer | Blocks |
|---|---|---|---|
| FE-Q1 | Does the browser call the Tender Service for all drafting and receive the LLM's SSE frames relayed unchanged, or call LLM routes directly? The Tender HLD makes Tender the sole LLM connector | Tender + AI team | C9a, C11 build |
| FE-Q2 | Execution Service public API for tickets/tasks (path, filters, pagination, fields) — the Execution LLD is only in the design repo | Workflow team | B1 build |
| FE-Q3 | Stream Gateway SSE contract: endpoint, auth, event names and payloads, recipient tiers, reconnect semantics | Workflow team | Live updates |
| FE-Q4 | How the app shell learns plan, feature flags and `read_only` at start: a "session context" endpoint, or the entitlements API, since gateway-injected headers are not visible to the browser | IAM + Commercial | Banners, gating |
| FE-Q5 | One error format across services, or keep the adapter (§9) | Platform | Error handling |
| FE-Q6 | Access grants: Tender-fronted routes or Tender ACL routes directly (Tender TND-Q2) | Tender + IAM | C16 |
| FE-Q7 | Which roles may assign workflows, override assignees and restrict tenders: IAM gives `tenant_admin` these, the Tender HLD does not (TND-Q4) | Tender + IAM | Permission matrix §2.3 |
| FE-Q8 | Route for IdP (SSO) configuration and the shape of checklist results and acknowledgements | IAM (Org & Membership, Realm Provisioner) | E4 |
| FE-Q9 | Billing API and Stripe flows (Checkout, customer portal, plan-change confirmation) | Commercial | A1, F1–F4 |
| FE-Q10 | Residency mode and model tier: are they tenant settings in the UI, and who owns them (LLM HLD says the Model Gateway; IAM has no attribute) | IAM + AI team | E6 |
| FE-Q11 | Department set: the tendering Domain names seven departments; IAM's catalogue seeds ten with different names — what the tenant sees by default (TND-Q3) | IAM + Tender | E3, pickers |
| FE-Q12 | **Arabic and right-to-left.** Customers are Middle East first, and the client's correspondence language is an extracted field. Is the UI itself bilingual (English/Arabic, RTL) at launch? | Product | Every screen (layout direction) |
| FE-Q13 | Notification Service API and event-type list for G5 preferences | Notification owner | G5, H1 |
| FE-Q14 | Keycloak theme ownership and per-tenant branding delivery | IAM + frontend | A3 |
| FE-Q15 | Micro-frontend composition tooling: Module Federation (Webpack 5 or Rspack) with a runtime manifest, as proposed, or an alternative (single-spa, Vite federation) | Frontend platform team | Shell build |
| FE-Q16 | BFF for the dashboard: aggregate tickets, tender batch and profile server-side, or keep three browser calls | Frontend platform + Workflow + Tender | B1 performance |
| FE-Q17 | Polyrepo (one per remote, as proposed) or monorepo (Nx / Turborepo) | Engineering management | Repo set-up |
| FE-Q18 | Team ownership of each remote (§12.11) | Engineering management | Planning |

---

## 15. Glossary

| Term | Meaning |
|---|---|
| Tenant | A customer company. Each paid tenant has its own login realm and URL `/t/<slug>` |
| Tender | One enquiry and everything produced for it |
| Enquiry | An incoming invitation to tender before it is accepted |
| Stage | A phase of a tender (bid/no-bid, prequalification…), run by one workflow |
| Workflow / template | An admin-authored BPMN process; published versions are immutable |
| Module | A reusable process called from workflows |
| Starter | A ready-made workflow diagram to begin from |
| Node / step | A workflow step for a department and role level |
| Ticket | A step on its assignee's dashboard |
| Deliverable | A document a Stage produces |
| Section | The unit drafted, reviewed and approved |
| Artifact | The rendered, immutable, signed document of an approved Deliverable |
| Submission record | The sealed record of what was sent to the client |
| Key Tender Information | ~70 extracted fields with provenance |
| Risk Profile | Derived assessment feeding the bid/no-bid recommendation |
| Gap | Something missing or contradictory, with a tracked resolution |
| Clarification register | The question/response exchange with the client, in rounds |
| Evidence grade | How well AI-generated content is supported by sources |
| Citation | A link from generated text to a source passage |
| Assistance / Automation mode | AI on request / AI producing a whole Deliverable for review |
| Outline gate | The human approval of an AI outline before full generation |
| Restricted tender | Visible only to individually granted people |
| Delegation | Out-of-office coverage of one user's work by another |
| Preparator / Reviewer / Approver | The three department role levels |
| Tender Admin / Tenant Admin / Tenant Owner | Business role over tenders / configuration role / account owner |
| Plan | Starter, Pro or Enterprise; decides features and limits |
| Read-only grace | 30 days after a subscription is cancelled: view only |

---

*End of document.*
