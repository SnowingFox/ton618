import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import {
  ClipboardPastePreviewPanel,
  ClipboardPasteStrip,
} from "./clipboard-paste-chip";
import {
  CLIPBOARD_PREVIEW_CHAR_LIMIT,
  createClipboardPaste,
} from "./clipboard-pastes";
import { ComposerCard } from "./composer-card";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

describe("ClipboardPasteStrip & ClipboardPasteChip", () => {
  test("renders nothing when there are no clipboard pastes", () => {
    const html = renderToStaticMarkup(<ClipboardPasteStrip pastes={[]} />);
    expect(html).toBe("");
  });

  test("renders compact Clipboard (1 line) and Clipboard (48 lines) chips in order with remove controls", () => {
    const oneLine = createClipboardPaste('{"payload":"' + "a".repeat(18_400) + '"}');
    const multiLine = createClipboardPaste(
      Array.from({ length: 48 }, (_, i) => `at worker.ts:${i + 10}`).join("\n"),
    );

    const html = renderToStaticMarkup(
      <ClipboardPasteStrip
        pastes={[oneLine, multiLine]}
        onExpand={() => undefined}
        onRemove={() => undefined}
      />,
    );

    expect(html).toContain('data-slot="composer-clipboard-pastes"');
    expect(html).toContain('data-slot="composer-clipboard-chip"');
    expect(html).toContain("Clipboard (1 line)");
    expect(html).toContain("Clipboard (48 lines)");
    expect(html.indexOf("Clipboard (1 line)")).toBeLessThan(
      html.indexOf("Clipboard (48 lines)"),
    );
    expect(html).toContain("text-token-clipboard");
    expect(html).toContain('aria-label="Remove Clipboard (1 line)"');
    expect(html).toContain('aria-label="Remove Clipboard (48 lines)"');
    expect(html).toContain("Click to preview");
  });

  test("preview panel renders scrollable monospace text, line/size count, Expand into input and Remove", () => {
    const snippet = Array.from({ length: 8 }, (_, i) => `const line${i + 1} = ${i + 1};`).join("\n");
    const paste = createClipboardPaste(snippet);

    const html = renderToStaticMarkup(
      <ClipboardPastePreviewPanel
        paste={paste}
        onExpand={() => undefined}
        onRemove={() => undefined}
      />,
    );

    expect(html).toContain('data-slot="composer-clipboard-meta"');
    expect(html).toContain("8 lines");
    expect(html).toContain('data-slot="composer-clipboard-preview"');
    expect(html).toContain("font-mono");
    expect(html).toContain("const line1 = 1;");
    expect(html).toContain("const line8 = 8;");
    expect(html).toContain('data-slot="composer-clipboard-expand"');
    expect(html).toContain("Expand into input");
    expect(html).toContain('data-slot="composer-clipboard-popover-remove"');
    expect(html).toContain("Remove");
    expect(html).not.toContain('data-slot="composer-clipboard-preview-truncated"');
  });

  test("preview panel shows quiet truncation note for huge pastes while preserving full paste text", () => {
    const huge = createClipboardPaste("x".repeat(CLIPBOARD_PREVIEW_CHAR_LIMIT + 2500));
    const html = renderToStaticMarkup(
      <ClipboardPastePreviewPanel
        paste={huge}
        onExpand={() => undefined}
        onRemove={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-clipboard-preview-truncated"');
    expect(html).toContain("full text will be sent");
    expect(huge.text.length).toBe(CLIPBOARD_PREVIEW_CHAR_LIMIT + 2500);
  });
});

describe("ComposerCard with clipboard pastes", () => {
  const renderCard = (extra?: Partial<React.ComponentProps<typeof ComposerCard>>) =>
    renderToStaticMarkup(
      <MemoryRouter>
        <CoreProvider platform={STUB_PLATFORM}>
          <WebNavigationProvider>
            <TooltipProvider>
              <ComposerCard
                value=""
                onChange={() => undefined}
                onSubmit={() => undefined}
                harness="claude-code"
                onHarnessChange={() => undefined}
                modelKey="claude-sonnet-4-5"
                routeId="default"
                onSelectModel={() => undefined}
                effort="high"
                onEffortChange={() => undefined}
                fastMode={false}
                onFastModeChange={() => undefined}
                planMode={false}
                onPlanModeChange={() => undefined}
                {...extra}
              />
            </TooltipProvider>
          </WebNavigationProvider>
        </CoreProvider>
      </MemoryRouter>,
    );

  test("renders clipboard chips and enables Send even when the textarea is empty", () => {
    const paste = createClipboardPaste("1\n2\n3\n4\n5\n6");
    const html = renderCard({
      clipboardPastes: [paste],
      onAddClipboardPaste: () => undefined,
      onRemoveClipboardPaste: () => undefined,
    });
    expect(html).toContain("Clipboard (6 lines)");
    expect(html).toContain('data-slot="composer-send-button"');
    // Send button is active (not disabled).
    expect(html).not.toMatch(/<button[^>]*data-slot="composer-send-button"[^>]*disabled/);
  });

  test("hides remove controls when controlled clipboardPastes has no onRemoveClipboardPaste callback", () => {
    const paste = createClipboardPaste("1\n2\n3\n4\n5");
    const html = renderCard({
      clipboardPastes: [paste],
      onAddClipboardPaste: () => undefined,
    });
    expect(html).toContain("Clipboard (5 lines)");
    expect(html).not.toContain('data-slot="composer-clipboard-remove"');
  });

  test("switches streaming primary control from Stop to Send + running loader when clipboard chips exist", () => {
    const paste = createClipboardPaste("a".repeat(600));
    const html = renderCard({
      isStreaming: true,
      clipboardPastes: [paste],
      onAddClipboardPaste: () => undefined,
      onRemoveClipboardPaste: () => undefined,
    });
    expect(html).toContain("Clipboard (1 line)");
    expect(html).toContain('data-slot="composer-send-button"');
    expect(html).toContain('data-slot="composer-running-indicator"');
    expect(html).not.toContain('data-slot="composer-stop-button"');
  });
});
