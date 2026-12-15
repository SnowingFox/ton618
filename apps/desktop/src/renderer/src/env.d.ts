/// <reference types="vite/client" />

import type { Ton618DesktopAPI } from "../../shared/ipc-types";

declare global {
  interface Window {
    ton618Desktop?: Ton618DesktopAPI;
  }
}

export {};
