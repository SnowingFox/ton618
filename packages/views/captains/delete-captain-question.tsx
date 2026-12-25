import * as React from "react";
import { queryKeys, useCore, useFleetSummary, type CaptainCard, type Thread } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Skeleton } from "@ton618/ui";
import { captainRoutePath, isPathnameForThread, useNavigation } from "../navigation";
import { SIDEBAR_ALL_THREADS_PARAMS } from "../shell/sidebar-params";
import { useDeleteAskingAboutSandbox } from "../thread/delete-with-sandbox";
import { threadNoun } from "../thread/use-thread-menu-actions";
import { closeCaptainDialog, useCaptainDialogState } from "./captain-dialog-store";
import { captainAfter, sidebarCaptains } from "./captain-order";
import { closeCaptainSettings, getCaptainSettingsState } from "./captain-settings-store";
import { crewNow, deletionFacts, type CaptainToDelete } from "./delete-captain-model";

let asked: CaptainToDelete | null = null;
const listeners = new Set<() => void>();

function emit(next: CaptainToDelete | null) {
  asked = next;
  for (const l of listeners) l();
}

/** Every "Delete captain" asks here, and nothing is deleted before the answer (TON-498). */
export function askToDeleteCaptain(captain: CaptainToDelete): void {
  emit(captain);
}

/**
 * The question before a captain is deleted. Mounted once, in the app shell: the row, menu or settings that asked are gone
 * as soon as the server says that the captain is, and the page still has to go on.
 */
export function DeleteCaptainDialogHost(): React.JSX.Element {
  const current = React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => asked,
    () => asked,
  );
  const last = React.useRef(current); // the text stays while the dialog closes
  if (current) last.current = current;
  const captain = last.current;

  const nav = useNavigation();
  const { queryClient } = useCore();
  const editing = useCaptainDialogState();
  const editingRef = React.useRef(editing);
  editingRef.current = editing;
  const { remove } = useDeleteAskingAboutSandbox("captain");
  const fleet = useFleetSummary({ enabled: current !== null });

  const confirm = () => {
    if (!current) return;
    const { id } = current;
    emit(null);
    const rows = sidebarCaptains(
      queryClient.getQueryData<CaptainCard[]>(queryKeys.captains.all) ?? [],
      queryClient.getQueryData<Thread[]>(queryKeys.threads.list(SIDEBAR_ALL_THREADS_PARAMS)) ?? [],
    );
    const next = captainAfter(rows, id);
    const wasOpen = isPathnameForThread(nav.pathname, id);
    remove(id, (onPage) => {
      const settings = getCaptainSettingsState();
      if (settings.open && settings.captainId === id) closeCaptainSettings();
      const form = editingRef.current;
      if (form.open && form.mode === "edit" && form.captainId === id) closeCaptainDialog();
      // Back must not lead to a page that is gone.
      if (wasOpen && onPage) nav.replace(next ? captainRoutePath(next) : "/new");
    });
  };

  const noun = captain ? threadNoun(captain) : "captain";
  const crew = captain && fleet.data ? crewNow(fleet.data, captain.id) : undefined;
  const facts = captain ? deletionFacts(captain, crew) : undefined;
  // Not the button: the Enter that chose the menu row, pressed twice, must not delete.
  const popup = React.useRef<HTMLDivElement>(null);

  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && emit(null)}>
      <DialogContent ref={popup} initialFocus={popup} forceBackdrop className="sm:max-w-[420px]" data-slot="delete-captain-dialog">
        <DialogTitle className="truncate pr-6 leading-tight">Delete {captain?.title || noun}?</DialogTitle>
        <DialogDescription render={<div />} className="flex flex-col gap-3">
          <dl className="grid grid-cols-[64px_minmax(0,1fr)] gap-x-3 gap-y-2">
            <Fact label="Deleted">{facts?.deleted}</Fact>
            {facts?.archived !== null && (
              <Fact label="Archived">
                {facts?.archived ?? (fleet.isError ? "Its crew threads." : <Skeleton className="my-1 h-3 w-32 rounded-[3px]" />)}
              </Fact>
            )}
            {facts?.stays && <Fact label="Stays">{facts.stays}</Fact>}
          </dl>
          <p>This can’t be undone.</p>
        </DialogDescription>
        <DialogFooter>
          <Button variant="destructive" size="sm" onClick={confirm}>
            Delete {noun}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <>
      <dt className="text-muted-foreground-2">{label}</dt>
      <dd className="min-w-0 text-foreground/85">{children}</dd>
    </>
  );
}
