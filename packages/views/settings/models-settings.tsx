import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  queryKeys,
  sameScope,
  useCore,
  useDiscoverProviders,
  useProbeQuotas,
  useWorkspaceStore,
} from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { connectionNotices } from "./models/connection-notices";
import { ConnectionsSection } from "./models/connections-section";
import { GatewaySection } from "./models/gateway-section";
import { ModelCatalogSection } from "./models/model-catalog-section";
import { SettingsPageHeader } from "./settings-page-header";
import { useNavigation } from "../navigation";
import type { ModelConnectTarget } from "@ton618/core";

/** `?connect=codex|claude|official` (from a disabled model's Connect action). */
function parseConnectTarget(raw: string | null): ModelConnectTarget | null {
  return raw === "codex" || raw === "claude" || raw === "official" ? raw : null;
}

export function ModelsSettings(): React.JSX.Element {
  // Provider drafts and open menus belong to this reader, even within one workspace.
  const revision = useWorkspaceStore((state) => state.scopeRevision);
  return <ReaderModelsSettings key={revision} />;
}

function ReaderModelsSettings(): React.JSX.Element {
  const { queryClient } = useCore();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const refreshing = discoverProviders.isPending || probeQuotas.isPending;
  const nav = useNavigation();
  const connectTarget = parseConnectTarget(nav.searchParams.get("connect"));
  const gatewayRef = React.useRef<HTMLElement>(null);

  // `official` scrolls to the Official gateway card; codex/claude open the connect sheet
  // (ConnectionsSection). The param is dropped once handled so a refresh doesn't reopen it.
  React.useEffect(() => {
    if (connectTarget !== "official") return;
    const frame = window.requestAnimationFrame(() =>
      gatewayRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }),
    );
    return () => window.cancelAnimationFrame(frame);
  }, [connectTarget]);

  const clearConnectParam = React.useCallback(() => {
    const params = new URLSearchParams(nav.searchParams);
    if (!params.has("connect")) return;
    params.delete("connect");
    const qs = params.toString();
    nav.replace(`${nav.pathname}${qs ? `?${qs}` : ""}${nav.hash}`);
  }, [nav]);

  const handleRefresh = () => {
    const sameReader = sameScope();
    const notices = connectionNotices(sameReader);
    void queryClient.invalidateQueries({ queryKey: queryKeys.modelConnections.computers });
    discoverProviders.mutate(undefined, {
      onSuccess: (found) => {
        if (!sameReader()) return;
        const activeCount = found.filter((p) => p.available).length;
        notices.success(
          `Refreshed · ${activeCount} active ${activeCount === 1 ? "provider" : "providers"}`,
        );
        void queryClient.invalidateQueries({
          queryKey: queryKeys.gateway.status(),
        });
      },
      onError: (err) => notices.error(err.message),
    });
    probeQuotas.mutate(undefined);
  };

  return (
    <div className="flex flex-col gap-8">
      <SettingsPageHeader
        title="Models"
        description={<span className="block text-balance max-sm:max-w-[calc(100vw-96px)]">Your models are private. Workspace models are shared.</span>}
        actions={
          <Button
            variant="ghost"
            size="sm"
            type="button"
            disabled={refreshing}
            onClick={handleRefresh}
          >
            <RefreshCw
              className={cn(
                "size-3.5 text-muted-foreground-1",
                refreshing && "animate-spin",
              )}
            />
            <span className="max-sm:sr-only">{refreshing ? "Refreshing…" : "Refresh"}</span>
          </Button>
        }
      />
      <ConnectionsSection
        connectTarget={connectTarget === "codex" || connectTarget === "claude" ? connectTarget : null}
        onConnectHandled={clearConnectParam}
      />
      <GatewaySection ref={gatewayRef} />
      <ModelCatalogSection />
    </div>
  );
}
