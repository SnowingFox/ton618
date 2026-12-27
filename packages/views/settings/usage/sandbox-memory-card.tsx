import * as React from "react";
import { ArrowLeftRight, Ellipsis, Info, Pause, Square, SquareArrowOutUpRight } from "lucide-react";
import { isSharedSandbox, useCloudConfig, useCloudEndQuestion, useCloudMemory, useKillCloudSandbox, usePauseCloudSandbox, useSwitchWorkspace, type CloudMemorySandbox, type Workspace } from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Notice,
  NoticeAction,
  NumberRoll,
  Pressable,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { CLOUD_STATES, gbText } from "../../cloud/cloud-model";
import { CloudSizePicker } from "../../cloud/cloud-size-picker";
import { CrewPerSandboxPicker } from "../../cloud/crew-per-sandbox-picker";
import { CloudStateMark } from "../../cloud/cloud-state";
import { EndSandboxWarning, endSeen } from "../../cloud/end-sandbox-warning";
import { SharedSandboxThreads } from "../../cloud/shared-sandbox-threads";
import { AppLink, useNavigation } from "../../navigation";
import { useSettingsWorkspace } from "../settings-workspace";
import { UsageCard } from "./usage-parts";

const isPaused = (sb: CloudMemorySandbox) => sb.state === "paused";

/** The caller's Cloud memory now: how much is in use, by which threads, and what they can stop (TON-424). */
export function SandboxMemoryCard({ onOpenSandbox }: { onOpenSandbox: (id: string) => void }): React.JSX.Element {
  const query = useCloudMemory();
  const config = useCloudConfig().data;
  const memory = query.data;
  if (!memory && query.isError) {
    return (
      <UsageCard title="Memory">
        <Notice details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          Your Cloud memory couldn't load.
        </Notice>
      </UsageCard>
    );
  }
  const { usedMb = 0, allowedMb = 0, running: runs = 0, allowedRunning = 0, sandboxes = [], service } = memory ?? {};
  const running = sandboxes.filter((sb) => !isPaused(sb));
  const paused = sandboxes.filter(isPaused);
  const near = allowedMb > 0 && usedMb >= allowedMb * 0.9;
  return (
    <UsageCard title="Memory" aside="your sandboxes, now">
      <div data-slot="cloud-memory" className="flex flex-col gap-2.5">
        <div className="flex flex-wrap items-baseline gap-x-1.5 whitespace-nowrap tabular-nums">
          {memory ? (
            <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
              <NumberRoll value={usedMb} format={gbText} className="font-sans" /> GB
            </span>
          ) : (
            <Skeleton className="h-6 w-20" />
          )}
          {memory && (
            <span data-near={near || undefined} className={cn("text-caption", near ? "text-foreground" : "text-muted-foreground-2")}>
              {allowedMb > 0 ? `of ${gbText(allowedMb)} GB in use` : "in use"}
            </span>
          )}
          {allowedRunning > 0 && (
            <span data-slot="cloud-running" className={cn("ml-auto text-caption", runs >= allowedRunning ? "text-foreground" : "text-muted-foreground-2")}>
              {runs} of {allowedRunning} running
            </span>
          )}
        </div>
        {(allowedMb > 0 || !memory) && (
          <div className="h-1.5 w-full overflow-hidden rounded-full bg-secondary">
            <div
              className="h-full rounded-full bg-foreground/70 transition-[width] duration-700 ease-out motion-reduce:transition-none"
              style={{ width: `${allowedMb > 0 ? Math.min(100, (usedMb / allowedMb) * 100) : 0}%` }}
            />
          </div>
        )}
        {service && (
          <span data-slot="cloud-service-memory" className="text-micro text-muted-foreground-2 tabular-nums">
            {service.name} · {gbText(service.usedMb)}{service.allowedMb > 0 && ` of ${gbText(service.allowedMb)}`} GB in use · {(service.balanceMicros / 1e6).toFixed(2)} USD left
          </span>
        )}
      </div>
      {!memory ? (
        <div className="flex flex-col gap-3 pt-1">
          {[0, 1].map((i) => <Skeleton key={i} className="h-8 w-full" />)}
        </div>
      ) : (
        <div className={cn("grid grid-cols-1 gap-x-8 gap-y-4 pt-1", running.length > 0 && paused.length > 0 && "@2xl:grid-cols-2")}>
          {sandboxes.length === 0 && <p className="text-caption text-muted-foreground-2">Nothing runs in Cloud right now.</p>}
          <SandboxRows title="Running" rows={running} onOpenSandbox={onOpenSandbox} />
          <SandboxRows title="Paused" rows={paused} onOpenSandbox={onOpenSandbox} />
        </div>
      )}
      {config?.canSetDefaultSize && config.sizes.length > 0 && (
        <div className="-mb-1 flex flex-col border-t-[0.5px] border-border-1 pt-2 text-caption text-muted-foreground-2">
          <div className="flex min-h-7 items-center justify-between gap-3">
            <span>Default size</span>
            <CloudSizePicker config={config} />
          </div>
          {(config.maxCrewPerSandbox ?? 0) > 1 && (
            <div className="flex min-h-7 items-center justify-between gap-3">
              <span>Crew per sandbox</span>
              <CrewPerSandboxPicker config={config} />
            </div>
          )}
        </div>
      )}
    </UsageCard>
  );
}

