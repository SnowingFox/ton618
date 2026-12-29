import type * as React from "react";
import {
  Kbd,
  KbdGroup,
  SettingsCard,
  SettingsRow,
  SettingsSection,
} from "@ton618/ui";
import { SettingsPage } from "./settings-page";

const GLOBAL_SHORTCUTS = [
  { title: "Command palette", keys: ["⌘", "K"] },
  { title: "New thread", keys: ["⌘", "N"] },
  { title: "Toggle sidebar", keys: ["⌘", "B"] },
  { title: "Open settings", keys: ["⌘", ","] },
];

const COMPOSER_SHORTCUTS = [
  { title: "Send", keys: ["Enter"] },
  { title: "New line", keys: ["⇧", "Enter"] },
  { title: "Always send", keys: ["⌘", "Enter"] },
  { title: "Commands", keys: ["/"] },
  { title: "Files", keys: ["@"] },
];

function Shortcuts({ items }: { items: typeof GLOBAL_SHORTCUTS }): React.JSX.Element {
  return (
    <SettingsCard>
      {items.map((item) => (
        <SettingsRow
          key={item.title}
          title={item.title}
          className="min-h-12 py-2"
          control={<KbdGroup>{item.keys.map((k) => <Kbd key={k}>{k}</Kbd>)}</KbdGroup>}
        />
      ))}
    </SettingsCard>
  );
}

export function ShortcutsSettings(): React.JSX.Element {
  return (
    <SettingsPage title="Shortcuts">
      <Shortcuts items={GLOBAL_SHORTCUTS} />
      <SettingsSection title="Composer">
        <Shortcuts items={COMPOSER_SHORTCUTS} />
      </SettingsSection>
    </SettingsPage>
  );
}
