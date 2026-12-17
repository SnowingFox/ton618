import * as React from "react";
import { createRoot } from "react-dom/client";
import { migrateLegacyLocalStorage } from "@galaxia/core/platform";
import "./globals.css";
import { App } from "./App";

// TON-187: copy pre-rename `ton618.*` localStorage keys to their `galaxia.*` names.
migrateLegacyLocalStorage();

const rootElement = document.getElementById("root");
if (!rootElement) {
  throw new Error("Root element #root not found");
}

createRoot(rootElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
