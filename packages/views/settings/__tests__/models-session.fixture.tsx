import { createRoot } from "react-dom/client";
import { Ton618WebApp } from "../../web-app";

// Start the onboarding fixture at Models without changing the app's router.
if (location.pathname === "/onboarding") history.replaceState({}, "", "/onboarding?step=4");

// Exercise the same session watcher and query cache reset as a real account switch.
createRoot(document.getElementById("root")!).render(
  <Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />,
);
