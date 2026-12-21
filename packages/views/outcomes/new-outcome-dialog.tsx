import * as React from "react";
import { isOpenOutcome, useCaptains, useOutcomes, useSendTurn, type CaptainCard } from "@ton618/core";
import { Pressable,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";
import { outcomeKickoffText } from "../composer/composer-logic";
import { captainRoutePath, useNavigation } from "../navigation";
import { CaptainAvatar } from "../captains/captain-avatar";

/**
 * What the captain receives for a new outcome (the dialog and `/outcomes new <goal>`). Plain text,
 * never a leading slash: Claude Code answers an unknown `/word` itself ("Unknown command") and the
 * model never sees it. The captain's preamble names this "New outcome:" message.
 */
export function outcomeKickoffMessage(goal: string): string {
  return outcomeKickoffText(goal);
}

/**
 * New outcome: pick a captain, say the goal, continue in its chat. The captain proposes the
 * metric and baseline there (Track goal / Dismiss); nothing exists before that.
 */
export function NewOutcomeDialog({
  open,
  onOpenChange,
  captainId: fixedCaptainId,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Preselect (and lock) a captain, e.g. from its Outcomes tab. */
  captainId?: string;
}): React.JSX.Element {
  const nav = useNavigation();
  const captains = useCaptains({ enabled: open });
  const openOutcomes = useOutcomes({ status: "open" }, { enabled: open });
  const send = useSendTurn();
  const [goal, setGoal] = React.useState("");
  const [picked, setPicked] = React.useState<string | null>(fixedCaptainId ?? null);

  React.useEffect(() => {
    if (open) {
      setGoal("");
      setPicked(fixedCaptainId ?? null);
    }
  }, [open, fixedCaptainId]);

  const openCountByCaptain = React.useMemo(() => {
    const counts = new Map<string, number>();
    for (const o of openOutcomes.data ?? []) {
      if (isOpenOutcome(o.status) && o.status !== "proposed") {
        counts.set(o.captainId, (counts.get(o.captainId) ?? 0) + 1);
      }
    }
    return counts;
  }, [openOutcomes.data]);

  const list = (captains.data ?? []).filter((c) => !fixedCaptainId || c.id === fixedCaptainId);
  const defaultCaptain = list.find((c) => !openCountByCaptain.has(c.id)) ?? list[0];
  const selected = picked ?? defaultCaptain?.id ?? null;
  const canSend = Boolean(selected) && goal.trim().length > 0 && !send.isPending;

  const submit = () => {
    if (!canSend || !selected) return;
    send.mutate(
      // Marked as a command (TON-176): shown as `/outcomes new`, read by the captain as text.
      { threadId: selected, input: { message: outcomeKickoffMessage(goal), intent: "outcome_new" } },
      {
        onSuccess: () => {
          onOpenChange(false);
          const selectedCaptain = list.find((c) => c.id === selected);
          nav.push(captainRoutePath(selectedCaptain ?? selected));
        },
        onError: (err) => toast.error(err.message || "Could not reach the captain"),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-slot="new-outcome-dialog" className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>New outcome</DialogTitle>
          <DialogDescription>
            Say what to move. The captain researches it, fixes the measuring method, and proposes a goal and budget in its chat.
          </DialogDescription>
        </DialogHeader>
        <Textarea
          autoFocus
          value={goal}
          onChange={(e) => setGoal(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) submit();
          }}
          placeholder="Keep required CI under 5 minutes"
          rows={3}
          className="resize-none"
        />
        <div className="flex flex-col gap-1.5">
          <span className="px-0.5 text-caption font-medium text-muted-foreground-2">Assign to</span>
          <div className="flex max-h-56 flex-col overflow-y-auto rounded-[var(--radius-card)] border-[0.5px] border-border-2">
            {captains.isLoading ? (
              <div className="flex h-11 items-center px-3">
                <DotGridLoader size={9} label="Loading" className="text-foreground/60" />
              </div>
            ) : list.length === 0 ? (
              <span className="px-3 py-3 text-caption text-muted-foreground-2">No captains yet</span>
            ) : (
              list.map((c) => (
                <CaptainChoice
                  key={c.id}
                  captain={c}
                  openCount={openCountByCaptain.get(c.id) ?? 0}
                  selected={selected === c.id}
                  onSelect={() => setPicked(c.id)}
                />
              ))
            )}
          </div>
        </div>
        <DialogFooter>
          <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button size="sm" onClick={submit} disabled={!canSend}>
            {send.isPending && <DotGridLoader size={9} label="Sending" />}
            Continue in chat
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CaptainChoice({
  captain,
  openCount,
  selected,
  onSelect,
}: {
  captain: CaptainCard;
  openCount: number;
  selected: boolean;
  onSelect: () => void;
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      role="radio"
      aria-checked={selected}
      onClick={onSelect}
      className={cn(
        "flex min-h-11 cursor-pointer items-center gap-2.5 border-b-[0.5px] border-border-1 px-3 py-2 text-left outline-none transition-colors last:border-b-0 hover:bg-card-hover",
        selected && "bg-row-active",
      )}
    >
      <CaptainAvatar avatar={captain.captainAvatar} name={captain.title} seed={captain.id} size={22} />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-label text-foreground">{captain.title || "Captain"}</span>
        {openCount > 0 && (
          <span className="text-micro text-muted-foreground-2 tabular-nums">
            {openCount} open {openCount === 1 ? "outcome" : "outcomes"}
          </span>
        )}
      </span>
      <span
        aria-hidden="true"
        className={cn(
          "grid size-3.5 shrink-0 place-items-center rounded-full border-[0.5px]",
          selected ? "border-foreground bg-foreground" : "border-border-3",
        )}
      >
        {selected && <span className="size-1.5 rounded-full bg-card" />}
      </span>
    </Pressable>
  );
}
