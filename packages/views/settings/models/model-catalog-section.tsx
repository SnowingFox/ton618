import * as React from "react";
import { Search, X } from "lucide-react";
import { useGatewayStatus, useModels, type ModelCatalogEntry } from "@ton618/core";
import {
  Pressable, HarnessLogo,
  ProviderLogo,
  SettingsSection,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import {
  HARNESS_META,
  HARNESS_ORDER,
  formatContextWindow,
  formatPricePer1M,
  formatUsdPer1M,
  resolveRouteLogo,
} from "../../common/format";
import {
  countProviders,
  filterModels,
  groupModelsByRoute,
  modelProviderKey,
  type RouteGroup,
} from "./model-catalog";

const COLLAPSED_ROWS = 6;

export function ModelCatalogSection(): React.JSX.Element {
  const modelsQuery = useModels();
  // Signed-out subscriptions (TON-130) are not pickable, so the catalog doesn't list them.
  const models = React.useMemo(
    () => (modelsQuery.data ?? []).filter((m) => !m.signedOut),
    [modelsQuery.data],
  );
  // A server with no Official provider doesn't suggest configuring it (TON-200).
  const officialOff = Boolean(useGatewayStatus().data?.officialOff);
  const [provider, setProvider] = React.useState<string | null>(null);
  const [query, setQuery] = React.useState("");
  const deferredQuery = React.useDeferredValue(query);

  const providers = React.useMemo(() => countProviders(models), [models]);
  const groups = React.useMemo(
    () => groupModelsByRoute(filterModels(models, { provider, query: deferredQuery })),
    [deferredQuery, models, provider],
  );
  const total = groups.reduce((n, g) => n + g.models.length, 0);

  return (
    <SettingsSection
      title="Models"
      description="Everything you can pick in the composer, grouped by how it is reached."
    >
      <div className="flex flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        {/* Toolbar: search + provider rail */}
        <div className="flex flex-col gap-2 border-b-[0.5px] border-border-1 p-2">
          <div className="flex h-8 items-center gap-2 rounded-md bg-section px-2.5">
            <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={`Search ${models.length || ""} models`}
              className="h-full min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-2"
            />
            {query && (
              <Pressable
                type="button"
                aria-label="Clear search"
                onClick={() => setQuery("")}
                className="flex size-5 cursor-pointer items-center justify-center rounded text-muted-foreground-2 hover:text-foreground"
              >
                <X className="size-3" />
              </Pressable>
            )}
          </div>
          <div
            data-slot="provider-rail"
            className="no-scrollbar scroll-fade-x flex items-center gap-1 overflow-x-auto"
          >
            <RailChip active={provider === null} onClick={() => setProvider(null)}>
              <span>All</span>
              <span className="text-muted-foreground-3 tabular-nums">{models.length}</span>
            </RailChip>
            {providers.map((p) => (
              <RailChip
                key={p.key}
                active={provider === p.key}
                onClick={() => setProvider(provider === p.key ? null : p.key)}
              >
                <ProviderLogo provider={p.key} size={12} mono />
                <span>{p.label}</span>
                <span className="text-muted-foreground-3 tabular-nums">{p.count}</span>
              </RailChip>
            ))}
          </div>
        </div>

        {modelsQuery.isLoading ? (
          <div className="flex flex-col gap-2 p-4">
            {Array.from({ length: 4 }, (_, i) => (
              <Skeleton key={i} className="h-5 w-full" />
            ))}
          </div>
        ) : total === 0 ? (
          <div className="px-4 py-10 text-center text-caption text-muted-foreground-2">
            {!modelsQuery.data
              ? "Couldn't load your models. Refresh to try again."
              : models.length === 0
              ? officialOff
                ? "No models yet. Connect a subscription or an API key."
                : "No models yet. Connect a subscription or an API key, or ask the server admin to configure the Official gateway."
              : "No models match these filters."}
          </div>
        ) : (
          groups.map((group) => (
            <RouteGroupBlock
              key={group.routeId}
              group={group}
              expandAll={Boolean(deferredQuery.trim()) || provider !== null}
            />
          ))
        )}
      </div>
    </SettingsSection>
  );
}

function RailChip({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={cn(
        "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption transition-colors",
        active
          ? "bg-secondary-hover text-foreground"
          : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
      )}
    >
      {children}
    </Pressable>
  );
}

function RouteGroupBlock({
  group,
  expandAll,
}: {
  group: RouteGroup;
  expandAll: boolean;
}): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(false);
  const showAll = expanded || expandAll;
  const visible = showAll ? group.models : group.models.slice(0, COLLAPSED_ROWS);
  const hidden = group.models.length - visible.length;

  return (
    <div className="border-b-[0.5px] border-border-1 last:border-b-0">
      <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 px-4 py-2 text-micro font-medium text-muted-foreground-2">
        <ProviderLogo
          provider={resolveRouteLogo(group.routeKind, group.routeId)}
          size={11}
          mono
        />
        <span>{group.routeLabel}</span>
        <span className="text-muted-foreground-3 tabular-nums">{group.models.length}</span>
      </div>
      <div className="divide-y-[0.5px] divide-border-1">
        {visible.map((model) => (
          <ModelRow key={model.id} model={model} />
        ))}
      </div>
      {hidden > 0 && (
        <Pressable
          type="button"
          onClick={() => setExpanded(true)}
          className="w-full cursor-pointer px-4 py-2 text-left text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          Show {hidden} more
        </Pressable>
      )}
      {expanded && !expandAll && group.models.length > COLLAPSED_ROWS && (
        <Pressable
          type="button"
          onClick={() => setExpanded(false)}
          className="w-full cursor-pointer px-4 py-2 text-left text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          Show less
        </Pressable>
      )}
    </div>
  );
}

