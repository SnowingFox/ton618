/** A captain's message with a quote, a Drive file and a person in it. The test refuses their source later. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, useDriveSummary, useThread, type TurnAttachment } from "@ton618/core";
import { NavigationProvider, type NavigationAdapter } from "../../navigation";
import { ThreadEntityResolverProvider } from "../../entities";
import { CaptainMessageBubble } from "../captain-message-bubble";

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const nav: NavigationAdapter = { pathname: "/", searchParams: new URLSearchParams(), hash: "", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined };
const attachments: TurnAttachment[] = [
  { id: "quote:t-1", kind: "quote", name: "Quoted message", ref: "cap:t-1" },
  { id: "drive:drv-1:1", kind: "drive", name: "Drive file", ref: "cap:drv-1:1" },
  { id: "person:u-2", kind: "person", name: "Ada Lovelace", ref: "ada@example.com", token: "person:ada" },
];
const message = { kind: "thread" as const, body: "请 @person:ada，看一下", items: [], threadId: "lead", title: "Lead", isBot: true, relation: "captain" };

const Pane = () => <p>{useThread("cap").isError ? "source unavailable" : "pane"}</p>;
const Drive = () => <p>{useDriveSummary("cap").isError ? "drive unavailable" : "drive"}</p>;

function App(): React.JSX.Element {
  const [open, setOpen] = React.useState("");
  return (
    <>
      <CaptainMessageBubble message={message} attachments={attachments} />
      <button type="button" onClick={() => setOpen("thread")}>open thread</button>
      <button type="button" onClick={() => setOpen("drive")}>open drive</button>
      {open === "thread" && <Pane />}
      {open === "drive" && <Drive />}
    </>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={nav}>
      <ThreadEntityResolverProvider><App /></ThreadEntityResolverProvider>
    </NavigationProvider>
  </CoreProvider>,
);
