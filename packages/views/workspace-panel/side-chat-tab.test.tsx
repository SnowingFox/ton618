import { beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { getSideChatStore } from "./side-chat-store";
import { SideChatTab, SideMessageItem } from "./side-chat-tab";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function render(threadId: string, sideId: string): string {
  return renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
      <SideChatTab threadId={threadId} sideId={sideId} onClose={() => undefined} />
    </CoreProvider>,
  );
}

describe("SideChatTab", () => {
  beforeEach(() => getSideChatStore().resetAll());

  test("composer has a keyboard-reachable attach button and the hidden image picker", () => {
    const chat = getSideChatStore().createSideChat("th-r");
    const html = render("th-r", chat.id);
    expect(html).toContain('data-slot="side-chat-attach-button"');
    expect(html).toContain('aria-label="Attach images or files"');
    expect(html).toContain(
      'accept="image/png,image/jpeg,image/gif,image/webp,*/*" tabindex="-1" aria-hidden="true" data-slot="side-chat-file-input"',
    );
    // No thumbnails strip until something is attached.
    expect(html).not.toContain('data-slot="side-chat-attachments"');
    // Same flat edge as the main composer, unchanged while typing. Shared send button slot.
    expect(html).toContain('data-slot="side-chat-composer"');
    expect(html).toContain("border-[0.5px]");
    expect(html).toContain("shadow-card");
    expect(html).not.toMatch(/focus-within:(border|shadow|ring)/);
    expect(html).toContain('data-slot="side-chat-send-button"');
  });

  test("transcript shows images sent with a side question", () => {
    const html = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <SideMessageItem
          message={{
            id: "u1",
            role: "user",
            content: "What is this?",
            attachments: [
              {
                id: "i1",
                kind: "image",
                name: "shot.png",
                mimeType: "image/png",
                dataUrl: "data:image/png;base64,AAAA",
              },
            ],
            status: "done",
            createdAt: "t",
          }}
        />
      </CoreProvider>,
    );
    expect(html).toContain('data-slot="side-chat-user-attachments"');
    expect(html).toContain('data-slot="attachment-thumbnail"');
    expect(html).toContain('src="data:image/png;base64,AAAA"');
    expect(html).toContain('aria-label="Open shot.png"');
    expect(html).toContain("What is this?");
  });

  test("an image-only question renders no empty text bubble", () => {
    const html = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <SideMessageItem
          message={{
            id: "u2",
            role: "user",
            content: "",
            attachments: [{ id: "i2", kind: "image", name: "a.png", dataUrl: "data:image/png;base64,AA" }],
            createdAt: "t",
          }}
        />
      </CoreProvider>,
    );
    expect(html).toContain('data-slot="attachment-thumbnail"');
    expect(html).not.toContain("bg-secondary/75");
  });
});
