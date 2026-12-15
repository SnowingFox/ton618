-- 039_cli_signed_out_quotas.sql (TON-130): `codex login status` prints "Not logged in" when the
-- CLI is signed out, and the old parser matched "logged in" first, so it stored a subscription
-- with the plan "Not logged in". Settings then showed "Codex · Connected · Not logged in plan"
-- until the next probe. Store those rows as what they are: signed out, no plan.

UPDATE subscription_quotas
SET auth_state = 'signed_out',
    plan_tier = '',
    updated_at = NOW()
WHERE source = 'cli'
  AND (plan_tier ILIKE 'not logged%' OR plan_tier ILIKE '%logged out%' OR plan_tier ILIKE 'not signed in%');
