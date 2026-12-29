/**
 * "Finish setting up" (TON-196, Capy ref-2; TON-227 primary CTA): a hairline card above the
 * sidebar's bottom bar while steps remain. Title and ×, a thin progress bar with "n of N", the
 * steps with dashed-circle glyphs that turn into checks, and one solid primary action for the next
 * undone step.
 *
 * Steps come from real state (setup-progress.ts). × closes it for this person (stored on the
 * server); the avatar menu's "Finish setting up" opens the same steps again. It goes away by
 * itself once everything is done. While its inputs load, nothing renders: the card only ever
 * appears with the right count, it never pops in empty.
 */
import * as React from "react";
import { Check, X } from "lucide-react";
import { useConnectGitHubIntegration, usePlatform, useWorkspaceStore } from "@ton618/core";
import { Button, CARD_CLASS, cn, toast } from "@ton618/ui";
import { useNavigation } from "../navigation";
import { openNewThreadPalette } from "../threads/new-thread-palette";
import { AddDeviceDialog } from "../machines/devices-section";
import { useSetupItemRuns } from "./setup-items";
import type { SetupStep, SetupProgress } from "./setup-progress";
import { OPEN_SETUP_CHECKLIST_EVENT, openMagpieGuide, useSetupCard } from "./use-setup-state";

/** The dashed ring of an undone step, a quiet check once done. 14px, like the row's text. */
function StepGlyph({ done }: { done: boolean }): React.JSX.Element {
  return done ? (
    <span
      aria-hidden="true"
      className="grid size-3.5 shrink-0 place-items-center rounded-full bg-secondary text-muted-foreground-1"
    >
      <Check className="size-2.5" strokeWidth={2.5} />
    </span>
  ) : (
    <span aria-hidden="true" className="size-3.5 shrink-0 rounded-full border border-dashed border-muted-foreground-3" />
  );
}

export function SetupChecklist({
  progress,
  onAction,
  onClose,
  className,
}: {
  progress: SetupProgress;
  /** The id of the next step. */
  onAction: (step: string) => void;
  onClose?: () => void;
  className?: string;
}): React.JSX.Element {
  const pct = progress.total ? Math.round((progress.done / progress.total) * 100) : 0;
  return (
    <section data-slot="setup-checklist" aria-label="Finish setting up" className={cn(CARD_CLASS, "flex flex-col gap-2.5 px-3 pt-2.5 pb-3", className)}>
      <div className="flex h-6 items-center justify-between gap-2">
        <h2 className="truncate text-label font-medium text-foreground">Finish setting up</h2>
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            aria-label="Close Finish setting up"
            className="-mr-1 grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover"
          >
            <X className="size-3.5" />
          </button>
        )}
      </div>
      <div className="flex items-center gap-2.5">
        <div
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={progress.total}
          aria-valuenow={progress.done}
          aria-label={`${progress.done} of ${progress.total} done`}
          className="h-1 min-w-0 flex-1 overflow-hidden rounded-full bg-secondary"
        >
          <div
            className="h-full rounded-full bg-muted-foreground-2 transition-[width] duration-200 ease-out motion-reduce:transition-none"
            style={{ width: `${pct}%` }}
          />
        </div>
        <span className="shrink-0 text-micro text-muted-foreground-2 tabular-nums">
          {progress.done} of {progress.total}
        </span>
      </div>
      <ul className="flex flex-col gap-1.5">
        {progress.steps.map((step) => (
          <li key={step.id} data-step={step.id} data-done={step.done ? "true" : "false"} className="flex min-w-0 items-center gap-2.5">
            <StepGlyph done={step.done} />
            <span className={cn("min-w-0 truncate text-caption", step.done ? "text-muted-foreground-2" : "text-foreground")}>
              {step.label}
            </span>
          </li>
        ))}
      </ul>
      {progress.next && (
        <Button type="button" variant="primary" size="sm" className="mt-0.5 w-full" onClick={() => onAction(progress.next!.id)}>
          {progress.next.action}
        </Button>
      )}
    </section>
  );
}

