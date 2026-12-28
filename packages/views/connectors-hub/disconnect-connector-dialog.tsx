import * as React from "react";
import { useDeleteConnector } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, toast } from "@ton618/ui";

/** Asks before a connector goes: its list of chats goes with it, and only the threads stay. */
export function DisconnectConnectorDialog({
  connectorId,
  botName,
  region,
  open,
  onOpenChange,
  onDisconnected,
}: {
  connectorId: string;
  botName: string;
  region: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDisconnected?: () => void;
}): React.JSX.Element {
  const remove = useDeleteConnector();
  const disconnect = () =>
    remove.mutate(connectorId, {
      onSuccess: () => {
        toast.success(`Disconnected ${botName}`);
        onOpenChange(false);
        onDisconnected?.();
      },
      onError: (err) => toast.error(err.message),
    });
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[400px] flat-overlay">
        <DialogHeader>
          <DialogTitle>Disconnect {botName}?</DialogTitle>
          <DialogDescription>
            Messages sent to {botName} in {region} will stop reaching your managed agent. Its threads are kept.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="destructive" size="sm" disabled={remove.isPending} onClick={disconnect}>
            {remove.isPending ? "Disconnecting…" : "Disconnect"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
