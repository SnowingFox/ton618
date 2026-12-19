/**
 * Sender checks for every ipcMain channel (TON-115).
 *
 * Only the app window's own renderer may call the desktop API. Browser tabs
 * (WebContentsViews in the `persist:ton618-browser` session), subframes, popups and app
 * windows that navigated away from the bundled renderer are refused. `trustedHandle` and
 * `trustedOn` wrap ipcMain.handle / ipcMain.on so a handler never runs for an untrusted sender.
 */
import { ipcMain, type IpcMainEvent, type IpcMainInvokeEvent } from "electron";
import { isTrustedAppFrame, type AppRendererEntry } from "./security";

const appWebContentsIds = new Set<number>();
let rendererEntry: AppRendererEntry | null = null;

/** Main tells the guard which document is the app renderer (file:// in builds, Vite in dev). */
export function setAppRendererEntry(entry: AppRendererEntry): void {
  rendererEntry = entry;
}

/** Register an app window's webContents as allowed to call the desktop API. */
export function registerAppWebContents(webContents: Electron.WebContents): void {
  const id = webContents.id;
  appWebContentsIds.add(id);
  webContents.once("destroyed", () => {
    appWebContentsIds.delete(id);
  });
}

export function isTrustedSender(event: IpcMainEvent | IpcMainInvokeEvent): boolean {
  if (!rendererEntry) return false;
  return isTrustedAppFrame(event, appWebContentsIds, rendererEntry);
}

function refuse(channel: string, event: IpcMainEvent | IpcMainInvokeEvent): void {
  let url = "";
  try {
    url = event.senderFrame?.url ?? "";
  } catch {
    // Frame already gone.
  }
  console.warn(`[galaxia:security] refused IPC ${channel} from untrusted sender ${url.slice(0, 120)}`);
}

/** ipcMain.handle that rejects untrusted senders. */
export function trustedHandle(
  channel: string,
  handler: (event: IpcMainInvokeEvent, ...args: unknown[]) => unknown,
): void {
  ipcMain.handle(channel, (event, ...args) => {
    if (!isTrustedSender(event)) {
      refuse(channel, event);
      throw new Error("Not allowed");
    }
    return handler(event, ...args);
  });
}

/** ipcMain.on that drops messages from untrusted senders (sync callers get `undefined`). */
export function trustedOn(
  channel: string,
  listener: (event: IpcMainEvent, ...args: unknown[]) => void,
): void {
  ipcMain.on(channel, (event, ...args) => {
    if (!isTrustedSender(event)) {
      refuse(channel, event);
      event.returnValue = undefined;
      return;
    }
    listener(event, ...args);
  });
}
