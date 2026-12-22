import * as React from "react";
import { Square } from "lucide-react";
import { useKillCloudSandbox } from "@ton618/core";
import { DropdownMenuItem, toast } from "@ton618/ui";
import { notSavedError } from "../cloud/cloud-files-model";

/**
 * "End sandbox" in the Cloud menu, with its confirmation. Its files are saved first; when they
 * can't be, the server keeps the sandbox and the item says why and offers to delete them (TON-362).
 */
export function EndSandboxItem({
  sandboxId,
  onError,
}: {
  sandboxId: string;
  onError: (e: Error) => void;
}): React.JSX.Element {
  const kill = useKillCloudSandbox();
  const [confirm, setConfirm] = React.useState(false);
  const [notSaved, setNotSaved] = React.useState<string | null>(null);
  const label = !confirm
    ? "End sandbox"
    : kill.isPending
      ? "Saving files…"
      : notSaved !== null
        ? "End and delete its files"
        : "Confirm: end sandbox";
  const end = () => {
    if (!confirm) return setConfirm(true);
    kill.mutate(
      { id: sandboxId, discard: notSaved !== null },
      {
        onSuccess: () => toast.success("Sandbox ended"),
        onError: (e) => {
          const reason = notSavedError(e);
          if (reason) setNotSaved(reason);
          else onError(e);
        },
      },
    );
  };
  return (
    <>
      <DropdownMenuItem
        data-slot="footer-end-sandbox"
        closeOnClick={false}
        disabled={kill.isPending}
        onClick={end}
        className="text-destructive data-[highlighted]:text-destructive"
      >
        <Square className="size-3.5" />
        <span className="flex-1">{label}</span>
      </DropdownMenuItem>
      {confirm && (
        <p className="px-2 pt-0.5 pb-1.5 text-micro text-muted-foreground-2">
          {notSaved ?? "Its files are saved first, then its disk is deleted. The next message starts a fresh sandbox with them."}
        </p>
      )}
    </>
  );
}
