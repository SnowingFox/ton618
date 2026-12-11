// DEV pill and panel, after tmates-multica's devtool, in TON 618's neutral tokens (follows
// light/dark like the rest of the app; no accent colours). The single exception is the MOCK
// SESSION marker, in the muted --warning-fg tone. Scoped to .tdt so nothing leaks into the app.
// Sits above dialogs (z-50), below toasts.
export const DEVTOOL_STYLE = `
.tdt {
  display: contents;
  --tdt-bg: var(--popover);
  --tdt-row: var(--secondary);
  --tdt-row-hover: var(--secondary-hover);
  --tdt-fg: var(--fg);
  --tdt-fg-2: var(--muted-foreground-1);
  --tdt-fg-3: var(--muted-foreground-2);
  --tdt-line: var(--border-1);
  --tdt-line-2: var(--border-2);
  --tdt-mono: var(--font-geist-mono, ui-monospace, SFMono-Regular, Menlo, monospace);
  font-family: var(--font-inter, system-ui), sans-serif;
  font-size: 11px;
  line-height: 1.35;
  color: var(--tdt-fg);
}
.tdt *, .tdt *::before, .tdt *::after { box-sizing: border-box; }
.tdt-pill {
  position: fixed;
  right: 0;
  z-index: 90;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 7px 4px 7px 5px;
  border: 1px solid var(--tdt-line-2);
  border-right: none;
  border-radius: 6px 0 0 6px;
  background: var(--tdt-bg);
  color: var(--tdt-fg-3);
  font: 600 9.5px / 1 var(--tdt-mono);
  letter-spacing: 0.08em;
  writing-mode: vertical-rl;
  cursor: grab;
  opacity: 0.7;
  box-shadow: var(--shadow-card, none);
  transform: translateY(-50%);
  transition: opacity 120ms, color 120ms;
  touch-action: none;
  user-select: none;
  -webkit-app-region: no-drag;
}
.tdt-pill:hover,
.tdt-pill[aria-expanded="true"],
.tdt-pill:focus-visible { opacity: 1; color: var(--tdt-fg); outline: none; }
.tdt-pill:active { cursor: grabbing; }
.tdt-pill-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--warning-fg);
}
.tdt-panel {
  position: fixed;
  top: 44px;
  right: 30px;
  z-index: 90;
  display: flex;
  flex-direction: column;
  width: min(320px, calc(100vw - 40px));
  max-height: max(160px, calc(100dvh - 44px - 72px));
  border: 1px solid var(--tdt-line-2);
  border-radius: var(--radius-card, 8px);
  background: var(--tdt-bg);
  box-shadow: var(--shadow-sheet, 0 12px 40px rgb(0 0 0 / 0.25));
  -webkit-app-region: no-drag;
}
.tdt-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 7px 6px 7px 10px;
  border-bottom: 1px solid var(--tdt-line);
  color: var(--tdt-fg-2);
  font-weight: 600;
}
.tdt-header-title { display: flex; align-items: center; gap: 6px; min-width: 0; }
.tdt-icon-button {
  display: grid;
  flex: none;
  place-items: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: 4px;
  background: none;
  color: var(--tdt-fg-3);
  cursor: pointer;
}
.tdt-icon-button:hover { background: var(--tdt-row-hover); color: var(--tdt-fg); }
.tdt-icon-button[data-small] { width: 18px; height: 18px; }
.tdt-scroll { overflow-y: auto; overscroll-behavior: contain; padding: 4px; }
.tdt-folder + .tdt-folder { margin-top: 3px; }
.tdt-folder-title {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 5px 6px;
  border: none;
  border-radius: 4px;
  background: var(--tdt-row);
  color: var(--tdt-fg);
  font: inherit;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}
.tdt-folder-title:hover { background: var(--tdt-row-hover); }
.tdt-folder-title svg { flex: none; color: var(--tdt-fg-3); transition: transform 120ms; }
.tdt-folder-title[aria-expanded="true"] svg { transform: rotate(90deg); }
.tdt-folder-trailing {
  margin-left: auto;
  overflow: hidden;
  color: var(--tdt-fg-3);
  font-weight: 400;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tdt-folder-body { display: flex; flex-direction: column; gap: 3px; padding: 6px 4px 4px 10px; }
.tdt-row {
  display: grid;
  grid-template-columns: 78px minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  min-height: 22px;
}
.tdt-label { overflow: hidden; color: var(--tdt-fg-3); text-overflow: ellipsis; white-space: nowrap; }
.tdt-value { display: flex; align-items: center; gap: 4px; min-width: 0; font-family: var(--tdt-mono); }
.tdt-value-text { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tdt-value-text[data-wrap] { overflow: visible; white-space: normal; overflow-wrap: anywhere; }
.tdt-muted { color: var(--tdt-fg-3); }
.tdt-input {
  width: 100%;
  height: 22px;
  padding: 0 6px;
  border: 1px solid var(--tdt-line-2);
  border-radius: 4px;
  outline: none;
  background: var(--field-bg, transparent);
  color: var(--tdt-fg);
  font: inherit;
  font-family: var(--tdt-mono);
}
.tdt-input:focus { border-color: var(--ring); }
.tdt-buttons { display: flex; flex-wrap: wrap; gap: 4px; }
.tdt-buttons .tdt-button { flex: 1 1 auto; }
.tdt-button {
  margin-top: 2px;
  padding: 4px 8px;
  border: 1px solid var(--tdt-line-2);
  border-radius: 4px;
  background: var(--button, transparent);
  color: var(--tdt-fg);
  font: inherit;
  text-align: center;
  cursor: pointer;
}
.tdt-button:hover:not(:disabled) { background: var(--button-hover, var(--tdt-row-hover)); }
.tdt-button:disabled { opacity: 0.45; cursor: default; }
.tdt-button[data-danger] { color: var(--destructive); }
.tdt-button[data-active] { background: var(--tdt-row-hover); border-color: var(--tdt-line-2); font-weight: 600; }
.tdt-persona {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 1px 8px;
  width: 100%;
  margin: 0;
  padding: 5px 7px;
  text-align: left;
}
.tdt-persona-desc { grid-column: 1 / 3; color: var(--tdt-fg-3); }
.tdt-persona-provider { color: var(--tdt-fg-3); font-family: var(--tdt-mono); }
.tdt-check { display: flex; align-items: center; gap: 6px; color: var(--tdt-fg-2); cursor: pointer; }
.tdt-check input { margin: 0; accent-color: var(--primary); }
.tdt-status { display: inline-flex; align-items: center; gap: 5px; min-width: 0; }
.tdt-status::before {
  content: "";
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  border: 1px solid var(--tdt-fg-3);
}
.tdt-status[data-tone="on"]::before { background: var(--tdt-fg-2); border-color: var(--tdt-fg-2); }
.tdt-status[data-tone="bad"]::before { background: var(--destructive); border-color: var(--destructive); }
.tdt-note { margin: 2px 0 0; color: var(--tdt-fg-3); line-height: 1.4; }
.tdt-note[data-tone="bad"] { color: var(--destructive); }
.tdt-mock-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 5px;
  border: 1px solid color-mix(in oklch, var(--warning-fg) 45%, transparent);
  border-radius: 999px;
  color: var(--warning-fg);
  font: 600 9.5px / 1.3 var(--tdt-mono);
  letter-spacing: 0.06em;
  white-space: nowrap;
}
.tdt-requests { display: flex; flex-direction: column; margin: 0; padding: 0; list-style: none; font-family: var(--tdt-mono); }
.tdt-requests li {
  display: grid;
  grid-template-columns: 44px minmax(0, 1fr) auto;
  column-gap: 6px;
  padding: 3px 0;
  border-bottom: 1px solid var(--tdt-line);
}
.tdt-requests li > :last-child { grid-column: 2 / 4; }
.tdt-request-path { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tdt-request-status { font-variant-numeric: tabular-nums; }
.tdt-request-status[data-tone="bad"] { color: var(--destructive); }
.tdt-request-status[data-tone="warn"] { color: var(--tdt-fg); font-weight: 600; }
.tdt-num { font-variant-numeric: tabular-nums; }
`;

/** The MOCK SESSION strip: a thin, muted-amber line across the top plus a compact tag. */
export const MOCK_SESSION_STYLE = `
.tdt-mock-strip {
  position: fixed;
  inset: 0 0 auto 0;
  z-index: 95;
  height: 2px;
  background: var(--warning-fg);
  opacity: 0.85;
  pointer-events: none;
}
.tdt-mock-badge {
  position: fixed;
  top: 2px;
  left: 50%;
  z-index: 95;
  transform: translateX(-50%);
  padding: 1px 7px 2px;
  border-radius: 0 0 5px 5px;
  background: var(--warning-fg);
  color: var(--bg);
  font: 600 9px / 1.4 var(--font-geist-mono, ui-monospace, monospace);
  letter-spacing: 0.1em;
  white-space: nowrap;
  pointer-events: none;
  user-select: none;
}
`;
