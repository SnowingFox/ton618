import { createRoot } from "react-dom/client";
import { Ton618WebApp } from "../../web-app";

// Exercise the same session watcher and query cache reset as a real account switch.
createRoot(document.getElementById("root")!).render(
  <Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid" />,
);
