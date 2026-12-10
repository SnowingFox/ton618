import * as React from "react";
import {
  Cloud,
  Coffee,
  Moon,
  MoreHorizontal,
  Save,
  Sun,
  Trash2,
  X,
} from "lucide-react";
import {
  useCancelKeepAwake,
  useCheckpointMachine,
  useDeleteMachine,
  useKeepMachineAwake,
  useSleepMachine,
  useWakeMachine,
  type MachineSize,
  type MachineView,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  DurationRoll,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  formatSizeSpec,
  keepAwakeRemainingMs,
  machineActionState,
  resolveDisplayStatus,
  sleepCountdownMs,
} from "./machine-model";
import {
  LineStrut,
  MachineStatusDot,
  MachineStatusLabel,
  ProviderBadge,
} from "./machine-status";

/** Hours a manual keep-awake holds the machine (Capy: "Keep awake 4h"). */
export const KEEP_AWAKE_HOURS = 4;

export interface MachineActions {
  wake: () => void;
  sleep: () => void;
  keepAwake: () => void;
  cancelKeepAwake: () => void;
  checkpoint: () => void;
  requestDelete: () => void;
  pending: boolean;
}

/** Wires every machine action to its mutation with toasts; shared by the card and the sheet. */
export function useMachineActions(
  machine: MachineView | undefined,
  onDeleted?: () => void,
): MachineActions & { deleteDialog: React.ReactNode } {
  const wake = useWakeMachine();
  const sleep = useSleepMachine();
  const keepAwake = useKeepMachineAwake();
  const cancelKeepAwake = useCancelKeepAwake();
  const checkpoint = useCheckpointMachine();
  const del = useDeleteMachine();
  const [confirmOpen, setConfirmOpen] = React.useState(false);

  const id = machine?.id ?? "";
  const name = machine?.name ?? "machine";
  const onError = (err: Error) => toast.error(err.message);

  const deleteDialog = machine ? (
    <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Delete {name}?</DialogTitle>
          <DialogDescription>
            The machine and its disk are removed. Unpushed work is kept in the
            latest checkpoint.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setConfirmOpen(false)}
          >
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            size="sm"
            disabled={del.isPending}
            onClick={() =>
              del.mutate(id, {
                onSuccess: () => {
                  setConfirmOpen(false);
                  toast.success(`Deleted ${name}`);
                  onDeleted?.();
                },
                onError,
              })
            }
          >
            {del.isPending ? "Deleting…" : "Delete machine"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  ) : null;

  return {
    wake: () => wake.mutate(id, { onSuccess: () => toast.success(`Waking ${name}`), onError }),
    sleep: () =>
      sleep.mutate(id, { onSuccess: () => toast.success(`${name} is going to sleep`), onError }),
    keepAwake: () =>
      keepAwake.mutate(
        { id, hours: KEEP_AWAKE_HOURS },
        { onSuccess: () => toast.success(`${name} stays awake for ${KEEP_AWAKE_HOURS}h`), onError },
      ),
    cancelKeepAwake: () =>
      cancelKeepAwake.mutate(id, {
        onSuccess: () => toast.success("Keep awake cancelled"),
        onError,
      }),
    checkpoint: () =>
      checkpoint.mutate(id, {
        onSuccess: () => toast.success(`Checkpoint of ${name} started`),
        onError,
      }),
    requestDelete: () => setConfirmOpen(true),
    pending:
      wake.isPending ||
      sleep.isPending ||
      keepAwake.isPending ||
      cancelKeepAwake.isPending ||
      checkpoint.isPending,
    deleteDialog,
  };
}

/**
 * The live timer slot on a card: idle → "Sleeps in 1m 30s"; kept awake → "Awake 3h 59m 10s";
 * asleep → when it was last active. Fixed width, tabular digits, so ticking never shifts the row.
 */
export function MachineTimer({
  machine,
  now,
  className,
}: {
  machine: MachineView;
  now: number;
  className?: string;
}): React.JSX.Element {
  const sleepsIn = sleepCountdownMs(machine, now);
  const keepAwake = keepAwakeRemainingMs(machine, now);
  const status = resolveDisplayStatus(machine);

  let content: React.ReactNode;
  if (keepAwake !== undefined && (status === "active" || status === "idle")) {
    content = (
      <>
        <span>Kept awake</span>
        <DurationRoll ms={keepAwake} align="end" />
        <span>left</span>
      </>
    );
  } else if (sleepsIn !== undefined) {
    content = (
      <>
        <span>Sleeps in</span>
        <DurationRoll ms={sleepsIn} align="end" />
      </>
    );
  } else if (status === "active") {
    content = <span>Agent running</span>;
  } else if (machine.optimistic) {
    content = <span>Just now</span>;
  } else {
    content = <span>{formatRelativeTimeAgo(machine.lastActiveAt) || "—"}</span>;
  }

  return (
    <span
      data-slot="machine-timer"
      className={cn(
        "inline-flex w-[172px] shrink-0 items-center justify-end gap-1 text-right text-micro text-muted-foreground-2 tabular-nums",
        className,
      )}
    >
      {content}
    </span>
  );
}

