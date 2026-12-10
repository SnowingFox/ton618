import * as React from "react";
import { Check, Monitor, Moon, Sun } from "lucide-react";
import {
  CODE_FONT_SIZE_MAX,
  CODE_FONT_SIZE_MIN,
  normalizeTonColorTheme,
  useThemeStore,
  useUpdatePreferences,
  type BackgroundEffect,
  type DiffColorPalette,
  type DiffViewMode,
  type ThemeMode,
} from "@ton618/core";
import {
  TON_COLOR_THEMES,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Slider,
  cn,
} from "@ton618/ui";

const MODE_OPTIONS: readonly {
  id: ThemeMode;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
}[] = [
  { id: "light", label: "Light", icon: Sun },
  { id: "dark", label: "Dark", icon: Moon },
  { id: "system", label: "System", icon: Monitor },
];

export function AppearanceSettings(): React.JSX.Element {
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  const colorTheme = useThemeStore((s) => s.colorTheme);
  const setColorTheme = useThemeStore((s) => s.setColorTheme);
  const codeFontSize = useThemeStore((s) => s.codeFontSize);
  const setCodeFontSize = useThemeStore((s) => s.setCodeFontSize);
  const diffView = useThemeStore((s) => s.diffView);
  const setDiffView = useThemeStore((s) => s.setDiffView);
  const diffColors = useThemeStore((s) => s.diffColors);
  const setDiffColors = useThemeStore((s) => s.setDiffColors);
  const bgEffect = useThemeStore((s) => s.bgEffect);
  const setBgEffect = useThemeStore((s) => s.setBgEffect);

  const updatePrefs = useUpdatePreferences();

  const handleModeChange = (next: ThemeMode) => {
    setMode(next);
    updatePrefs.mutate({ themeMode: next });
  };

  const handleColorThemeChange = (id: string) => {
    setColorTheme(id);
    updatePrefs.mutate({ colorTheme: id });
  };

  const handleFontSizeChange = (size: number) => {
    setCodeFontSize(size);
    updatePrefs.mutate({ codeFontSize: size });
  };

  const handleDiffViewChange = (next: DiffViewMode) => {
    setDiffView(next);
    updatePrefs.mutate({ diffView: next });
  };

  const handleDiffColorsChange = (next: DiffColorPalette) => {
    setDiffColors(next);
    updatePrefs.mutate({ diffColors: next });
  };

  const handleBgEffectChange = (next: BackgroundEffect) => {
    setBgEffect(next);
    updatePrefs.mutate({ bgEffect: next });
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          Appearance
        </h1>
        <p className="text-caption text-muted-foreground-2">
          Customize light/dark mode, color themes, code typography, and diff
          presentation.
        </p>
      </div>

      {/* Theme Mode + Color Theme Grid */}
      <SettingsSection title="Theme">
        <SettingsCard>
          <SettingsRow
            title="Mode"
            description="Choose light, dark, or match your operating system."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {MODE_OPTIONS.map((opt) => {
                  const Icon = opt.icon;
                  const active = mode === opt.id;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => handleModeChange(opt.id)}
                      className={cn(
                        "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors",
                        active
                          ? "bg-card text-foreground shadow-plate"
                          : "text-muted-foreground-1 hover:text-foreground",
                      )}
                    >
                      <Icon className="size-3.5" />
                      <span>{opt.label}</span>
                    </button>
                  );
                })}
              </div>
            }
          />

          <SettingsRow
            title="Color theme"
            description="Applies live OKLCH surface and accent tokens across light and dark modes."
            stacked
            control={
              <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-4">
                {TON_COLOR_THEMES.map((preset) => {
                  const active = normalizeTonColorTheme(colorTheme) === preset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      onClick={() => handleColorThemeChange(preset.id)}
                      className={cn(
                        "group/theme relative flex cursor-pointer flex-col overflow-hidden rounded-lg border text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring",
                        active
                          ? "border-primary ring-2 ring-primary/25"
                          : "border-border-1 hover:border-border-3",
                      )}
                    >
                      {/* Dual-tone Light / Dark Split Preview */}
                      <div className="grid h-12 w-full grid-cols-2 overflow-hidden">
                        {/* Light Half */}
                        <div
                          className="relative flex flex-col justify-between p-2"
                          style={{ backgroundColor: preset.lightBg }}
                        >
                          <div className="flex items-center gap-1">
                            <span
                              className="h-1.5 w-5 rounded-full"
                              style={{ backgroundColor: preset.lightAccent }}
                            />
                            <span className="h-1.5 w-3 rounded-full bg-black/15" />
                          </div>
                          <div className="h-2.5 w-full rounded-[3px] bg-white/80 shadow-xs" />
                        </div>

                        {/* Dark Half */}
                        <div
                          className="relative flex flex-col justify-between p-2"
                          style={{ backgroundColor: preset.darkBg }}
                        >
                          <div className="flex items-center gap-1">
                            <span
                              className="h-1.5 w-5 rounded-full"
                              style={{ backgroundColor: preset.darkAccent }}
                            />
                            <span className="h-1.5 w-3 rounded-full bg-white/15" />
                          </div>
                          <div className="h-2.5 w-full rounded-[3px] bg-white/10" />
                        </div>
                      </div>

                      {/* Theme Name */}
                      <div className="flex items-center justify-between gap-1 border-t border-border-1 bg-card px-2.5 py-1.5">
                        <span className="truncate text-caption font-medium text-foreground">
                          {preset.label}
                        </span>
                        {active && (
                          <Check className="size-3.5 shrink-0 text-primary" />
                        )}
                      </div>
                    </button>
                  );
                })}
              </div>
            }
          />
        </SettingsCard>
      </SettingsSection>

      {/* Typography & Surface */}
      <SettingsSection title="Editor & Surface">
        <SettingsCard>
          <SettingsRow
            title="Code font size"
            description="Controls monospace font size in code blocks, diffs, and terminal output."
            stacked
            control={
              <div className="flex flex-col gap-2.5">
                <div className="flex items-center gap-3">
                  <Slider
                    min={CODE_FONT_SIZE_MIN}
                    max={CODE_FONT_SIZE_MAX}
                    step={1}
                    value={[codeFontSize]}
                    onValueChange={(vals) => {
                      const next = Array.isArray(vals) ? vals[0] : vals;
                      if (typeof next === "number") {
                        handleFontSizeChange(next);
                      }
                    }}
                    className="max-w-xs"
                  />
                  <span className="w-10 font-mono text-caption font-medium text-foreground tabular-nums">
                    {codeFontSize}px
                  </span>
                </div>
                <pre
                  className="rounded-md border border-border-1 bg-section px-3 py-2 font-mono text-foreground"
                  style={{ fontSize: `${codeFontSize}px` }}
                >
                  {`const target = await probeDevbox("ssh://gpu-node");`}
                </pre>
              </div>
            }
          />

          <SettingsRow
            title="Diff layout"
            description="Choose unified or side-by-side split view in the Git Diff Drawer."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {(["unified", "split"] as const).map((opt) => (
                  <button
                    key={opt}
                    type="button"
                    onClick={() => handleDiffViewChange(opt)}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-3 text-caption font-medium capitalize transition-colors",
                      diffView === opt
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {opt}
                  </button>
                ))}
              </div>
            }
          />

          <SettingsRow
            title="Diff colors"
            description="Switch to a colorblind-friendly blue/orange diff palette."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {(
                  [
                    { id: "red-green", label: "Red / Green" },
                    { id: "blue-orange", label: "Blue / Orange" },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => handleDiffColorsChange(opt.id)}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors",
                      diffColors === opt.id
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            }
          />

          <SettingsRow
            title="Background effect"
            description="Adds subtle atmospheric film grain inside the main workspace panel."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {(
                  [
                    { id: "none", label: "None" },
                    { id: "grain", label: "Grain" },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => handleBgEffectChange(opt.id)}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-3 text-caption font-medium transition-colors",
                      bgEffect === opt.id
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            }
          />
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
