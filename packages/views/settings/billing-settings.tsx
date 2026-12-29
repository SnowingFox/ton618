import * as React from "react";
import {
  useAuthMe, useBillingAccount, useBillingMode, useBillingPlans, useBootstrap, useCreateBillingPortal, useLimitsHold, usePlanLimits, usePlatform,
  type BillingAccount,
} from "@ton618/core";
import { Button, NoticeAction, Notice, SettingsCard, SettingsRow, Skeleton, buttonVariants, toast } from "@ton618/ui";
import { formatDate, formatMicros } from "../admin/admin-format";
import { hasIncludedPlan } from "../billing/billing-checkout-model";
import {
  AddCreditsDialog, BillingHistory, PlanComparisonGrid, billingCheckoutAvailable, canManageBilling, formatPlanPrice, openBillingExternalUrl,
} from "../billing/billing-shared";
import { EnterpriseCard } from "../billing/enterprise-card";
import { PlanUse } from "../billing/plan-use";
import { SpendingCaps } from "../billing/spending-caps";
import { pauseHint, pauseText } from "../billing/work-pause-model";
import { AppLink, useNavigation } from "../navigation";
import { SettingsPage } from "./settings-page";
import { SettingsRowsSkeleton } from "./settings-rows-skeleton";

/** Settings → Organization → Billing. On a server where no limit holds it says only what was used (TON-630). */
export function BillingSettings(): React.JSX.Element {
  const limits = useLimitsHold();
  const mode = useBillingMode();
  const asking = useBootstrap().isLoading;
  // The first time in this browser: no plans before the server has said that it has any.
  if (!mode && asking) return <SettingsPage title="Billing"><SettingsCard><SettingsRowsSkeleton count={2} /></SettingsCard></SettingsPage>;
  return limits ? <PlanBilling /> : <UseOnly />;
}

function UseOnly(): React.JSX.Element {
  const accountQuery = useBillingAccount();
  const limitsQuery = usePlanLimits();
  const canManage = canManageBilling(useAuthMe().data, useBootstrap().data?.workspace);
  return (
    <SettingsPage title="Billing">
      {accountQuery.isError && !accountQuery.data && <p role="alert" className="text-label text-destructive">{accountQuery.error.message}</p>}
      <PlanUse account={accountQuery.data} limits={limitsQuery.data} loading={accountQuery.isLoading || limitsQuery.isLoading} limited={false} />
      <BillingHistory action={canManage && <SpendingLink />} />
    </SettingsPage>
  );
}

const SpendingLink = () => <AppLink to="/settings/billing/spending" className={buttonVariants({ size: "sm", variant: "ghost" })}>Spending</AppLink>;

/** Plan and balance, what is used, limits, plans, history (TON-622). */
function PlanBilling(): React.JSX.Element {
  const meQuery = useAuthMe();
  const bootstrapQuery = useBootstrap();
  const accountQuery = useBillingAccount();
  const plansQuery = useBillingPlans();
  const limits = usePlanLimits().data;
  const [addCreditsOpen, setAddCreditsOpen] = React.useState(false);

  const account = accountQuery.data;
  const included = hasIncludedPlan(account);
  const canManage = canManageBilling(meQuery.data, bootstrapQuery.data?.workspace);
  const canBuy = canManage && !included && billingCheckoutAvailable(account);

  return (
    <SettingsPage title="Billing">
      <div className="flex min-w-0 flex-col gap-3">
        <CheckoutResult />
        {limits?.pause && <Notice tone="neutral" hint={pauseHint(limits.pause)}>{pauseText(limits.pause)}</Notice>}
        {accountQuery.isError && !account ? (
          <p role="alert" className="text-label text-destructive">{accountQuery.error.message}</p>
        ) : (
          <PlanAndBalance account={account} included={included} canManage={canManage} onAddCredits={canBuy ? () => setAddCreditsOpen(true) : undefined} />
        )}
      </div>

      <PlanUse account={account} limits={limits} loading={accountQuery.isLoading} />
      <SpendingCaps />

      <PlanComparisonGrid
        plans={plansQuery.data}
        account={account}
        loading={accountQuery.isLoading || plansQuery.isLoading}
        canManage={canManage}
        returnUrl="/settings/billing"
      >
        {!included && <EnterpriseCard />}
      </PlanComparisonGrid>

      <BillingHistory
        action={canManage && <SpendingLink />}
      />

      <AddCreditsDialog
        open={canBuy && addCreditsOpen}
        onOpenChange={setAddCreditsOpen}
        stripeConfigured={Boolean(account?.stripeConfigured)}
        available={canBuy}
        official={account?.officialRoutes !== false}
        returnUrl="/settings/billing"
      />
    </SettingsPage>
  );
}

function PlanAndBalance({ account, included, canManage, onAddCredits }: {
  account?: BillingAccount;
  included: boolean;
  canManage: boolean;
  onAddCredits?: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const portal = useCreateBillingPortal();
  const annual = account?.billingInterval === "annual";
  // No payment provider on this server (TON-106): the row says so, and the button is off.
  const closed = Boolean(account) && !billingCheckoutAvailable(account);
  return (
    <SettingsCard>
      <SettingsRow
        title="Plan"
        description={account ? (account.plan.monthlyPriceMicros > 0 && !included ? `Renews ${formatDate(account.periodEnd)}` : undefined) : <Skeleton className="mt-1 h-3 w-24" />}
        control={account ? (
          <>
            <span className="text-label font-medium text-foreground">{account.plan.name}</span>
            <span className="text-label text-muted-foreground-2 tabular-nums">{included ? "Included" : formatPlanPrice(account.plan, annual ? "annual" : "monthly")}</span>
            {canManage && account.stripeConfigured && account.hasStripeCustomer && (
              <Button
                size="sm" variant="outline" disabled={portal.isPending}
                onClick={() => portal.mutate("/settings/billing", {
                  onSuccess: ({ portalUrl }) => { if (portalUrl) openBillingExternalUrl(portalUrl, platform); },
                  onError: (err) => toast.error(err.message),
                })}
              >
                Manage
              </Button>
            )}
          </>
        ) : <Skeleton className="h-4 w-24" />}
      />
      {(!included || Boolean(account?.balanceMicros)) && (
        <SettingsRow
          title="Balance"
          description={!account ? <Skeleton className="mt-1 h-3 w-32" /> : closed && !included ? "Payments aren’t open yet" : "Doesn’t expire"}
          control={account ? (
            <>
              <span className="text-label font-medium text-foreground tabular-nums">{formatMicros(account.balanceMicros)}</span>
              {!included && canManage && <Button size="sm" variant="outline" disabled={!onAddCredits} onClick={onAddCredits}>Add credits</Button>}
            </>
          ) : <Skeleton className="h-7 w-36 rounded-md" />}
        />
      )}
    </SettingsCard>
  );
}

/** After the payment page sent the person back. */
function CheckoutResult(): React.JSX.Element | null {
  const nav = useNavigation();
  const result = nav.searchParams.get("billing");
  if (result !== "success" && result !== "cancelled") return null;
  const dismiss = () => {
    const next = new URLSearchParams(nav.searchParams);
    next.delete("billing");
    const search = next.toString();
    nav.replace(search ? `${nav.pathname}?${search}` : nav.pathname);
  };
  return (
    <Notice tone="neutral" action={<NoticeAction onClick={dismiss}>OK</NoticeAction>}>
      {result === "success" ? "Paid. Your plan and balance are up to date." : "Cancelled. Nothing was charged."}
    </Notice>
  );
}
