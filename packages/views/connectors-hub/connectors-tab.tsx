import * as React from "react";
import { Plus } from "lucide-react";
import { useConnectors, useModels, useTargets } from "@ton618/core";
import { Button, LarkLogo, Skeleton } from "@ton618/ui";
import { ListEmpty, ListGroup, ListLineSkeleton, ScopeBar } from "../common/scoped-list";
import { AddConnectorDialog } from "./add-connector-dialog";
import { ConnectorDetailDrawer } from "./connector-detail-drawer";
import { ConnectorRow, UnboundConnectorAgentRow } from "./connector-row";
import {
  CONNECTOR_FILTERS,
  hubConnectors,
  matchesConnectorFilter,
  matchesConnectorQuery,
  resolveBoundAgent,
  unboundConnectorAgents,
  type ConnectorListFilter,
} from "./connectors-hub-model";
import { useManagedConnectorAgents } from "./use-connector-agents";

/**
 * `/captains/connectors` — Dedicated Connectors Hub.
 * Manages Feishu/Lark connectors backed by hidden managed connector agents (`captainKind = "connector"`).
 */
export function ConnectorsTab({
  search = "",
  addOpen,
  onAddOpenChange,
}: {
  search?: string;
  addOpen: boolean;
  onAddOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const agentsQuery = useManagedConnectorAgents();
  const targetsQuery = useTargets();
  const modelsQuery = useModels();

  const [filter, setFilter] = React.useState<ConnectorListFilter>("All");
  const [selectedId, setSelectedId] = React.useState<string | null>(null);
  const [preselectedAgentId, setPreselectedAgentId] = React.useState<string | null>(null);

  const connectors = React.useMemo(
    () => hubConnectors(connectorsQuery.data ?? []),
    [connectorsQuery.data],
  );
  const agents = agentsQuery.data;
  const agentsById = React.useMemo(
    () => new Map(agents.map((a) => [a.id, a])),
    [agents],
  );
  const targetsById = React.useMemo(
    () => new Map((targetsQuery.data ?? []).map((t) => [t.id, t])),
    [targetsQuery.data],
  );
  const modelLabels = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const m of modelsQuery.data ?? []) {
      map.set(m.key, m.name || m.key);
    }
    return map;
  }, [modelsQuery.data]);

  const rows = React.useMemo(
    () =>
      connectors
        .map((c) => ({
          connector: c,
          agent: resolveBoundAgent(c, agentsById, targetsById),
        }))
        .filter(
          ({ connector, agent }) =>
            matchesConnectorFilter(connector, filter) &&
            matchesConnectorQuery(connector, agent, search),
        ),
    [connectors, agentsById, targetsById, filter, search],
  );

  const unbound = React.useMemo(() => {
    if (filter !== "All") return [];
    const q = search.trim().toLowerCase();
    return unboundConnectorAgents(agents, connectors).filter(
      (a) =>
        !q ||
        [a.title, a.modelKey, a.targetName, a.runOn === "cloud" ? "cloud" : undefined]
          .filter(Boolean)
          .join("\n")
          .toLowerCase()
          .includes(q),
    );
  }, [agents, connectors, filter, search]);

  const selected = rows.find((r) => r.connector.id === selectedId) ??
    (() => {
      const c = connectors.find((item) => item.id === selectedId);
      return c ? { connector: c, agent: resolveBoundAgent(c, agentsById, targetsById) } : undefined;
    })();

  const loading = connectorsQuery.isLoading && !connectorsQuery.data;
  const hasAnything = connectors.length > 0 || unboundConnectorAgents(agents, connectors).length > 0;
  const noVisibleRows = rows.length === 0 && unbound.length === 0;

  const openBindForAgent = (agentId: string) => {
    setPreselectedAgentId(agentId);
    onAddOpenChange(true);
  };

  const handleAddOpenChange = (next: boolean) => {
    if (!next) setPreselectedAgentId(null);
    onAddOpenChange(next);
  };

  return (
    <div data-slot="connectors-hub" className="flex min-w-0 flex-col">
      <div className="sm:-mx-2">
        <ScopeBar
          label="Connector filter"
          scopes={CONNECTOR_FILTERS}
          value={filter}
          onChange={setFilter}
        />
      </div>

      {loading ? (
        <div className="flex flex-col pt-1 sm:-mx-2">
          <Skeleton className="h-9 w-full rounded-(--radius-card)" />
          {[1, 2, 3].map((i) => (
            <ListLineSkeleton key={i} />
          ))}
        </div>
      ) : connectorsQuery.isError && !connectorsQuery.data ? (
        <div className="flex items-center justify-center gap-3 py-16 text-caption text-muted-foreground-2">
          Couldn’t load connectors.
          <Button size="sm" variant="outline" onClick={() => void connectorsQuery.refetch()}>
            Try again
          </Button>
        </div>
      ) : !hasAnything && !search.trim() ? (
        <ListEmpty
          slot="connectors-empty"
          art={
            <div className="flex size-12 items-center justify-center rounded-xl bg-section">
              <LarkLogo size={24} />
            </div>
          }
          text="Connect Feishu or Lark to a dedicated managed agent running in Cloud or on your device."
        >
          <Button variant="plate" size="sm" onClick={() => handleAddOpenChange(true)}>
            <Plus /> Add connector
          </Button>
        </ListEmpty>
      ) : noVisibleRows ? (
        <div className="py-14 text-center text-caption text-muted-foreground-2">
          {search.trim()
            ? `No connectors match “${search.trim()}”.`
            : filter === "Paused"
              ? "No paused connectors."
              : "No connected connectors."}
        </div>
      ) : (
        <div className="flex flex-col pt-1 sm:-mx-2">
          <ListGroup title="Connectors" count={rows.length}>
            {rows.map(({ connector, agent }) => (
              <ConnectorRow
                key={connector.id}
                connector={connector}
                agent={agent}
                target={agent?.targetId ? targetsById.get(agent.targetId) : undefined}
                modelLabel={agent?.modelKey ? modelLabels.get(agent.modelKey) : undefined}
                onOpen={() => setSelectedId(connector.id)}
              />
            ))}
          </ListGroup>
          {unbound.length > 0 && (
            <ListGroup title="Unbound agents" count={unbound.length}>
              {unbound.map((agent) => (
                <UnboundConnectorAgentRow
                  key={agent.id}
                  agent={agent}
                  target={agent.targetId ? targetsById.get(agent.targetId) : undefined}
                  modelLabel={agent.modelKey ? modelLabels.get(agent.modelKey) : undefined}
                  onBindConnector={openBindForAgent}
                />
              ))}
            </ListGroup>
          )}
        </div>
      )}

      {selected && (
        <ConnectorDetailDrawer
          connector={selected.connector}
          agent={selected.agent}
          agents={agents}
          agentsLoading={agentsQuery.isLoading}
          agentsError={agentsQuery.isError}
          onRetryAgents={() => void agentsQuery.refetch()}
          onClose={() => setSelectedId(null)}
        />
      )}

      <AddConnectorDialog
        open={addOpen}
        initialAgentId={preselectedAgentId}
        onOpenChange={handleAddOpenChange}
      />
    </div>
  );
}
