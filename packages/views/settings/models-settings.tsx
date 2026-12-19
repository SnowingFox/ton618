import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  queryKeys,
  useCore,
  useDiscoverProviders,
  useProbeQuotas,
} from "@ton618/core";
import {
  Button, cn, toast } from "@ton618/ui";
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
  const { queryClient } = useCore();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const refreshing = discoverProviders.isPending || probeQuotas.isPending;
  const nav = useNavigation();
  const connectTarget = parseConnectTarget(nav.searchParams.get("connect"));
  const gatewayRef = React.useRef<HTMLDivElement>(null);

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
    discoverProviders.mutate(undefined, {
      onSuccess: (found) => {
        const activeCount = found.filter((p) => p.available).length;
        toast.success(
          `Refreshed · ${activeCount} active ${activeCount === 1 ? "provider" : "providers"}`,
        );
        void queryClient.invalidateQueries({
          queryKey: queryKeys.gateway.status(),
        });
      },
      onError: (err) => toast.error(err.message),
    });
    probeQuotas.mutate(undefined);
  };

  return (
    <div className="flex flex-col gap-8">
      <SettingsPageHeader
        title="Models"
        description="Manage provider connections, local relay status, and available models."
        actions={
          <Button variant="ghost"
            type="button"
            disabled={refreshing}
            onClick={handleRefresh}
            className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3 text-label font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
          >
            <RefreshCw
              className={cn(
                "size-3.5 text-muted-foreground-1",
                refreshing && "animate-spin",
              )}
            />
            <span>{refreshing ? "Refreshing…" : "Refresh"}</span>
          </Button>
        }
      />
      <ConnectionsSection
        connectTarget={connectTarget === "codex" || connectTarget === "claude" ? connectTarget : null}
        onConnectHandled={clearConnectParam}
      />
      <div ref={gatewayRef} className="scroll-mt-6">
        <GatewaySection />
      </div>
      <ModelCatalogSection />
    </div>
  );
}
