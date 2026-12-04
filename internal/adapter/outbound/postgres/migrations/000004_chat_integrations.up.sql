-- N-Q7 (Notification C-CAT-2, decided 2026-12-05): Slack/Teams are available on
-- every paid plan. Adds the boolean feature_set grant `chat_integrations` = true
-- to starter, pro and enterprise. Trial profiles carry no feature columns, so
-- nothing changes there (Notification gates trials on the ENT-I1 `state`).
--
-- Numbered 000004 deliberately: 000002/000003 were applied in some environments
-- before being folded into 000001 (PR #36); reusing those numbers would be
-- skipped as "already applied" on such databases.
--
-- Idempotent merge; trg_touch_plans bumps record_version/updated_at only when
-- the row actually changes.
UPDATE public.plans
   SET feature_set = feature_set || '{"chat_integrations": true}'::jsonb
 WHERE code IN ('starter', 'pro', 'enterprise');
