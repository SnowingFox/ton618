import type * as React from "react";
import {
  Kbd,
  KbdGroup,
  SettingsCard,
  SettingsRow,
  SettingsSection,
} from "@ton618/ui";

const GLOBAL_SHORTCUTS = [
  { title: "Open Command Palette", description: "Search threads, switch themes, and jump anywhere.", keys: ["⌘", "K"] },
  { title: "New Thread", description: "Jump straight to the Home composer.", keys: ["⌘", "N"] },
  { title: "Toggle Sidebar", description: "Collapse or expand the thread sidebar.", keys: ["⌘", "B"] },
  { title: "Open Settings", description: "Open searchable workbench preferences.", keys: ["⌘", ","] },
];

const COMPOSER_SHORTCUTS = [
  { title: "Submit Prompt", description: "Send prompt (or steer when running).", keys: ["Enter"] },
  { title: "Insert Newline", description: "Add a line break inside the composer.", keys: ["⇧", "Enter"] },
  { title: "Force Submit", description: "Submit regardless of Enter-to-send setting.", keys: ["⌘", "Enter"] },
  { title: "Slash Commands", description: "Toggle /plan, /fast, /compact, or /clear.", keys: ["/"] },
  { title: "File Mentions", description: "Fuzzy-search files on the selected Devbox target.", keys: ["@"] },
];

export function ShortcutsSettings(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          Shortcuts
        </h1>
        <p className="text-caption text-muted-foreground-2">
          Keyboard bindings for fast navigation across web and desktop.
        </p>
      </div>

      <SettingsSection title="Global">
        <SettingsCard>
          {GLOBAL_SHORTCUTS.map((item) => (
            <SettingsRow
              key={item.title}
              title={item.title}
              description={item.description}
              control={
                <KbdGroup>
                  {item.keys.map((k) => (
                    <Kbd key={k}>{k}</Kbd>
                  ))}
                </KbdGroup>
              }
            />
          ))}
        </SettingsCard>
      </SettingsSection>

      <SettingsSection title="Composer">
        <SettingsCard>
          {COMPOSER_SHORTCUTS.map((item) => (
            <SettingsRow
              key={item.title}
              title={item.title}
              description={item.description}
              control={
                <KbdGroup>
                  {item.keys.map((k) => (
                    <Kbd key={k}>{k}</Kbd>
                  ))}
                </KbdGroup>
              }
            />
          ))}
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
