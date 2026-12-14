import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import type { ComposerAttachmentItem } from "./attachments";
import { ComposerAttachmentStrip } from "./composer-attachments";
import { ComposerCard } from "./composer-card";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

describe("ComposerAttachmentStrip", () => {
  test("renders optimistic processing image thumbnail with previewUrl and progress bar", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "img-1",
        kind: "image",
        name: "retina-shot.png",
        mimeType: "image/png",
        size: 4_500_000,
        previewUrl: "blob:optimistic-1",
        status: "processing",
        progress: 0.45,
        stage: "resizing",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-image-thumb"');
    expect(html).toContain('data-status="processing"');
    expect(html).toContain('src="blob:optimistic-1"');
    expect(html).toContain('data-slot="composer-attachment-progress"');
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="45"');
    expect(html).toContain('aria-label="Remove retina-shot.png"');
  });

  test("renders optimistic processing file chip with DotGridLoader and progress bar", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "file-1",
        kind: "file",
        name: "report.pdf",
        mimeType: "application/pdf",
        size: 2_097_152,
        status: "processing",
        progress: 0.6,
        stage: "reading",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-slot="composer-file-chip"');
    expect(html).toContain('data-status="processing"');
    expect(html).toContain("report.pdf");
    expect(html).toContain("2.0 MB");
    expect(html).toContain('role="progressbar"');
    expect(html).toContain('aria-valuenow="60"');
    expect(html).toContain('aria-label="Preparing report.pdf"');
  });

  test("renders concise error state with retry and remove controls for image and file tiles", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "err-img",
        kind: "image",
        name: "broken.png",
        mimeType: "image/png",
        previewUrl: "blob:broken",
        status: "error",
        progress: 0,
        error: 'Couldn\'t read "broken.png".',
      },
      {
        id: "err-file",
        kind: "file",
        name: "corrupt.bin",
        mimeType: "application/octet-stream",
        status: "error",
        progress: 0,
        error: 'Couldn\'t read "corrupt.bin".',
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
      />,
    );
    expect(html).toContain('data-status="error"');
    expect(html).toContain('data-slot="composer-attachment-retry"');
    expect(html).toContain('aria-label="Retry broken.png"');
    expect(html).toContain('aria-label="Remove broken.png"');
    expect(html).toContain('aria-label="Retry corrupt.bin"');
    expect(html).toContain('aria-label="Remove corrupt.bin"');
    expect(html).toContain("Failed");
  });

  test("supports side-chat slotPrefix with identical optimistic progress & retry UI", () => {
    const items: ComposerAttachmentItem[] = [
      {
        id: "side-1",
        kind: "image",
        name: "btw.png",
        mimeType: "image/png",
        previewUrl: "blob:side-1",
        status: "processing",
        progress: 0.72,
        stage: "encoding",
      },
    ];
    const html = renderToStaticMarkup(
      <ComposerAttachmentStrip
        items={items}
        onRemove={() => undefined}
        onRetry={() => undefined}
        onPreview={() => undefined}
        slotPrefix="side-chat"
      />,
    );
    expect(html).toContain('data-slot="side-chat-attachments"');
    expect(html).toContain('data-slot="side-chat-image-thumb"');
    expect(html).toContain('data-slot="side-chat-attachment-progress"');
    expect(html).toContain('aria-valuenow="72"');
  });
});

describe("ComposerCard flat border styling", () => {
  test("renders flat hairline border without heavy drop shadow classes", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <WebNavigationProvider>
          <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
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
                attachments={[]}
                onAddAttachment={() => undefined}
                onRemoveAttachment={() => undefined}
              />
            </TooltipProvider>
          </CoreProvider>
        </WebNavigationProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('data-slot="composer-card"');
    expect(html).toContain("border-[0.5px]");
    expect(html).toContain("border-border-2");
    expect(html).toContain("focus-within:border-border-3");
    expect(html).toContain("shadow-none");
    expect(html).not.toContain("--sh-composer");
    expect(html).not.toContain("0_2px_10px");
  });
});
