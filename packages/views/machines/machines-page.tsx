import * as React from "react";
import { useSearchParams } from "react-router-dom";
import { ChevronRight, Cloud, ListFilter, Plus } from "lucide-react";
import { useCloudConfig, useDevices, useNodes, useTargets, type CloudConfig } from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  SettingsCard,
  Skeleton,
  cn,
} from "@ton618/ui";
import { HeaderSearch, ListEmpty, ListGroup, ListLineSkeleton, ScopeBar } from "../common/scoped-list";
import { AppLink } from "../navigation";
import { TopBar } from "../shell/topbar";
import { DevboxRow } from "../devboxes/devbox-row";
import { isMachineTarget } from "../devboxes/devbox-utils";
import { sandboxesPath } from "../cloud/cloud-model";
import { AddDeviceDialog, PairingRequestsBanner } from "./devices-section";
import { DeviceConfigDrawer, DeviceSheet } from "./device-config-drawer";
import { isPersonalDevice } from "./device-access-controls";
import { DeviceRow, LocalRow } from "./device-row";
import { DeviceIllustration } from "./device-illustrations";
import { KeepAwakeSetting } from "./keep-awake-setting";
import { osLabel, useDeviceSessionKey } from "./device-pairing";

const scopes = ["All", "Your devices", "Workspace", "Cloud"] as const;
type Scope = (typeof scopes)[number];

export function MachinesPage(): React.JSX.Element {
  const session = useDeviceSessionKey();
  return <DeviceList key={session} />;
}

