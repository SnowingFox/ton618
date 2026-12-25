import * as React from "react";
import {
  queryKeys,
  registerClientStateResetListener,
  useCaptains,
  useCore,
  useFleetSummary,
  useThreads,
  type CaptainCard,
  type Thread,
} from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Skeleton, toast } from "@ton618/ui";
import { onDeletionStart, supersedeDeletions } from "../common/deletion-attempt";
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
onDeletionStart(() => emit(null));
registerClientStateResetListener(() => emit(null)); // another person or workspace

/** Every "Delete captain" asks here, and nothing is deleted before the answer (TON-498). */
export function askToDeleteCaptain(captain: CaptainToDelete): void {
  supersedeDeletions(); // a late answer about another captain must not ask over this question
  emit(captain);
}

/** The captain that the open question is about, for tests and non-React callers. */
export function captainInQuestion(): string | null {
  return asked?.id ?? null;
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
  const nav = useNavigation();
  const { queryClient } = useCore();
  const editing = useCaptainDialogState();
  const editingRef = React.useRef(editing);
  editingRef.current = editing;
  const { remove } = useDeleteAskingAboutSandbox("captain");
  const fleet = useFleetSummary({ enabled: current !== null });
  const captains = useCaptains({ enabled: current !== null }).data;
  const threads = useThreads(SIDEBAR_ALL_THREADS_PARAMS, { enabled: current !== null }).data;

  // What is known of it now: the socket keeps the thread list newer than the captains.
  const known = [captains, threads].flatMap((rows: readonly Thread[] | undefined) => rows?.find((t) => t.id === current?.id) ?? []);
  const now = known.reduce<Thread | undefined>((a, b) => (a && Date.parse(a.updatedAt) > Date.parse(b.updatedAt) ? a : b), undefined);
  const captain = now ?? current;
  const terms = captain && JSON.stringify(deletionFacts(captain, undefined));

  // The question ends when it is no longer about what the person was asked: the captain is gone, or other things go with it.
  const start = React.useRef<{ asked: CaptainToDelete; listed: boolean; terms: string | null } | null>(null);
  if (!current) start.current = null;
  else if (start.current?.asked !== current) start.current = { asked: current, listed: false, terms }; // as first shown: the row that asked can be older
  if (start.current && now) start.current.listed = true;
  const gone = Boolean(start.current?.listed && !now);
  const changed = Boolean(start.current && start.current.terms !== terms);
  React.useEffect(() => {
    if (gone || changed) emit(null);
    if (changed && !gone) toast.message("The captain was changed, so nothing was deleted. Ask again to see what goes with it now.");
  }, [gone, changed]);

  const confirm = () => {
    if (!captain || gone || changed) return;
    const { id, title } = captain;
    emit(null);
    const cards = () => queryClient.getQueryData<CaptainCard[]>(queryKeys.captains.all) ?? [];
    const rows = sidebarCaptains(cards(), queryClient.getQueryData<Thread[]>(queryKeys.threads.list(SIDEBAR_ALL_THREADS_PARAMS)) ?? []);
    const wasOpen = isPathnameForThread(nav.pathname, id);
    remove(
      id,
      (onPage) => {
        const settings = getCaptainSettingsState();
        if (settings.open && settings.captainId === id) closeCaptainSettings();
        const form = editingRef.current;
        if (form.open && form.mode === "edit" && form.captainId === id) closeCaptainDialog();
        if (!wasOpen || !onPage) return;
        const left = new Set(cards().map((c) => c.id)); // another one can be gone by now
        const next = captainAfter(rows.filter((c) => c.id === id || left.has(c.id)), id);
        nav.replace(next ? captainRoutePath(next) : "/new"); // Back must not lead to a page that is gone
      },
      title,
    );
  };

  const crew = captain && fleet.data ? crewNow(fleet.data, captain.id) : undefined;
  const text = captain && { title: captain.title, noun: threadNoun(captain), facts: deletionFacts(captain, crew) };
  const last = React.useRef(text); // the text stays while the dialog closes
  if (text) last.current = text;
  const { title, noun, facts } = last.current ?? { title: "", noun: "captain", facts: undefined };
  // Not the button: the Enter that chose the menu row, pressed twice, must not delete.
  const popup = React.useRef<HTMLDivElement>(null);

  return (
    <Dialog open={current !== null} onOpenChange={(open) => !open && emit(null)}>
      <DialogContent ref={popup} initialFocus={popup} forceBackdrop className="sm:max-w-[420px]" data-slot="delete-captain-dialog">
        <DialogTitle className="truncate pr-6 leading-tight">Delete {title || noun}?</DialogTitle>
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
