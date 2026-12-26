import * as React from "react";
import { createRoot } from "react-dom/client";
import { Hint } from "../components/ui/hint";
import { SettingsCard, SettingsRow } from "../components/ui/settings-card";
import { TooltipProvider } from "../components/ui/tooltip";

function Page() {
  const [on, setOn] = React.useState(false);
  return (
    <TooltipProvider>
      <div style={{ padding: 80, width: 340 }}>
        <SettingsCard>
          <SettingsRow title="Allow private threads" hint="Only its creator sees a private thread" control={<span>on</span>} />
        </SettingsCard>
        <label>
          <input type="checkbox" checked={on} onChange={() => setOn(!on)} />
          <Hint text="Start threads and send messages">Threads</Hint>
        </label>
        <p>elsewhere</p>
      </div>
    </TooltipProvider>
  );
}
createRoot(document.getElementById("root")!).render(<Page />);
