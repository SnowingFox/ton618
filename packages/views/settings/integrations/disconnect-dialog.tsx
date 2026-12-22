import type * as React from "react";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@ton618/ui";

/** Asks before a personal account is disconnected: running work loses it at once. */
export function DisconnectDialog({
  open,
  onOpenChange,
  title,
  description,
  pending,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  pending: boolean;
  onConfirm: () => void;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="destructive" size="sm" disabled={pending} onClick={onConfirm}>
            <span className={pending ? "ton-shimmer" : undefined}>Disconnect</span>
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