function DeviceList(): React.JSX.Element {
  const targets = useTargets();
  const nodes = useNodes();
  const devices = useDevices();
  const cloud = useCloudConfig();
  const [params] = useSearchParams();
  const pairCode = params.get("pair") ?? (params.get("approve") === "code" ? "" : null);
  const [adding, setAdding] = React.useState(false);
  const [active, setActive] = React.useState<Scope>("All");
  const [status, setStatus] = React.useState("Any status");
  const [search, setSearch] = React.useState<string | null>(null);
  const [selected, setSelected] = React.useState<{ node?: string; target?: string }>({});
  const loading = devices.isLoading || nodes.isLoading || targets.isLoading || cloud.isLoading;
  const failed = devices.isError || targets.isError || nodes.isError;
  const paired = (devices.data ?? []).filter((d) => !d.revokedAt);
  const byNode = new Map(nodes.data?.map((n) => [n.id, n]));
  const pairedIds = new Set(paired.map((d) => d.nodeId));
  const locals = (targets.data ?? []).filter(
    (t) =>
      t.kind === "local" &&
      !isMachineTarget(t) &&
      !pairedIds.has(t.nodeId) &&
      byNode.get(t.nodeId)?.kind !== "device",
  );
  const count = paired.length + locals.length;
  const device = paired.find((d) => d.nodeId === selected.node);
  const local = locals.find((t) => t.id === selected.target);
  const enabled = cloud.data?.enabled;
  const scope = !enabled && active === "Cloud" ? "All" : active;
  const query = search?.trim().toLowerCase() ?? "";
  const matches = (online: boolean, ...terms: (string | undefined)[]) =>
    (status === "Any status" || (status === "Online") === online) && terms.join(" ").toLowerCase().includes(query);
  const inScope = (mine: boolean) => scope === "All" || scope === (mine ? "Your devices" : "Workspace");
  const visible = paired.filter(
    (d) =>
      inScope(isPersonalDevice(d)) &&
      matches(d.online, d.name, d.hostname, d.kind, d.ownerName, osLabel(d.os), d.version, d.ssh?.host, d.ssh?.user),
  );
  const localRows = locals.filter((t) => {
    const node = byNode.get(t.nodeId);
    return (
      inScope(Boolean(node?.embedded)) &&
      matches((node?.status ?? t.status) === "online", t.name, node?.hostname, node?.os)
    );
  });
  const showCloud =
    enabled &&
    (scope === "All" || scope === "Cloud") &&
    matches(cloud.data?.provider?.available !== false, "Cloud");
  const empty = count === 0 && scope !== "Cloud" && !query && status === "Any status" && scope !== "Workspace";
  const close = () => setSelected({});
  return (
    <div data-slot="machines-page" className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-panel">
      <TopBar
        title="Devices"
        actions={
          <>
            <HeaderSearch label="Search devices" value={search} onChange={setSearch} />
            <Button variant="ghost" size="icon-sm" aria-label="Add device" onClick={() => setAdding(true)}>
              <Plus />
            </Button>
          </>
        }
      >
        {loading ? (
          <Skeleton className="size-3.5" />
        ) : (
          <span className="text-caption text-muted-foreground-2 tabular-nums">{count}</span>
        )}
      </TopBar>
      <ScopeBar label="Device scope" scopes={scopes.filter((s) => s !== "Cloud" || enabled)} value={scope} onChange={setActive}>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant="plate"
                size="icon-sm"
                aria-label="Filter by status"
                className={cn(status !== "Any status" && "bg-secondary-hover text-primary-ink")}
              />
            }
          >
            <ListFilter />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuRadioGroup value={status} onValueChange={setStatus}>
              {["Any status", "Online", "Offline"].map((value) => (
                <DropdownMenuRadioItem key={value} value={value} className="text-caption">
                  {value}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </ScopeBar>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pt-1">
        <PairingRequestsBanner focusCode={pairCode} />
        {loading ? (
          <>
            <Skeleton className="h-9 w-full" />
            {[1, 2, 3].map((i) => (
              <ListLineSkeleton key={i} owner />
            ))}
          </>
        ) : failed ? (
          <div className="flex items-center justify-center gap-3 py-16 text-caption text-muted-foreground-2">
            Couldn’t load devices.
            <Button
              size="sm"
              onClick={() => {
                void devices.refetch();
                void nodes.refetch();
                void targets.refetch();
              }}
            >
              Try again
            </Button>
          </div>
        ) : (
          <>
            {[true, false].map((mine) => {
              const group = visible.filter((d) => isPersonalDevice(d) === mine);
              const localGroup = localRows.filter((t) => Boolean(byNode.get(t.nodeId)?.embedded) === mine);
              return (
                <ListGroup
                  key={String(mine)}
                  title={mine ? "Your devices" : "Workspace devices"}
                  count={group.length + localGroup.length}
                >
                  {localGroup.map((target) => (
                    <LocalRow
                      key={target.id}
                      target={target}
                      node={byNode.get(target.nodeId)}
                      onOpen={() => setSelected({ target: target.id })}
                    />
                  ))}
                  {group.map((item) => (
                    <DeviceRow key={item.nodeId} device={item} onOpen={() => setSelected({ node: item.nodeId })} />
                  ))}
                </ListGroup>
              );
            })}
            {showCloud && cloud.data && (
              <ListGroup title="Cloud">
                <CloudDevicesRow config={cloud.data} />
              </ListGroup>
            )}
            {empty ? (
              <NoDeviceRow onAddDevice={() => setAdding(true)} />
            ) : (
              !visible.length &&
              !localRows.length &&
              !showCloud && (
                <p className="py-16 text-center text-caption text-muted-foreground-2">
                  {scope === "Workspace" && !query && status === "Any status"
                    ? "No workspace devices are shared with you."
                    : "No matching devices"}
                </p>
              )
            )}
          </>
        )}
      </div>
      <AddDeviceDialog open={adding} onOpenChange={setAdding} />
      {device && <DeviceConfigDrawer key={device.nodeId} device={device} onClose={close} />}
      {local && (
        <DeviceSheet onClose={close} title={local.name}>
          <SettingsCard>
            <DevboxRow target={local} />
          </SettingsCard>
          <KeepAwakeSetting nodeId={local.nodeId} />
        </DeviceSheet>
      )}
    </div>
  );
}

/** Cloud is one place to run, not a device: its sandboxes are under Settings › Usage. */
function CloudDevicesRow({ config }: { config: CloudConfig }) {
  const available = config.provider?.available !== false;
  return (
    <AppLink
      to={sandboxesPath()}
      data-slot="devices-cloud-row"
      className="flex h-11 min-w-0 items-center gap-3 rounded-(--radius-card) px-3 text-caption transition-colors hover:bg-section"
    >
      <Cloud className="size-4 shrink-0 text-muted-foreground-1" />
      <span className="text-label font-medium">Sandbox</span>
      <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground-2">
        <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", available ? "bg-emerald-500/80" : "bg-muted-foreground-3/65")} />
        <span className="truncate">{available ? "Available" : config.provider?.problem || "Unavailable"}</span>
      </span>
      <ChevronRight className="ml-auto size-3.5 shrink-0 text-muted-foreground-3" />
    </AppLink>
  );
}

export function NoDeviceRow({ onAddDevice }: { onAddDevice: () => void }) {
  return (
    <ListEmpty
      slot="no-device"
      art={<DeviceIllustration kind="empty" className="h-16 w-24" />}
      text="Connect a computer to run threads on it."
    >
      <Button variant="plate" size="sm" onClick={onAddDevice}>
        <Plus /> Add a device
      </Button>
    </ListEmpty>
  );
}
