import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Dialog } from "@ton618/ui";
import { ChatLink, ConnectedMoment } from "./lark-connected-moment";

describe("TON-602: Feishu/Lark connected moment & CTA hierarchy", () => {
  test("ConnectedMoment renders paired LarkLogo + CaptainAvatar emblem, calm copy, and flat summary well", () => {
    const html = renderToStaticMarkup(
      <Dialog open>
        <ConnectedMoment
          botName="ReleaseBot"
          captainName="atlas"
          captainId="cap-1"
          region="feishu"
        />
      </Dialog>,
    );

    expect(html).toContain('data-slot="lark-connected"');
    expect(html).toContain('data-slot="lark-connected-emblem"');
    expect(html).toContain('data-slot="lark-connected-summary"');
    expect(html).toContain("Connected to atlas");
    expect(html).toContain("DM it, or @mention it in a group.");
    expect(html).toContain("ReleaseBot");
    expect(html).toContain("Feishu");
    expect(html).toContain("bg-section");
    // No giant 52px SuccessCheck circle
    expect(html).not.toContain('data-slot="success-check"');
  });

  test("ConnectedMoment inline mode renders role=status without DialogTitle", () => {
    const html = renderToStaticMarkup(
      <ConnectedMoment
        asDialog={false}
        botName="OpsBot"
        captainName="harbor"
        captainId="cap-2"
        region="lark"
        description="Add it to one Lark group, then bind that group below."
      />,
    );

    expect(html).toContain('role="status"');
    expect(html).toContain("Connected to harbor");
    expect(html).toContain("Lark");
    expect(html).toContain("Add it to one Lark group, then bind that group below.");
    expect(html).not.toContain('data-slot="dialog-title"');
  });

  test("ChatLink defaults to primary CTA styling and returns null without appId", () => {
    const primaryHtml = renderToStaticMarkup(
      <ChatLink region="feishu" appId="cli_abc123" />,
    );
    expect(primaryHtml).toContain('data-slot="lark-open-chat"');
    expect(primaryHtml).toContain("Open chat in Feishu");
    expect(primaryHtml).toContain("bg-primary");
    expect(primaryHtml).toContain("text-primary-foreground");
    expect(primaryHtml).toContain("cli_abc123");

    expect(renderToStaticMarkup(<ChatLink region="feishu" appId="" />)).toBe("");
  });
});
