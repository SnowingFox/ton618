-- 157_billing_period_anchor.sql (TON-646): the moment from which the periods of an account are counted, a month each. It keeps the day on
-- which the plan began: one of the 31st ends on the last day of a shorter month and goes back to the 31st after it.
-- NULL: not known yet. The next period finds it (billing/periods.go), so nothing is filled in here and no current period changes.
-- An older server that still drains doesn't know the column and leaves it as it is.
ALTER TABLE billing_accounts ADD COLUMN IF NOT EXISTS period_anchor TIMESTAMPTZ;
