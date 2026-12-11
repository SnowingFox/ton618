/// <reference types="vite/client" />

import type { ElectronAPI } from "@electron-toolkit/preload";
import type { Ton618DesktopAPI } from "../../shared/ipc-types";

declare global {
  interface Window {
    electron?: ElectronAPI;
    ton618Desktop?: Ton618DesktopAPI;
  }
}

export {};
