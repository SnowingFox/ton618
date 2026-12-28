import * as React from "react";
import {
  Activity,
  Cloud,
  Ellipsis,
  Laptop,
  MessageCircle,
  Pause,
  Play,
  Plus,
  Server,
  Settings2,
  Trash2,
  Unplug,
} from "lucide-react";
import {
  useTestConnector,
  useUpdateConnector,
  type CaptainCard,
  type ExecutionTarget,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  LarkLogo,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { askToDeleteCaptain } from "../captains/delete-captain-question";
import { ListLine } from "../common/scoped-list";
import { captainRoutePath, useNavigation } from "../navigation";
import { larkRegionLabel } from "../settings/connectors/lark-integration-model";
import { StatusDot } from "../settings/settings-page-header";
import {
  connectorRowMeta,
  connectorRuntimeLabel,
  connectorStatusSummary,
  type ConnectorWithAgentMeta,
  type ResolvedConnectorAgent,
} from "./connectors-hub-model";
import { DisconnectConnectorDialog } from "./disconnect-connector-dialog";

export function RuntimeBadge({
  runOn,
  targetName,
  targetKind,
}: {
  runOn?: "cloud" | "target";
  targetName?: string;
  targetKind?: ExecutionTarget["kind"];
}): React.JSX.Element {
  const isCloud = runOn === "cloud";
  const Icon = isCloud ? Cloud : targetKind === "ssh" ? Server : Laptop;
  const label = isCloud ? "Cloud" : targetName?.trim() || "Device";
  return (
    <>
      <Icon aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" strokeWidth={1.55} />
      <span className="truncate">{label}</span>
    </>
  );
}

/** One 44px connector row in `/captains/connectors`. */
export function ConnectorRow({
  connector: c,
  agent,
  target,
  modelLabel,
  onOpen,
}: {
  connector: ConnectorWithAgentMeta;
  agent: ResolvedConnectorAgent | undefined;
  target?: ExecutionTarget;
  modelLabel?: string;
  onOpen: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const update = useUpdateConnector();
  const [askDisconnect, setAskDisconnect] = React.useState(false);
  const test = useTestConnector();
  const botName = c.lark?.botName || c.name || "Connector";
  const summary = connectorStatusSummary(c);
  const busy = summary.phase === "waiting" || summary.phase === "connecting";
  const canManage = c.canManage !== false;
  const region = c.kind === "lark" ? larkRegionLabel(c.lark?.domain) : "GitHub";

  const statusNode = (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      {busy ? (
        <DotGridLoader size={8} className="shrink-0" />
      ) : (
        <StatusDot tone={summary.tone} />
      )}
      {busy ? (
        <TextShimmer tone="tertiary" className="truncate">
          {summary.label}
        </TextShimmer>
      ) : (
        <span className={cn("truncate", summary.phase === "error" && "text-destructive")}>
          {summary.label}
        </span>
      )}
    </span>
  );

  const runTest = () =>
    test.mutate(c.id, {
      onSuccess: (res) => (res.ok ? toast.success(res.message) : toast.error(res.message)),
      onError: (err) => toast.error(err.message),
    });

  const togglePause = () =>
    update.mutate(
      { id: c.id, patch: { enabled: !c.enabled } },
      {
        onSuccess: () => toast.success(c.enabled ? `Paused ${botName}` : `Resumed ${botName}`),
        onError: (err) => toast.error(err.message),
      },
    );

  return (
    <>
    <ListLine
      slot="connector-row"
      icon={<LarkLogo size={16} />}
      name={botName}
      marks={
        <span className="shrink-0 text-micro font-normal text-muted-foreground-3">
          {region}
        </span>
      }
      status={statusNode}
      meta={connectorRowMeta(c, agent, modelLabel)}
      scope={
        agent ? (
          <>
            <CaptainAvatar avatar={agent.avatar} name={agent.title} seed={agent.id} size={16} />
            <RuntimeBadge
              runOn={agent.runOn}
              targetName={connectorRuntimeLabel(agent)}
              targetKind={target?.kind}
            />
          </>
        ) : (
          <span className="truncate text-muted-foreground-3">Unbound</span>
        )
      }
      onOpen={onOpen}
      menu={
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={`Actions for ${botName}`}
                className="text-muted-foreground-2"
              />
            }
          >
            <Ellipsis strokeWidth={1.75} />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-48 flat-overlay">
            <DropdownMenuItem onClick={onOpen}>
              <Settings2 strokeWidth={1.75} /> Manage connector
            </DropdownMenuItem>
            {agent && (
              <DropdownMenuItem
                onClick={() => nav.push(captainRoutePath({ id: agent.id }))}
              >
                <MessageCircle strokeWidth={1.75} /> Open agent chat
              </DropdownMenuItem>
            )}
            {canManage && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled={test.isPending} onClick={runTest}>
                  <Activity strokeWidth={1.75} /> {test.isPending ? "Testing…" : "Test connection"}
                </DropdownMenuItem>
                <DropdownMenuItem disabled={update.isPending} onClick={togglePause}>
                  {c.enabled ? <Pause strokeWidth={1.75} /> : <Play strokeWidth={1.75} />}
                  {c.enabled ? "Pause" : "Resume"}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  variant="destructive"
                  onClick={() => setAskDisconnect(true)}
                >
                  <Unplug strokeWidth={1.75} /> Disconnect
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      }
    />
    <DisconnectConnectorDialog connectorId={c.id} botName={botName} region={region} open={askDisconnect} onOpenChange={setAskDisconnect} />
    </>
  );
}

/** A managed connector agent (`captainKind === "connector"`) with no connector currently bound. */
export function UnboundConnectorAgentRow({
  agent,
  target,
  modelLabel,
  onBindConnector,
}: {
  agent: CaptainCard;
  target?: ExecutionTarget;
  modelLabel?: string;
  onBindConnector: (agentId: string) => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const title = agent.title || "Managed agent";
  const meta = [modelLabel || agent.modelKey, agent.captainDescription?.trim()]
    .filter(Boolean)
    .join(" · ") || "Ready to bind a connector";

  return (
    <ListLine
      slot="unbound-connector-agent-row"
      icon={<CaptainAvatar avatar={agent.captainAvatar} name={title} seed={agent.id} size={18} />}
      name={title}
      status={<span className="text-muted-foreground-3">Not bound</span>}
      meta={meta}
      scope={
        <RuntimeBadge
          runOn={agent.runOn}
          targetName={agent.targetName || target?.name}
          targetKind={target?.kind}
        />
      }
      onOpen={() => nav.push(captainRoutePath(agent))}
      menu={
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={`Actions for ${title}`}
                className="text-muted-foreground-2"
              />
            }
          >
            <Ellipsis strokeWidth={1.75} />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-48 flat-overlay">
            <DropdownMenuItem onClick={() => onBindConnector(agent.id)}>
              <Plus strokeWidth={1.75} /> Bind connector
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => nav.push(captainRoutePath(agent))}>
              <MessageCircle strokeWidth={1.75} /> Open agent chat
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => openCaptainSettings(agent.id, "general")}>
              <Settings2 strokeWidth={1.75} /> Agent settings
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => askToDeleteCaptain(agent)}>
              <Trash2 strokeWidth={1.75} /> Delete agent
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      }
    />
  );
}
