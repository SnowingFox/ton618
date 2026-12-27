import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  resetClientStateForWorkspaceSwitch,
  type PairedDevice,
} from "@ton618/core";
import { Button } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { OnboardingDeviceStep } from "../../onboarding/onboarding-device-step";
import { ONBOARDING_STEPS } from "../../onboarding/onboarding-model";
import { OnboardingFooter } from "../../onboarding/onboarding-wizard-nav";
import { useOnboardingWizard } from "../../onboarding/use-onboarding-wizard";
import { MagpieGuideSheet } from "../../setup/magpie-guide";
import { AddDeviceDialog } from "../desktop-device-cards";

const queryClient = createDefaultQueryClient();
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

function setMe(workspaceId: string) {
  queryClient.setQueryData(queryKeys.auth.me(), {
    userId: "owner",
    kind: "user",
    role: "owner",
    activeWorkspaceId: workspaceId,
    workspaceId,
    workspaces: [
      { id: "ws-a", role: "owner" },
      { id: "ws-b", role: "owner" },
    ],
  });
}

function OnboardingWizardFixture() {
  const w = useOnboardingWizard();
  return (
    <div data-slot="wizard-fixture">
      <OnboardingDeviceStep onAdded={() => w.setDeviceAdded(true)} />
      <OnboardingFooter
        step={ONBOARDING_STEPS.device}
        canAdvance
        deviceAdded={w.deviceAdded}
        official={false}
        included={false}
        billingLoading={false}
        submittingPlan={null}
        desktopRequired={false}
        totalSelectedImport={0}
        importing={false}
        onBack={() => undefined}
        onNext={() => undefined}
        onImportSelected={() => undefined}
        onFinishFree={() => undefined}
      />
    </div>
  );
}

function Fixture() {
  const mode = new URLSearchParams(location.search).get("mode") || "onboarding";
  const [added, setAdded] = React.useState<string[]>([]);
  const onAdded = React.useCallback((d: PairedDevice) => {
    setAdded((prev) => [...prev, d.name]);
  }, []);

  const switchToB = React.useCallback(() => {
    resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "ws-b" });
    setMe("ws-b");
  }, []);

  React.useEffect(() => {
    const onSwitch = () => switchToB();
    const onRefresh = () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
    };
    const onRefreshGateway = () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.gateway.status() });
    };
    window.addEventListener("fixture:switch-b", onSwitch);
    window.addEventListener("fixture:refresh-devices", onRefresh);
    window.addEventListener("fixture:refresh-gateway", onRefreshGateway);
    return () => {
      window.removeEventListener("fixture:switch-b", onSwitch);
      window.removeEventListener("fixture:refresh-devices", onRefresh);
      window.removeEventListener("fixture:refresh-gateway", onRefreshGateway);
    };
  }, [switchToB]);

  return (
    <NavigationProvider
      adapter={{
        pathname: "/devices",
        searchParams: new URLSearchParams(),
        hash: "",
        push: () => undefined,
        replace: () => undefined,
        back: () => undefined,
        forward: () => undefined,
      }}
    >
      <div>
        <output data-testid="added">{added.join(",")}</output>
        <Button type="button" onClick={switchToB}>
          Switch to B
        </Button>
        <Button
          type="button"
          onClick={() => void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() })}
        >
          Refresh devices
        </Button>
        {mode === "onboarding" && <OnboardingDeviceStep onAdded={onAdded} />}
        {mode === "wizard" && (
          <MemoryRouter initialEntries={["/onboarding"]}>
            <OnboardingWizardFixture />
          </MemoryRouter>
        )}
        {mode === "dialog" && (
          <AddDeviceDialog open initialMode="cli" onOpenChange={() => undefined} />
        )}
        {mode === "magpie" && <MagpieGuideSheet open onOpenChange={() => undefined} />}
      </div>
    </NavigationProvider>
  );
}

setMe("ws-a");
createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <Fixture />
  </CoreProvider>,
);
