import * as React from "react";
import { CheckCircle2, ExternalLink, Info, Plus, ShieldAlert, X } from "lucide-react";
import {
  useAuthMe,
  useBillingAccount,
  useBillingPlans,
  useBootstrap,
  useCreateBillingPortal,
  usePlatform,
} from "@ton618/core";
import { Pressable, Button, DotGridLoader, cn, toast } from "@ton618/ui";
import {
  AddCreditsDialog,
  BillingLedgerTable,
  BillingPolicyCard,
  BillingUnavailableNotice,
  PlanAllowancesCard,
  PlanComparisonGrid,
  billingCheckoutAvailable,
  canManageBilling,
  openBillingExternalUrl,
} from "../billing/billing-shared";
import { hasIncludedPlan } from "../billing/billing-checkout-model";
import { useNavigation } from "../navigation";
import { SettingsPageHeader } from "./settings-page-header";

export function BillingSettings(): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();
  const meQuery = useAuthMe();
  const bootstrapQuery = useBootstrap();
  const accountQuery = useBillingAccount();
  const plansQuery = useBillingPlans();
  const billingPortal = useCreateBillingPortal();

  const [addCreditsOpen, setAddCreditsOpen] = React.useState(false);
  const [bannerDismissed, setBannerDismissed] = React.useState(false);

  const billingParam = nav.searchParams.get("billing");
  const showCheckoutBanner =
    !bannerDismissed &&
    (billingParam === "success" || billingParam === "cancelled");

  const account = accountQuery.data;
  const included = hasIncludedPlan(account);
  const official = account?.officialRoutes !== false;
  const workspace = bootstrapQuery.data?.workspace;
  const canManage = canManageBilling(meQuery.data, workspace);
  const showReadOnlyNotice = !meQuery.isLoading && !canManage;
  // No payment provider on this server (TON-106): no buy buttons, one calm notice.
  const checkoutUnavailable = Boolean(account) && !billingCheckoutAvailable(account);
  const canBuy = canManage && !included && billingCheckoutAvailable(account);

  const handleOpenStripePortal = () => {
    if (!canManage || billingPortal.isPending) return;
    billingPortal.mutate("/settings/billing", {
      onSuccess: ({ portalUrl }) => {
        if (portalUrl) openBillingExternalUrl(portalUrl, platform);
      },
      onError: (err) => toast.error(err.message),
    });
  };

  const handleDismissBanner = () => {
    setBannerDismissed(true);
    if (billingParam) {
      const next = new URLSearchParams(nav.searchParams);
      next.delete("billing");
      const search = next.toString();
      nav.replace(search ? `${nav.pathname}?${search}` : nav.pathname);
    }
  };

  const billingDescription = [
    "Plan",
    "included machine minutes",
    official ? "model credits" : "",
    !included ? "balance" : "",
    "and ledger.",
  ]
    .filter(Boolean)
    .join(", ");

  return (
    <div className="@container flex min-w-0 flex-col gap-6">
      <SettingsPageHeader
        title="Billing"
        description={billingDescription}
        actions={
          canManage && account && !included ? (
            <div className="flex flex-wrap items-center gap-2">
              {account?.stripeConfigured && account.hasStripeCustomer && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={billingPortal.isPending}
                  onClick={handleOpenStripePortal}
                >
                  {billingPortal.isPending ? (
                    <DotGridLoader size={10} />
                  ) : (
                    <ExternalLink className="size-3.5" />
                  )}
                  <span>Manage in Stripe</span>
                </Button>
              )}
              {!checkoutUnavailable && (
                <Button variant="outline"
                  type="button"
                  size="sm"
                  disabled={accountQuery.isLoading || !account}
                  onClick={() => setAddCreditsOpen(true)}
                >
                  <Plus className="size-3.5" />
                  <span>Add credits</span>
                </Button>
              )}
            </div>
          ) : undefined
        }
      />

      {accountQuery.isError && (
        <div
          role="alert"
          className="-mt-2 rounded-[var(--radius-card)] bg-destructive-soft/60 px-3.5 py-2.5 text-caption text-destructive"
        >
          {accountQuery.error.message}
        </div>
      )}

      {account && !included && showCheckoutBanner && (
        <div
          role="status"
          className={cn(
            "flex items-center justify-between gap-3 rounded-[var(--radius-card)] px-3.5 py-2.5 text-caption",
            billingParam === "success"
              ? "bg-section text-foreground"
              : "bg-section text-muted-foreground-1",
          )}
        >
          <div className="flex min-w-0 items-center gap-2">
            {billingParam === "success" ? (
              <CheckCircle2 className="size-4 shrink-0 text-muted-foreground-1" />
            ) : (
              <Info className="size-4 shrink-0 text-muted-foreground-2" />
            )}
            <span>
              {billingParam === "success"
                ? "Checkout complete. Your workspace plan and credit balance have been updated."
                : "Checkout was cancelled. No charges were made."}
            </span>
          </div>
          <Pressable
            type="button"
            aria-label="Dismiss notice"
            onClick={handleDismissBanner}
            className="flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
          >
            <X className="size-3.5" />
          </Pressable>
        </div>
      )}

      {checkoutUnavailable && !included && <BillingUnavailableNotice className="-mt-2" />}

      {showReadOnlyNotice && account && !included && (
        <div className="flex items-start gap-2.5 rounded-[var(--radius-card)] bg-section px-3.5 py-2.5 text-caption">
          <ShieldAlert className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="font-medium text-foreground">
              Read-only billing view
            </span>
            <span className="text-micro text-muted-foreground-2">
              You’re a workspace member. Ask a workspace owner or admin to switch plans, add credits, or change billing policies.
            </span>
          </div>
        </div>
      )}

      <PlanAllowancesCard
        account={account}
        loading={accountQuery.isLoading}
        canManage={canManage}
        onAddCredits={canBuy ? () => setAddCreditsOpen(true) : undefined}
      />

      <PlanComparisonGrid
        plans={plansQuery.data}
        account={account}
        loading={accountQuery.isLoading || plansQuery.isLoading}
        canManage={canManage}
        returnUrl="/settings/billing"
      />

      {!accountQuery.isLoading && !included && (
        <BillingPolicyCard
          account={account}
          workspace={workspace}
          loading={false}
          canManage={canManage}
        />
      )}

      <BillingLedgerTable title="Recent ledger" skeletonRows={6} />

      <AddCreditsDialog
        open={canBuy && addCreditsOpen}
        onOpenChange={setAddCreditsOpen}
        stripeConfigured={Boolean(account?.stripeConfigured)}
        available={canBuy}
        official={official}
        returnUrl="/settings/billing"
      />
    </div>
  );
}
