import * as React from "react";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DotGridLoader } from "@ton618/ui";
import { openModelPicker } from "../model-picker/model-picker";
import { creditsNoticeCopy, type CreditsAccount, type OfficialOffer } from "./credits-model";

/**
 * Instead of the ways to pay, when a payment for Official models brings nothing: the service's cap is reached (TON-490), there
 * are no such models for this person, or the app doesn't know yet (TON-502).
 */
export function OfficialNoPaymentDialog({ account, offer, checking, onRetry, open, onOpenChange }: {
  account: CreditsAccount;
  offer: Exclude<OfficialOffer, "yes">;
  /** The model list is on its way. */
  checking: boolean;
  onRetry: () => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const paused = offer === "paused" ? creditsNoticeCopy(account, ["official"]) : undefined;
  const title = paused?.title
    ?? (offer === "none" ? "Official has no models for you yet" : checking ? "Checking your models" : "Your models couldn't be loaded");
  const body = paused?.body
    ?? (offer === "none" ? "Pick a model to continue." : checking ? "One moment." : "Try again, or pick another model later.");
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot={offer === "paused" ? "official-used-up" : `official-${offer}`} className="sm:max-w-[420px]">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="text-caption leading-relaxed">{body} Your message stays in the box.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          {offer === "unknown" ? (
            <Button type="button" size="sm" variant="outline" disabled={checking} onClick={onRetry}>
              {checking && <DotGridLoader size={9} />}
              {checking ? "Checking" : "Try again"}
            </Button>
          ) : (
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                onOpenChange(false);
                openModelPicker();
              }}
            >
              {offer === "none" ? "Pick model" : "Pick another model"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