const FIRST_ROWS = 5;

function SandboxRows({ title, rows, onOpenSandbox }: {
  title: string;
  rows: readonly CloudMemorySandbox[];
  onOpenSandbox: (id: string) => void;
}): React.JSX.Element | null {
  const [limit, setLimit] = React.useState(FIRST_ROWS);
  if (rows.length === 0) return null;
  const hidden = rows.length - limit;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-3">
      <h4 className="flex items-baseline gap-1.5 text-micro text-muted-foreground-2">
        {title} <span className="text-muted-foreground-3 tabular-nums">{rows.length}</span>
      </h4>
      {rows.slice(0, limit).map((sb) => <SandboxRow key={sb.id} sandbox={sb} onOpenSandbox={onOpenSandbox} />)}
      {rows.length > FIRST_ROWS && (
        <Pressable onClick={() => setLimit(hidden > 0 ? limit + FIRST_ROWS : FIRST_ROWS)} className="w-fit text-caption text-muted-foreground-2 hover:text-foreground">
          {hidden > 0 ? `Show ${Math.min(FIRST_ROWS, hidden)} more` : "Show less"}
        </Pressable>
      )}
    </section>
  );
}

/** The other workspace a sandbox is in: the server shows and ends it only from there. */
function useElsewhere(sb: CloudMemorySandbox): Pick<Workspace, "id" | "name"> | null {
  const { id, workspaces } = useSettingsWorkspace();
  if (!sb.workspaceId || !id || sb.workspaceId === id) return null;
  return { id: sb.workspaceId, name: workspaces.find((w) => w.id === sb.workspaceId)?.name ?? "another workspace" };
}

function SandboxRow({ sandbox: sb, onOpenSandbox }: { sandbox: CloudMemorySandbox; onOpenSandbox: (id: string) => void }): React.JSX.Element {
  const elsewhere = useElsewhere(sb);
  const paused = isPaused(sb);
  const [state, meta] = paused
    ? ["Paused", CLOUD_STATES.sleeping] as const
    : sb.working
      ? ["Working", CLOUD_STATES.running] as const
      : sb.state === "running"
        ? ["Idle", CLOUD_STATES.idle] as const
        : [sb.state === "pausing" ? "Pausing" : "Starting", CLOUD_STATES.waking] as const;
  return (
    <div data-slot="sandbox-memory-row" className="flex flex-col gap-0.5">
      <div className="flex min-w-0 items-center gap-2 text-caption">
        <span className="inline-flex size-3 shrink-0 items-center justify-center"><CloudStateMark meta={meta} size={9} /></span>
        {sb.threadId && elsewhere ? (
          <span className="min-w-0 truncate text-foreground">{sb.threadTitle || sb.threadCode}</span>
        ) : sb.threadId ? (
          <AppLink to={`/threads/${encodeURIComponent(sb.threadId)}`} title={sb.threadCode} className="min-w-0 truncate text-foreground underline-offset-[3px] hover:underline">
            {sb.threadTitle || sb.threadCode}
          </AppLink>
        ) : (
          <span className="min-w-0 truncate text-muted-foreground-1">{sb.noThread ? "No thread uses it any more" : "A thread you can't open"}</span>
        )}
        <span className={cn("ml-auto shrink-0 tabular-nums", paused ? "text-muted-foreground-3" : "text-foreground")}>{gbText(sb.memoryMb)} GB</span>
        {elsewhere ? <SwitchMenu sandbox={sb} to={elsewhere} /> : <RowMenu sandbox={sb} onOpenSandbox={onOpenSandbox} />}
      </div>
      <span className="pl-5 text-micro text-muted-foreground-3 tabular-nums">
        {[state + (sb.since ? ` since ${when(sb.since)}` : ""), paused && sb.keepUntil && `kept until ${day(sb.keepUntil)}`, elsewhere && `in ${elsewhere.name}`, sharingText(sb)].filter(Boolean).join(" · ")}
      </span>
      <SharedSandboxThreads sandbox={sb} linked={!elsewhere} className="pt-0.5 pl-5" />
    </div>
  );
}

