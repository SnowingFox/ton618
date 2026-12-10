import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export interface WindowState {
  x?: number;
  y?: number;
  width?: number;
  height?: number;
  isMaximized?: boolean;
  isFullScreen?: boolean;
}

export interface Rectangle {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface DisplayWorkArea {
  x: number;
  y: number;
  width: number;
  height: number;
}

export const DEFAULT_WINDOW_WIDTH = 1320;
export const DEFAULT_WINDOW_HEIGHT = 860;
export const MIN_WINDOW_WIDTH = 960;
export const MIN_WINDOW_HEIGHT = 620;

export const WINDOW_STATE_FILENAME = "window-state.json";

export function windowStateFilePath(userDataPath: string): string {
  return join(userDataPath, WINDOW_STATE_FILENAME);
}

export function parseWindowState(raw: string): WindowState {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return {};
    }
    const obj = parsed as Record<string, unknown>;
    const out: WindowState = {};
    for (const key of ["x", "y", "width", "height"] as const) {
      const value = obj[key];
      if (typeof value === "number" && Number.isFinite(value)) {
        out[key] = Math.round(value);
      }
    }
    if (typeof obj.isMaximized === "boolean") out.isMaximized = obj.isMaximized;
    if (typeof obj.isFullScreen === "boolean") out.isFullScreen = obj.isFullScreen;
    return out;
  } catch {
    return {};
  }
}

export function loadWindowState(filePath: string): WindowState {
  try {
    return parseWindowState(readFileSync(filePath, "utf8"));
  } catch {
    return {};
  }
}

export function saveWindowStateToFile(
  filePath: string,
  state: WindowState,
): void {
  try {
    writeFileSync(filePath, JSON.stringify(state, null, 2), "utf8");
  } catch {
    // Ignore disk-full or permission failures; defaults will be used next launch.
  }
}

function intersectionArea(a: Rectangle, b: Rectangle): number {
  const width = Math.max(
    0,
    Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x),
  );
  const height = Math.max(
    0,
    Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y),
  );
  return width * height;
}

export function rectanglesIntersect(a: Rectangle, b: Rectangle): boolean {
  return intersectionArea(a, b) > 0;
}

function isUsableWorkArea(
  area: DisplayWorkArea | undefined | null,
): area is DisplayWorkArea {
  return area != null && area.width > 0 && area.height > 0;
}

/**
 * Resolve persisted window bounds against connected displays so a window saved
 * on a disconnected external monitor never restores off-screen.
 */
export function resolveWindowOptions(
  saved: WindowState,
  displays: DisplayWorkArea[],
  primaryWorkArea?: DisplayWorkArea,
): {
  width: number;
  height: number;
  x?: number;
  y?: number;
  isMaximized: boolean;
  isFullScreen: boolean;
} {
  const width = Math.max(
    MIN_WINDOW_WIDTH,
    typeof saved.width === "number" && saved.width > 0
      ? saved.width
      : DEFAULT_WINDOW_WIDTH,
  );
  const height = Math.max(
    MIN_WINDOW_HEIGHT,
    typeof saved.height === "number" && saved.height > 0
      ? saved.height
      : DEFAULT_WINDOW_HEIGHT,
  );

  const savedBounds =
    saved.x != null &&
    saved.y != null &&
    saved.width != null &&
    saved.height != null &&
    saved.width > 0 &&
    saved.height > 0
      ? { x: saved.x, y: saved.y, width: saved.width, height: saved.height }
      : null;

  const workArea = savedBounds
    ? displays.reduce<DisplayWorkArea | null>((best, candidate) => {
        if (candidate.width <= 0 || candidate.height <= 0) return best;
        const candidateArea = intersectionArea(savedBounds, candidate);
        if (candidateArea === 0) return best;
        return !best || candidateArea > intersectionArea(savedBounds, best)
          ? candidate
          : best;
      }, null)
    : null;

  const clampTarget =
    workArea ?? [primaryWorkArea, ...displays].find(isUsableWorkArea) ?? null;

  const resolvedWidth = clampTarget ? Math.min(width, clampTarget.width) : width;
  const resolvedHeight = clampTarget
    ? Math.min(height, clampTarget.height)
    : height;

  return {
    width: resolvedWidth,
    height: resolvedHeight,
    ...(workArea && savedBounds
      ? {
          x: Math.min(
            Math.max(savedBounds.x, workArea.x),
            workArea.x + workArea.width - resolvedWidth,
          ),
          y: Math.min(
            Math.max(savedBounds.y, workArea.y),
            workArea.y + workArea.height - resolvedHeight,
          ),
        }
      : {}),
    isMaximized: saved.isMaximized === true,
    isFullScreen: saved.isFullScreen === true,
  };
}

export function snapshotWindowState(win: {
  isDestroyed: () => boolean;
  getNormalBounds: () => Rectangle;
  isMaximized: () => boolean;
  isFullScreen: () => boolean;
}): WindowState | null {
  if (!win || win.isDestroyed()) return null;
  try {
    const bounds = win.getNormalBounds();
    return {
      x: bounds.x,
      y: bounds.y,
      width: bounds.width,
      height: bounds.height,
      isMaximized: win.isMaximized(),
      isFullScreen: win.isFullScreen(),
    };
  } catch {
    return null;
  }
}
