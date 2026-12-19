import * as React from "react";
import { useWorkspaceEvent } from "@galaxia/core";
import { toast } from "@galaxia/ui";
import { useNavigation } from "../../navigation";
import { linkedAccountNotice } from "./linked-account-notices";

/** Shows a toast when a chat account is linked to or unlinked from the signed-in user. */
export function LinkedAccountNoticesHost(): null {
  const nav = useNavigation();
  useWorkspaceEvent((event) => {
    if (event.type !== "connector.account_linked" && event.type !== "connector.account_unlinked") return;
    const { title, description } = linkedAccountNotice(event.type, event.linked);
    toast(title, {
      description,
      action:
        event.type === "connector.account_linked"
          ? { label: "Review", onClick: () => nav.push("/settings/integrations/lark") }
          : undefined,
    });
  });
  return null;
}
