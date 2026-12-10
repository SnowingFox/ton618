import type * as React from "react";
import { RefreshCw } from "lucide-react";
import { useDiscoverProviders, useProbeQuotas } from "@ton618/core";
import { Button, cn, toast } from "@ton618/ui";
import { ByokSection } from "./models/byok-section";
import { GatewaySection } from "./models/gateway-section";
import { ModelCatalogSection } from "./models/model-catalog-section";
import { SubscriptionsSection } from "./models/subscriptions-section";
import { SettingsPageHeader } from "./settings-page-header";

export function ModelsSettings(): React.JSX.Element {
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const refreshing = discoverProviders.isPending || probeQuotas.isPending;

  const handleRefresh = () => {
    discoverProviders.mutate(undefined, {
      onSuccess: (found) =>
        toast.success(`Refreshed · ${found.length} provider${found.length === 1 ? "" : "s"} found`),
      onError: (err) => toast.error(err.message),
    });
    probeQuotas.mutate(undefined);
  };

  return (
    <div className="flex flex-col gap-8">
      <SettingsPageHeader
        title="Models & Subscriptions"
        description="Your plans, the relay that reaches them, and every model you can pick."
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
      <SubscriptionsSection />
      <GatewaySection />
      <ModelCatalogSection />
      <ByokSection />
    </div>
  );
}
