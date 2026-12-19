import * as React from "react";
import { Monitor, Moon, Sun } from "lucide-react";
import {
  CODE_FONT_SIZE_MAX,
  CODE_FONT_SIZE_MIN,
  useThemeStore,
  useUpdatePreferences,
  type BackgroundEffect,
  type DiffColorPalette,
  type DiffViewMode,
  type ThemeMode,
} from "@galaxia/core";
import {
  SegmentedControl,
  SegmentedControlItem,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Slider,
} from "@galaxia/ui";
import { SettingsPageHeader } from "./settings-page-header";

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
      <SettingsPageHeader
        title="Appearance"
        description="Customize light/dark mode, code typography, diff presentation, and surface effects."
      />

      {/* Theme Mode */}
      <SettingsSection title="Theme">
        <SettingsCard>
          <SettingsRow
            title="Mode"
            description="Choose light, dark, or match your operating system."
            control={
              <SegmentedControl aria-label="Theme mode">
                {MODE_OPTIONS.map((opt) => {
                  const Icon = opt.icon;
                  return (
                    <SegmentedControlItem
                      key={opt.id}
                      active={mode === opt.id}
                      onClick={() => handleModeChange(opt.id)}
                    >
                      <Icon className="size-3.5" />
                      <span>{opt.label}</span>
                    </SegmentedControlItem>
                  );
                })}
              </SegmentedControl>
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
                  className="rounded-md border-[0.5px] border-border-1 bg-section px-3 py-2 font-mono text-foreground"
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
              <SegmentedControl aria-label="Diff layout">
                {(["unified", "split"] as const).map((opt) => (
                  <SegmentedControlItem
                    key={opt}
                    active={diffView === opt}
                    onClick={() => handleDiffViewChange(opt)}
                    className="capitalize"
                  >
                    {opt}
                  </SegmentedControlItem>
                ))}
              </SegmentedControl>
            }
          />

          <SettingsRow
            title="Diff colors"
            description="Switch to a colorblind-friendly blue/orange diff palette."
            control={
              <SegmentedControl aria-label="Diff colors">
                {(
                  [
                    { id: "red-green", label: "Red / Green" },
                    { id: "blue-orange", label: "Blue / Orange" },
                  ] as const
                ).map((opt) => (
                  <SegmentedControlItem
                    key={opt.id}
                    active={diffColors === opt.id}
                    onClick={() => handleDiffColorsChange(opt.id)}
                  >
                    {opt.label}
                  </SegmentedControlItem>
                ))}
              </SegmentedControl>
            }
          />

          <SettingsRow
            title="Background effect"
            description="Adds subtle atmospheric film grain inside the main workspace panel."
            control={
              <SegmentedControl aria-label="Background effect">
                {(
                  [
                    { id: "none", label: "None" },
                    { id: "grain", label: "Grain" },
                  ] as const
                ).map((opt) => (
                  <SegmentedControlItem
                    key={opt.id}
                    active={bgEffect === opt.id}
                    onClick={() => handleBgEffectChange(opt.id)}
                  >
                    {opt.label}
                  </SegmentedControlItem>
                ))}
              </SegmentedControl>
            }
          />
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
