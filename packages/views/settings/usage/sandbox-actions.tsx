import type * as React from "react";
import { ArrowLeftRight, Ellipsis, Info, Pause, Square, SquareArrowOutUpRight } from "lucide-react";
import { useCloudEndQuestion, useKillCloudSandbox, usePauseCloudSandbox, useSwitchWorkspace, type CloudMemorySandbox, type Workspace } from "@ton618/core";
import { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger, toast } from "@ton618/ui";
import { EndSandboxWarning, endSeen } from "../../cloud/end-sandbox-warning";
import { useNavigation } from "../../navigation";
import { useSettingsWorkspace } from "../settings-workspace";

/** The other workspace a sandbox is in: the server shows and ends it only from there. */
export function useElsewhere(sb: CloudMemorySandbox | undefined): Pick<Workspace, "id" | "name"> | null {
  const { id, workspaces } = useSettingsWorkspace();
  if (!sb?.workspaceId || !id || sb.workspaceId === id) return null;
  return { id: sb.workspaceId, name: workspaces.find((w) => w.id === sb.workspaceId)?.name ?? "another workspace" };
}

/** What the person can do with a sandbox. One in another workspace offers only the way there. */
export function SandboxActions({ sandbox, onOpenSandbox }: { sandbox: CloudMemorySandbox; onOpenSandbox: (id: string) => void }): React.JSX.Element {
  const elsewhere = useElsewhere(sandbox);
  return elsewhere ? <SwitchMenu sandbox={sandbox} to={elsewhere} /> : <RowMenu sandbox={sandbox} onOpenSandbox={onOpenSandbox} />;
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
