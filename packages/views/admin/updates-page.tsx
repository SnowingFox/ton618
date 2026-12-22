import * as React from "react";
import {
  DEFAULT_TURN_HOLD_MINUTES,
  MAX_TURN_HOLD_MINUTES,
  Ton618ApiError,
  useSetTurnHold,
  useTurnHold,
  type TurnHold,
} from "@ton618/core";
import {
  Button,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  toast,
} from "@ton618/ui";
import { AdminNotice, AdminPageHeader, KeyValueGrid, useNow } from "./admin-shared";

const MINUTES = [5, DEFAULT_TURN_HOLD_MINUTES, 30, 45, MAX_TURN_HOLD_MINUTES];
const DESCRIPTION = "Hold new turns while you install an update, so none is cut off.";

const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

const clock = (iso: string | undefined) => {
  const at = new Date(iso ?? "");
  return Number.isNaN(at.getTime()) ? "" : at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
};

/** An answer older than this says nothing about now: the page asks every 3 seconds. */
const FRESH_MS = 10_000;

/** The state of the hold in words. It recommends the update only on an answer that is true now. */
export function turnHoldSummary(hold: TurnHold, check: { now: number; checkedAt: number; failed: boolean }): string {
  if (check.failed || check.now - check.checkedAt > FRESH_MS) {
    return "Can't check the state right now. Don't install the update until this page shows it again.";
  }
  if (hold.active) {
    if (Date.parse(hold.heldUntil ?? "") <= check.now) return "This hold is over, so new turns can start. Hold them again before you install the update.";
    const held = `${hold.startedBy || "Somebody"} holds new turns until ${clock(hold.heldUntil)}${hold.reason ? ` (${hold.reason})` : ""}.`;
    if (hold.ready) return `${held} No turn is running: you can install the update.`;
    if (hold.unsavedUpdates) return `${held} ${plural(hold.unsavedUpdates, "crew update")} not saved yet. Wait before you install the update.`;
    if (hold.runningTurns > 0) return `${held} Wait until no turn runs before you install the update.`;
    return `${held} A sandbox is starting. Wait for it before you install the update.`;
  }
  if (hold.waitingMessages > 0) return "New turns start again. The waiting ones start a few at a time.";
  if (hold.endedReason === "expired") return `New turns start normally. The last hold ended by itself at ${clock(hold.endedAt)}.`;
  return "New turns start normally.";
}

/** Holding new turns for an update (TON-386, server operator only). */
export function AdminUpdatesPage(): React.JSX.Element {
  const query = useTurnHold();
  const set = useSetTurnHold();
  const [minutes, setMinutes] = React.useState(DEFAULT_TURN_HOLD_MINUTES);
  const hold = query.data;
  const now = useNow(1000);
  const forbidden = query.error instanceof Ton618ApiError && (query.error.status === 403 || query.error.status === 401);

  if (forbidden) {
    return (
      <div className="flex min-w-0 flex-col gap-6">
        <AdminPageHeader title="Updates" description={DESCRIPTION} />
        <AdminNotice title="Server operator only">Updates are installed by whoever runs this server, not by workspace admins.</AdminNotice>
      </div>
    );
  }
  const run = (value: number | null) =>
    set.mutate({ minutes: value, changeEnd: hold?.active }, { onError: (e) => toast.error(e.message) });
  const running = hold
    ? plural(hold.runningTurns, "turn") + (hold.awaitingPerson > 0 ? `, ${hold.awaitingPerson} wait for a person` : "")
    : "";
  return (
    <div data-slot="admin-updates" className="flex min-w-0 flex-col gap-8">
      <AdminPageHeader title="Updates" description={DESCRIPTION} />
      <SettingsSection
        title="New turns"
        description="While they are held, running turns finish. New messages, crew updates, automations and timers are saved and run afterwards, in order."
      >
        <SettingsCard>
          <div className="flex flex-col gap-4 px-4 py-4">
            <p data-slot="turn-hold-summary" aria-live="polite" className="min-h-4 text-caption text-foreground">
              {hold
                ? turnHoldSummary(hold, { now: Math.max(now, query.dataUpdatedAt), checkedAt: query.dataUpdatedAt, failed: query.isError })
                : query.isError ? `Couldn't load the state. ${query.error.message}` : ""}
            </p>
            <KeyValueGrid
              loading={!hold && !query.isError}
              items={[
                { label: "Still running", value: running },
                { label: "Waiting", value: hold ? `${plural(hold.waitingMessages, "message")} in ${plural(hold.waitingThreads, "thread")}` : "" },
              ]}
            />
            <div className="flex flex-wrap items-center justify-end gap-2">
              <Select value={String(minutes)} onValueChange={(v) => v && setMinutes(Number(v))}>
                <SelectTrigger size="sm" className="w-[120px]" aria-label="How long">
                  <SelectValue>{(v) => `${v} minutes`}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {MINUTES.map((m) => (
                    <SelectItem key={m} value={String(m)}>
                      {m} minutes
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {hold?.active ? (
                <>
                  <Button variant="outline" size="sm" disabled={set.isPending} onClick={() => run(minutes)}>
                    Change end
                  </Button>
                  <Button variant="primary" size="sm" disabled={set.isPending} onClick={() => run(null)}>
                    Resume
                  </Button>
                </>
              ) : (
                <Button variant="primary" size="sm" disabled={set.isPending || !hold} onClick={() => run(minutes)}>
                  Hold new turns
                </Button>
              )}
            </div>
          </div>
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