/** The one step for people whose workspace used a shared GitHub connection before (TON-371). */
export function ConnectOwnGitHubCard({ onConnect, onClose }: { onConnect: () => void; onClose: () => void }): React.JSX.Element {
  return (
    <section data-slot="connect-own-github" aria-label="Connect your GitHub" className={cn(CARD_CLASS, "flex flex-col gap-2 px-3 pt-2.5 pb-3")}>
      <div className="flex h-6 items-center justify-between gap-2">
        <h2 className="truncate text-label font-medium text-foreground">Connect your GitHub</h2>
        <Button variant="ghost" size="icon-xs" aria-label="Close Connect your GitHub" className="-mr-1" onClick={onClose}>
          <X className="size-3.5 text-muted-foreground-2" />
        </Button>
      </div>
      <p className="text-caption text-muted-foreground-2">
        Agents now use your own GitHub account, not a shared one. Until you connect it they can only clone public
        repositories.
      </p>
      <Button type="button" variant="primary" size="sm" className="mt-0.5 w-full" onClick={onConnect}>
        Connect GitHub
      </Button>
    </section>
  );
}

/** What each step's action does (the card's one action). */
export function useSetupActions(): {
  run: (step: string) => void;
  dialogs: React.ReactNode;
} {
  const nav = useNavigation();
  const platform = usePlatform();
  const connectGitHub = useConnectGitHubIntegration();
  const [deviceOpen, setDeviceOpen] = React.useState(false);
  const itemRun = useSetupItemRuns();
  const runOwn = React.useCallback(
    (step: string) => {
      switch (step) {
        case "github":
          connectGitHub.mutate(
            { returnTo: nav.pathname || "/new", intent: "install" },
            {
              onSuccess: ({ url }) => {
                if (platform.isDesktop) {
                  void platform.openExternal(url);
                  toast.message("Continue on GitHub in your browser, then come back here.");
                } else {
                  window.location.assign(url);
                }
              },
              onError: () => nav.push("/settings/account/integrations/github"),
            },
          );
          return;
        case "device":
          setDeviceOpen(true);
          return;
        case "subscription":
          openMagpieGuide();
          return;
        case "thread":
          openNewThreadPalette();
          return;
      }
    },
    [connectGitHub, nav, platform],
  );
  return {
    run: (step) => {
      const added = itemRun(step);
      if (added) added();
      else runOwn(step);
    },
    dialogs: <AddDeviceDialog open={deviceOpen} onOpenChange={setDeviceOpen} />,
  };
}

/**
 * The sidebar card: shown while steps remain and the person hasn't closed it, or while a required item is open. The avatar
 * menu's "Finish setting up" brings it back (clears the dismissal), even when everything is done.
 */
export function SidebarSetupCard({ className }: { className?: string }): React.JSX.Element | null {
  // Opened from the menu, by this reader: the next person or workspace has its own answer to that.
  const reader = useWorkspaceStore((s) => s.scopeRevision);
  const [openedBy, setOpenedBy] = React.useState<number | null>(null);
  const forced = openedBy === reader;
  const { card, dismissed, ownGitHub } = useSetupCard(forced);
  const actions = useSetupActions();

  React.useEffect(() => {
    const onOpen = () => {
      setOpenedBy(reader);
      dismissed.restore("finish-setup");
    };
    window.addEventListener(OPEN_SETUP_CHECKLIST_EVENT, onOpen);
    return () => window.removeEventListener(OPEN_SETUP_CHECKLIST_EVENT, onOpen);
  }, [dismissed, reader]);

  return (
    <>
      {card.shown && (
        <div className={cn("glass-rise-in px-2 pb-2", className)} data-slot="sidebar-setup-card">
          <SetupChecklist
            progress={card.shown}
            onAction={actions.run}
            onClose={
              card.closable
                ? () => {
                    setOpenedBy(null);
                    dismissed.dismiss("finish-setup");
                  }
                : undefined
            }
          />
        </div>
      )}
      {ownGitHub && (
        <div className={cn("glass-rise-in px-2 pb-2", className)}>
          <ConnectOwnGitHubCard onConnect={() => actions.run("github")} onClose={() => dismissed.dismiss("connect-github")} />
        </div>
      )}
      {actions.dialogs}
    </>
  );
}

export type { SetupStep };
