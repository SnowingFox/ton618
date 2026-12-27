import * as React from "react";
import type { SendMessageOptions } from "./use-thread-send";

/** Sends a message that a button wrote, as the viewer. When it can't be sent, it doesn't go into their draft. */
export type ButtonSend = (text: string, options?: Pick<SendMessageOptions, "planMode" | "intent">) => void;

/** The thread that a transcript shows sends through its own composer's way. Without one there is no such button. */
export const ButtonSendContext = React.createContext<ButtonSend | null>(null);

export function useButtonSend(sendMessage: (text: string, options: SendMessageOptions) => void): ButtonSend {
  return React.useCallback((text, options) => sendMessage(text, { ...options, fromComposer: false, fromButton: true }), [sendMessage]);
}
