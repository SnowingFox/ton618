import type * as React from "react";
import { RefreshCw } from "lucide-react";
import { useDiscoverProviders, useProbeQuotas } from "@ton618/core";
import { Button, cn, toast } from "@ton618/ui";
import { ConnectionsSection } from "./models/connections-section";
import { GatewaySection } from "./models/gateway-section";
import { ModelCatalogSection } from "./models/model-catalog-section";
import { SettingsPageHeader } from "./settings-page-header";

export function ModelsSettings(): React.JSX.Element {
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const refreshing = discoverProviders.isPending || probeQuotas.isPending;

  const handleRefresh = () => {
    discoverProviders.mutate(undefined, {
      onSuccess: (found) =>
        toast.success(
          `Refreshed · ${found.length} ${found.length === 1 ? "provider" : "providers"} found`,
        ),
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
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={refreshing}
            onClick={handleRefresh}
          >
            <RefreshCw className={cn("size-3.5", refreshing && "animate-spin")} />
            <span>Refresh</span>
          </Button>
        }
      />
      <ConnectionsSection />
      <GatewaySection />
      <ModelCatalogSection />
    </div>
  );
}
