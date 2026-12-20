import * as React from "react";
import {
  useCheckoutCredits,
  usePlatform,
  type BillingAccount,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  Label,
  OptionCard,
  cn,
  toast,
} from "@ton618/ui";
import {
  MIN_TOPUP_MICROS,
  TOPUP_PRESETS_MICROS,
  formatMicros,
  formatMicrosShort,
  parseUsdToMicros,
} from "../admin/admin-format";
import {
  BillingUnavailableNotice,
  applyCheckoutResult,
} from "./billing-plans-model";

export function AddCreditsDialog({
  open,
  onOpenChange,
  stripeConfigured = false,
  available = true,
  official = true,
  returnUrl = "/settings/billing",
  onFunded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  stripeConfigured?: boolean;
  /** False when the server has no payment provider: the dialog explains, never grants. */
  available?: boolean;
  official?: boolean;
  returnUrl?: string;
  onFunded?: (account: BillingAccount | undefined) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const checkoutCredits = useCheckoutCredits();
  const [choice, setChoice] = React.useState<number | "other">(
    TOPUP_PRESETS_MICROS[0]!,
  );
  const [other, setOther] = React.useState("");

  React.useEffect(() => {
    if (open) {
      setChoice(TOPUP_PRESETS_MICROS[0]!);
      setOther("");
    }
  }, [open]);

  const otherMicros = parseUsdToMicros(other);
  const amount = choice === "other" ? otherMicros : choice;
  const otherError =
    choice === "other" && other.trim() !== ""
      ? otherMicros === null
        ? "Enter an amount like 25 or 12.50."
        : otherMicros < MIN_TOPUP_MICROS
          ? `The minimum top-up is ${formatMicrosShort(MIN_TOPUP_MICROS)}.`
          : null
      : null;
  const valid = available && amount !== null && amount >= MIN_TOPUP_MICROS;

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!valid || amount === null || checkoutCredits.isPending) return;
    checkoutCredits.mutate(
      { amountMicros: amount, returnUrl },
      {
        onSuccess: (res) => {
          applyCheckoutResult(res, platform, {
            instantSuccessMessage: `Added ${formatMicrosShort(amount)}${
              res.account
                ? ` · balance ${formatMicros(res.account.balanceMicros)}`
                : ""
            }`,
            onInstantSuccess: (acct) => {
              onFunded?.(acct);
              onOpenChange(false);
            },
          });
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  if (!available) {
    return (
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="sm:max-w-md">
          <div className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>Add credits</DialogTitle>
              <DialogDescription>
                Purchased credits cover machine minutes
                {official ? " and official model calls" : ""} beyond included
                allowances.
              </DialogDescription>
            </DialogHeader>
            <BillingUnavailableNotice />
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => onOpenChange(false)}
              >
                Close
              </Button>
            </DialogFooter>
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add credits</DialogTitle>
            <DialogDescription>
              Purchased credits never expire and cover machine minutes
              {official ? " and official model calls" : ""} beyond included
              allowances.
            </DialogDescription>
          </DialogHeader>

          <div
            className="grid grid-cols-4 gap-1.5"
            role="radiogroup"
            aria-label="Credit amount"
          >
            {[...TOPUP_PRESETS_MICROS, "other" as const].map((opt) => {
              const active = choice === opt;
              return (
                <OptionCard
                  key={String(opt)}
                  selected={active}
                  onClick={() => setChoice(opt)}
                  className={cn(
                    "h-10 rounded-md text-center text-label font-medium tabular-nums",
                    active ? "text-foreground" : "text-muted-foreground-1",
                  )}
                >
                  {opt === "other" ? "Other" : formatMicrosShort(opt)}
                </OptionCard>
              );
            })}
          </div>

          {choice === "other" && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="billing-credits-other">Amount (USD)</Label>
              <Input
                id="billing-credits-other"
                inputMode="decimal"
                autoFocus
                value={other}
                onChange={(e) => setOther(e.target.value)}
                placeholder="25.00"
                aria-invalid={Boolean(otherError)}
                className="tabular-nums"
              />
              <span
                className={cn(
                  "h-4 text-micro",
                  otherError ? "text-destructive" : "text-muted-foreground-2",
                )}
              >
                {otherError ??
                  `Minimum ${formatMicrosShort(MIN_TOPUP_MICROS)}.`}
              </span>
            </div>
          )}

          <p className="text-micro text-muted-foreground-2">
            {stripeConfigured
              ? "Continues to Stripe Checkout to complete payment."
              : "Development server: applies immediately without a payment."}
          </p>

          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpenChange(false)}
            >
              Cancel
            </Button>
            <Button
              variant="outline"
              type="submit"
              disabled={!valid || checkoutCredits.isPending}
            >
              {checkoutCredits.isPending ? (
                <>
                  <DotGridLoader size={10} />
                  <span>{stripeConfigured ? "Redirecting…" : "Adding…"}</span>
                </>
              ) : valid && amount !== null ? (
                stripeConfigured ? (
                  `Continue · ${formatMicrosShort(amount)}`
                ) : (
                  `Add ${formatMicrosShort(amount)}`
                )
              ) : (
                "Add credits"
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
