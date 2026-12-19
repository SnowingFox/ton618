/// <reference types="vite/client" />

import type { GalaxiaDesktopAPI } from "../../shared/ipc-types";

declare global {
  interface Window {
    galaxiaDesktop?: GalaxiaDesktopAPI;
  }
}

export {};
