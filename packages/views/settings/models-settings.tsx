import type * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  queryKeys,
  useCore,
  useDiscoverProviders,
  useProbeQuotas,
} from "@ton618/core";
import { cn, toast } from "@ton618/ui";
import { ConnectionsSection } from "./models/connections-section";
import { GatewaySection } from "./models/gateway-section";
import { ModelCatalogSection } from "./models/model-catalog-section";
import { SettingsPageHeader } from "./settings-page-header";

export function ModelsSettings(): React.JSX.Element {
  const { queryClient } = useCore();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const refreshing = discoverProviders.isPending || probeQuotas.isPending;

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
          <button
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
          </button>
        }
      />
      <ConnectionsSection />
      <GatewaySection />
      <ModelCatalogSection />
    </div>
  );
}
