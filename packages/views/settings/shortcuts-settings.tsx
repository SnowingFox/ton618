import type * as React from "react";
import {
  Kbd,
  KbdGroup,
  SettingsCard,
  SettingsRow,
  SettingsSection,
} from "@ton618/ui";
import { SettingsPageHeader } from "./settings-page-header";

const GLOBAL_SHORTCUTS = [
  { title: "Open Command Palette", keys: ["⌘", "K"] },
  { title: "New Thread", keys: ["⌘", "N"] },
  { title: "Toggle Sidebar", keys: ["⌘", "B"] },
  { title: "Open Settings", keys: ["⌘", ","] },
];

const COMPOSER_SHORTCUTS: { title: string; hint?: string; keys: string[] }[] = [
  { title: "Submit Prompt", keys: ["Enter"] },
  { title: "Insert Newline", keys: ["⇧", "Enter"] },
  { title: "Force Submit", hint: "Sends also when Enter makes a new line", keys: ["⌘", "Enter"] },
  { title: "Slash Commands", keys: ["/"] },
  { title: "File Mentions", keys: ["@"] },
];

export function ShortcutsSettings(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="Shortcuts"
      />

      <SettingsSection title="Global">
        <SettingsCard>
          {GLOBAL_SHORTCUTS.map((item) => (
            <SettingsRow
              key={item.title}
              title={item.title}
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
              hint={item.hint}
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