export function MachineActionsMenu({
  machine,
  actions,
  now,
  onOpen,
}: {
  machine: MachineView;
  actions: MachineActions;
  now: number;
  onOpen?: () => void;
}): React.JSX.Element {
  const state = machineActionState(machine, now);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={`More actions for ${machine.name}`}
            disabled={machine.optimistic}
          />
        }
      >
        <MoreHorizontal className="size-3.5" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-52">
        {onOpen && (
          <>
            <DropdownMenuItem onClick={onOpen}>
              <Cloud className="size-3.5" />
              <span>Details</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
          </>
        )}
        {state.canWake && (
          <DropdownMenuItem onClick={actions.wake}>
            <Sun className="size-3.5" />
            <span>Wake machine</span>
          </DropdownMenuItem>
        )}
        {state.canCancelKeepAwake ? (
          <DropdownMenuItem onClick={actions.cancelKeepAwake}>
            <X className="size-3.5" />
            <span>Cancel keep awake</span>
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem disabled={!state.canKeepAwake} onClick={actions.keepAwake}>
            <Coffee className="size-3.5" />
            <span className="flex min-w-0 flex-col">
              <span>Keep awake {KEEP_AWAKE_HOURS}h</span>
              {state.keepAwakeHint && (
                <span className="truncate text-micro text-muted-foreground-2">
                  {state.keepAwakeHint}
                </span>
              )}
            </span>
          </DropdownMenuItem>
        )}
        <DropdownMenuItem disabled={!state.canCheckpoint} onClick={actions.checkpoint}>
          <Save className="size-3.5" />
          <span>Checkpoint now</span>
        </DropdownMenuItem>
        {state.canSleep && (
          <DropdownMenuItem onClick={actions.sleep}>
            <Moon className="size-3.5" />
            <span>Sleep now</span>
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          variant="destructive"
          disabled={!state.canDelete}
          onClick={actions.requestDelete}
        >
          <Trash2 className="size-3.5" />
          <span>Delete</span>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The one primary button on a card: Wake when asleep, Sleep when awake. Fixed width. */
function PrimaryMachineAction({
  machine,
  actions,
  now,
}: {
  machine: MachineView;
  actions: MachineActions;
  now: number;
}): React.JSX.Element {
  const state = machineActionState(machine, now);
  if (state.canWake) {
    return (
      <Button
        type="button"
        size="xs"
        variant="outline"
        className="w-[68px]"
        disabled={actions.pending}
        onClick={actions.wake}
      >
        Wake
      </Button>
    );
  }
  return (
    <Button
      type="button"
      size="xs"
      variant="ghost"
      className="w-[68px] text-muted-foreground-1"
      disabled={!state.canSleep || actions.pending}
      onClick={actions.sleep}
    >
      Sleep
    </Button>
  );
}

export function MachineCard({
  machine,
  size,
  now,
  selected,
  onOpen,
}: {
  machine: MachineView;
  size?: MachineSize;
  now: number;
  selected?: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  const actions = useMachineActions(machine);
  const sizeText = size ? `${size.label} · ${formatSizeSpec(size)}` : machine.size;
  const instanceRef = machine.instance?.providerRef;

  return (
    <div
      data-slot="machine-card"
      data-selected={selected ? "true" : undefined}
      className={cn(
        "flex items-center gap-3 px-4 py-3 transition-colors",
        selected ? "bg-row-hover" : "hover:bg-row-hover",
      )}
    >
      <button
        type="button"
        onClick={onOpen}
        disabled={machine.optimistic}
        className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 text-left outline-none disabled:cursor-default"
      >
        <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
          <Cloud className="size-4" />
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-2">
            <span className="truncate text-label font-medium text-foreground">
              {machine.name}
            </span>
            <ProviderBadge provider={machine.provider} />
            <MachineStatusLabel machine={machine} className="max-sm:hidden" />
            <MachineStatusDot machine={machine} className="sm:hidden" />
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
            <span className="truncate">{sizeText}</span>
            {machine.generation > 0 && (
              <>
                <span aria-hidden="true">·</span>
                <span className="shrink-0 tabular-nums">Gen {machine.generation}</span>
              </>
            )}
            {instanceRef && (
              <>
                <span aria-hidden="true" className="max-md:hidden">·</span>
                <span className="truncate font-mono max-md:hidden" title={instanceRef}>
                  {instanceRef.slice(0, 12)}
                </span>
              </>
            )}
            {machine.error && (
              <>
                <span aria-hidden="true">·</span>
                <span className="truncate text-destructive" title={machine.error}>
                  {machine.error}
                </span>
              </>
            )}
          </span>
        </span>
      </button>

      <MachineTimer machine={machine} now={now} className="max-md:hidden" />

      <div className="flex shrink-0 items-center gap-1">
        <PrimaryMachineAction machine={machine} actions={actions} now={now} />
        <MachineActionsMenu machine={machine} actions={actions} now={now} onOpen={onOpen} />
      </div>
      {actions.deleteDialog}
    </div>
  );
}

/** Same footprint as `MachineCard` (icon, two text lines, timer, button + menu). */
export function MachineCardSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="machine-card-skeleton"
      aria-hidden="true"
      className="flex items-center gap-3 px-4 py-3"
    >
      <Skeleton className="size-8 shrink-0 rounded-md" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-32 rounded-[3px]" />
          <Skeleton className="h-[18px] w-14 rounded-full" />
          <Skeleton className="h-3 w-12 rounded-[3px] max-sm:hidden" />
        </div>
        <div className="flex min-w-0 items-center">
          <LineStrut className="text-micro" />
          <Skeleton className="h-3 w-44 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-3 w-24 rounded-[3px] max-md:hidden" />
      <div className="flex shrink-0 items-center gap-1">
        <Skeleton className="h-[var(--button-height-xs)] w-[68px] rounded-md" />
        <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
      </div>
    </div>
  );
}
