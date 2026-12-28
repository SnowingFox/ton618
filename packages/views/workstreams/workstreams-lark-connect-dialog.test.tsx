import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, type PlatformAdapter } from "@ton618/core";
import { LarkConnectDialog } from "../settings/connectors/lark-connect-dialog";
import { WorkstreamsLarkConnectDialog } from "./workstreams-lark-connect-dialog";

type AnyElement = React.ReactElement<{
  className?: string;
  children?: React.ReactNode;
  "data-slot"?: string;
}>;

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};

/**
 * Base UI Dialog.Portal defers DOM mounting on the server, so we extract the DialogContent
 * subtree by rendering a tiny wrapper component that invokes DialogContent's children directly
 * (using the real React component functions, zero mocks).
 */
function renderInnerFormMarkup(dialogEl: React.ReactElement): {
  dialogClassName: string;
  headerClassName: string;
  bodyHtml: string;
} {
  // Dialog -> DialogContent -> [DialogHeader, ManualForm]
  const dialogProps = (dialogEl as AnyElement).props;
  const contentEl = React.Children.only(dialogProps.children) as AnyElement;
  const [headerEl, formEl] = React.Children.toArray(contentEl.props.children) as [
    AnyElement,
    AnyElement,
  ];
  const bodyHtml = renderToStaticMarkup(
    <CoreProvider platform={STUB_PLATFORM}>{formEl}</CoreProvider>,
  );
  return {
    dialogClassName: contentEl.props.className ?? "",
    headerClassName: headerEl.props.className ?? "",
    bodyHtml,
  };
}

describe("Feishu / Lark manual connect dialog scroll layout (TON-247)", () => {
  test("WorkstreamsLarkConnectDialog manual step pins header & footer and scrolls only dialog-body without horizontal overflow", () => {
    // Capture the element returned by the manual branch via a minimal wrapper so hooks run cleanly.
    let captured: React.ReactElement | null = null;
    function Probe(): React.JSX.Element {
      captured = WorkstreamsLarkConnectDialog({ onClose: () => {}, startManual: true });
      return <div />;
    }
    renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM}>
        <Probe />
      </CoreProvider>,
    );
    expect(captured).not.toBeNull();

    const { dialogClassName, headerClassName, bodyHtml } = renderInnerFormMarkup(captured!);
    const dialogClasses = dialogClassName.split(/\s+/);
    expect(dialogClasses).toContain("flex");
    expect(dialogClasses).toContain("flex-col");
    expect(dialogClasses).toContain("overflow-hidden");
    expect(dialogClasses).toContain("p-0");
    expect(headerClassName.split(/\s+/)).toContain("shrink-0");

    // Dedicated inner scroll container (never horizontal, contained overscroll)
    expect(bodyHtml).toContain('data-slot="dialog-body"');
    expect(bodyHtml).toContain("overflow-x-hidden");
    expect(bodyHtml).toContain("overflow-y-auto");
    expect(bodyHtml).toContain("overscroll-contain");
    // Unbreakable scope strings wrap cleanly even on narrow viewports
    expect(bodyHtml).toContain("[overflow-wrap:anywhere]");
    // Pinned footer with zero negative-margin bleed
    expect(bodyHtml).toContain('data-slot="dialog-footer"');
    expect(bodyHtml).toContain("m-0");
    expect(bodyHtml).toContain("shrink-0");
    expect(bodyHtml).not.toContain("-mx-4");
    expect(bodyHtml).not.toContain("-mb-4");
  });

  test("LarkConnectDialog manual step uses the same pinned-header, inner-body scroll, and zero-bleed footer layout", () => {
    let captured: React.ReactElement | null = null;
    function Probe(): React.JSX.Element {
      captured = LarkConnectDialog({ botId: "agent-1", onClose: () => {}, startManual: true });
      return <div />;
    }
    renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM}>
        <Probe />
      </CoreProvider>,
    );
    expect(captured).not.toBeNull();

    const { dialogClassName, headerClassName, bodyHtml } = renderInnerFormMarkup(captured!);
    const dialogClasses = dialogClassName.split(/\s+/);
    expect(dialogClasses).toContain("flex");
    expect(dialogClasses).toContain("flex-col");
    expect(dialogClasses).toContain("overflow-hidden");
    expect(dialogClasses).toContain("p-0");
    expect(headerClassName.split(/\s+/)).toContain("shrink-0");

    expect(bodyHtml).toContain('data-slot="dialog-body"');
    expect(bodyHtml).toContain("overflow-x-hidden");
    expect(bodyHtml).toContain("overflow-y-auto");
    expect(bodyHtml).toContain("overscroll-contain");
    expect(bodyHtml).toContain("[overflow-wrap:anywhere]");
    expect(bodyHtml).toContain("m-0");
    expect(bodyHtml).not.toContain("-mx-4");
    expect(bodyHtml).not.toContain("-mb-4");
  });
});
