-- CD-51: plan_trial_profiles — per-plan trial-period limit overrides.
-- PK: (plan_code, profile). Two profiles per plan:
--   trial_specific — default limits applied to new trial tenants (Product-supplied).
--   reduced_plan   — configurable reduced limits for sales/partner/promotional trials.
-- NULL semantics differ from plans: NULL here means "inherit the parent plan's
-- value", not "unlimited". All six rows are seeded with NULLs so the table is
-- populated from day one; Product supplies the actual numbers via
-- PATCH /api/v1/operator/plans/:code/trial-profiles/:profile (CAT-5a).

CREATE TABLE plan_trial_profiles (
    plan_code                   public.tenant_plan  NOT NULL REFERENCES plans(code),
    profile                     TEXT                NOT NULL,
    workflow_template_limit     INT                 CHECK (workflow_template_limit IS NULL OR workflow_template_limit >= 0),
    tender_limit                INT                 CHECK (tender_limit IS NULL OR tender_limit >= 0),
    llm_token_quota_monthly     BIGINT              CHECK (llm_token_quota_monthly IS NULL OR llm_token_quota_monthly > 0),
    api_request_budget_monthly  BIGINT              CHECK (api_request_budget_monthly IS NULL OR api_request_budget_monthly > 0),
    api_rate_limit_rps          INT                 CHECK (api_rate_limit_rps IS NULL OR api_rate_limit_rps > 0),
    record_version              BIGINT              NOT NULL DEFAULT 1,
    created_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),
    PRIMARY KEY (plan_code, profile),
    CONSTRAINT chk_trial_profile_name CHECK (profile IN ('trial_specific', 'reduced_plan'))
);

CREATE TRIGGER touch_plan_trial_profiles
    BEFORE UPDATE ON plan_trial_profiles
    FOR EACH ROW EXECUTE FUNCTION touch_row();

GRANT SELECT, UPDATE ON plan_trial_profiles TO catalog_admin_app;

-- Seed all 6 rows with NULL limits. Product supplies the actual values via CAT-5a.
INSERT INTO plan_trial_profiles (plan_code, profile)
VALUES
    ('starter',    'trial_specific'),
    ('starter',    'reduced_plan'),
    ('pro',        'trial_specific'),
    ('pro',        'reduced_plan'),
    ('enterprise', 'trial_specific'),
    ('enterprise', 'reduced_plan')
ON CONFLICT (plan_code, profile) DO NOTHING;