const ModelRow = React.memo(function ModelRow({
  model,
}: {
  model: ModelCatalogEntry;
}): React.JSX.Element {
  const price = formatPricePer1M(model.pricing?.inputPer1M, model.pricing?.outputPer1M);
  const cached =
    model.pricing?.cacheReadPer1M !== undefined
      ? ` (cached ${formatUsdPer1M(model.pricing.cacheReadPer1M)})`
      : "";
  const compatible = HARNESS_ORDER.filter((h) => model.harnesses.includes(h));
  const id = model.routeKind === "official" ? model.providerModelId : undefined;
  return (
    <div
      className="flex items-center gap-3 px-4 py-2"
      title={model.priceNote}
    >
      <ProviderLogo
        provider={modelProviderKey(model)}
        size={14}
        mono
        className="shrink-0"
      />
      <div className="flex min-w-0 flex-1 items-baseline gap-2">
        <span
          className={cn(
            "truncate text-label",
            model.older ? "text-muted-foreground-1" : "text-foreground",
          )}
        >
          {model.name}
        </span>
        {id && (
          <span className="hidden min-w-0 truncate font-mono text-micro text-muted-foreground-3 md:inline">
            {id}
          </span>
        )}
        <span className="hidden shrink-0 font-mono text-micro text-muted-foreground-3 sm:inline">
          {formatContextWindow(model.contextWindow)}
          {price ? ` · ${price}${cached}` : ""}
        </span>
        {model.byok && (
          <span className="hidden shrink-0 rounded bg-secondary px-1 text-[10px] font-medium text-muted-foreground-1 sm:inline">
            BYOK
          </span>
        )}
      </div>
      <Tooltip>
        <TooltipTrigger render={<span className="flex shrink-0 items-center gap-1" />}>
          {HARNESS_ORDER.map((h) => (
            <HarnessLogo
              key={h}
              harness={h}
              size={12}
              mono
              className={cn(
                "transition-opacity",
                compatible.includes(h) ? "text-muted-foreground-1 opacity-90" : "opacity-15",
              )}
            />
          ))}
        </TooltipTrigger>
        <TooltipContent>
          {compatible.length > 0
            ? `Runs in ${compatible.map((h) => HARNESS_META[h].label).join(", ")}`
            : "No compatible harness"}
        </TooltipContent>
      </Tooltip>
    </div>
  );
});
