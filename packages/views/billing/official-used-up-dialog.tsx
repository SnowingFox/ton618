import * as React from "react";
import type { BillingAccount } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@ton618/ui";
import { openModelPicker } from "../model-picker/model-picker";
import { creditsNoticeCopy } from "./credits-model";

/** Instead of the ways to pay, when paying doesn't help: the service's cap for Official models is reached (TON-490). */
export function OfficialUsedUpDialog({ account, open, onOpenChange }: {
  account: BillingAccount;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const copy = creditsNoticeCopy(account, ["official"]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="official-used-up" className="sm:max-w-[420px]">
        <DialogHeader>
          <DialogTitle>{copy?.title}</DialogTitle>
          <DialogDescription className="text-caption leading-relaxed">{copy?.body} Your message stays in the box.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              onOpenChange(false);
              openModelPicker();
            }}
          >
            {copy?.alternative?.label}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