/** Time and cost are recorded once, for the thread the row is named after. */
function sharingText(sb: CloudMemorySandbox): string | false {
  const others = (sb.sharedWith?.length ?? 0) + (sb.sharedHidden ?? 0);
  if (sb.sharedClosed && others > 0) return "its threads get their own at their next turn";
  return isSharedSandbox(sb) && others > 0 && `shared by ${others + 1} threads, its time counts for the first`;
}

function MenuTrigger({ sandbox: sb }: { sandbox: CloudMemorySandbox }): React.JSX.Element {
  return (
    <DropdownMenuTrigger render={<Button variant="ghost" size="icon-xs" aria-label={`Actions for ${sb.threadTitle ?? "this sandbox"}`} className="-my-1 -mr-1 text-muted-foreground-2" />}>
      <Ellipsis />
    </DropdownMenuTrigger>
  );
}

function SwitchMenu({ sandbox, to }: { sandbox: CloudMemorySandbox; to: Pick<Workspace, "id" | "name"> }): React.JSX.Element {
  const go = useSwitchWorkspace();
  return (
    <DropdownMenu>
      <MenuTrigger sandbox={sandbox} />
      <DropdownMenuContent align="end" className="w-52 flat-overlay">
        <DropdownMenuItem disabled={go.isPending} onClick={() => go.mutate(to.id, { onError: (e) => toast.error(e.message) })}>
          <ArrowLeftRight /> <span className="truncate">Switch to {to.name}</span>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function RowMenu({ sandbox: sb, onOpenSandbox }: { sandbox: CloudMemorySandbox; onOpenSandbox: (id: string) => void }): React.JSX.Element {
  const nav = useNavigation();
  const pause = usePauseCloudSandbox();
  const end = useKillCloudSandbox();
  const onError = (e: Error) => toast.error(e.message);
  const { asked, reading, ask, clear } = useCloudEndQuestion(sb, onError);
  return (
    <DropdownMenu onOpenChange={(open) => { if (!open) clear(); }}>
      <MenuTrigger sandbox={sb} />
      <DropdownMenuContent align="end" className="w-52 flat-overlay">
        {sb.threadId && (
          <DropdownMenuItem onClick={() => nav.push(`/threads/${encodeURIComponent(sb.threadId!)}`)}>
            <SquareArrowOutUpRight /> Open thread
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onClick={() => onOpenSandbox(sb.id)}>
          <Info /> Details
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        {sb.state === "running" && (
          <DropdownMenuItem disabled={sb.working || pause.isPending} onClick={() => pause.mutate({ id: sb.id }, { onError })}>
            <Pause /> <span className="flex-1">Pause</span>
            {sb.working && <span className="text-micro text-muted-foreground-3">after the turn</span>}
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          variant="destructive"
          closeOnClick={Boolean(asked)}
          disabled={reading || end.isPending || sb.state === "killing"}
          className="data-[variant=destructive]:data-[highlighted]:bg-popover-hover"
          onClick={() => (asked ? end.mutate({ id: asked.id, seen: endSeen(asked) }, { onError }) : void ask())}
        >
          <Square /> {asked ? "Confirm: end" : "End"}
        </DropdownMenuItem>
        {asked && <EndSandboxWarning sandbox={asked} className="block px-2 pt-0.5 pb-1.5 text-micro" />}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** "20:43" today, "Dec 21" before. */
function when(iso: string): string {
  const at = new Date(iso);
  return at.toDateString() === new Date().toDateString()
    ? at.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
    : day(iso);
}

function day(iso: string): string {
  return new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric" });
}
