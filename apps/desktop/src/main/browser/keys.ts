/**
 * Key chord parsing for `galaxia browser press <key>`: turns `Enter`, `Tab`, `ArrowDown`,
 * `Control+a`, `Meta+Shift+K`, `Escape`, `a` or `!` into CDP `Input.dispatchKeyEvent`
 * parameters (US layout). Pure, so it is unit-tested without Electron.
 */

export const MODIFIER_BITS = {
  alt: 1,
  ctrl: 2,
  meta: 4,
  shift: 8,
} as const;

const MODIFIER_ALIASES: Record<string, keyof typeof MODIFIER_BITS> = {
  alt: "alt",
  option: "alt",
  opt: "alt",
  ctrl: "ctrl",
  control: "ctrl",
  meta: "meta",
  cmd: "meta",
  command: "meta",
  super: "meta",
  win: "meta",
  shift: "shift",
};

const MODIFIER_KEYS: Record<keyof typeof MODIFIER_BITS, KeySpec> = {
  alt: { key: "Alt", code: "AltLeft", keyCode: 18 },
  ctrl: { key: "Control", code: "ControlLeft", keyCode: 17 },
  meta: { key: "Meta", code: "MetaLeft", keyCode: 91 },
  shift: { key: "Shift", code: "ShiftLeft", keyCode: 16 },
};

export type KeySpec = {
  key: string;
  code: string;
  keyCode: number;
  /** Text the key types (Enter -> "\r", printable keys -> the character). */
  text?: string;
};

/** name (lowercase) -> key. */
const NAMED_KEYS: Record<string, KeySpec> = {
  enter: { key: "Enter", code: "Enter", keyCode: 13, text: "\r" },
  return: { key: "Enter", code: "Enter", keyCode: 13, text: "\r" },
  tab: { key: "Tab", code: "Tab", keyCode: 9 },
  backspace: { key: "Backspace", code: "Backspace", keyCode: 8 },
  delete: { key: "Delete", code: "Delete", keyCode: 46 },
  del: { key: "Delete", code: "Delete", keyCode: 46 },
  escape: { key: "Escape", code: "Escape", keyCode: 27 },
  esc: { key: "Escape", code: "Escape", keyCode: 27 },
  space: { key: " ", code: "Space", keyCode: 32, text: " " },
  arrowup: { key: "ArrowUp", code: "ArrowUp", keyCode: 38 },
  up: { key: "ArrowUp", code: "ArrowUp", keyCode: 38 },
  arrowdown: { key: "ArrowDown", code: "ArrowDown", keyCode: 40 },
  down: { key: "ArrowDown", code: "ArrowDown", keyCode: 40 },
  arrowleft: { key: "ArrowLeft", code: "ArrowLeft", keyCode: 37 },
  left: { key: "ArrowLeft", code: "ArrowLeft", keyCode: 37 },
  arrowright: { key: "ArrowRight", code: "ArrowRight", keyCode: 39 },
  right: { key: "ArrowRight", code: "ArrowRight", keyCode: 39 },
  home: { key: "Home", code: "Home", keyCode: 36 },
  end: { key: "End", code: "End", keyCode: 35 },
  pageup: { key: "PageUp", code: "PageUp", keyCode: 33 },
  pagedown: { key: "PageDown", code: "PageDown", keyCode: 34 },
  insert: { key: "Insert", code: "Insert", keyCode: 45 },
  contextmenu: { key: "ContextMenu", code: "ContextMenu", keyCode: 93 },
};

for (let n = 1; n <= 12; n += 1) {
  NAMED_KEYS[`f${n}`] = { key: `F${n}`, code: `F${n}`, keyCode: 111 + n };
}

/** Unshifted punctuation -> [keyCode, code]. */
const PUNCTUATION: Record<string, [number, string]> = {
  ";": [186, "Semicolon"],
  "=": [187, "Equal"],
  ",": [188, "Comma"],
  "-": [189, "Minus"],
  ".": [190, "Period"],
  "/": [191, "Slash"],
  "`": [192, "Backquote"],
  "[": [219, "BracketLeft"],
  "\\": [220, "Backslash"],
  "]": [221, "BracketRight"],
  "'": [222, "Quote"],
};

/** Shifted character -> its unshifted key on a US layout. */
const SHIFTED: Record<string, string> = {
  "~": "`",
  "!": "1",
  "@": "2",
  "#": "3",
  $: "4",
  "%": "5",
  "^": "6",
  "&": "7",
  "*": "8",
  "(": "9",
  ")": "0",
  _: "-",
  "+": "=",
  "{": "[",
  "}": "]",
  "|": "\\",
  ":": ";",
  '"': "'",
  "<": ",",
  ">": ".",
  "?": "/",
};

/** Key spec for one printable character, plus whether Shift is needed to type it. */
export function keyForChar(ch: string): { spec: KeySpec; shift: boolean } | undefined {
  if (ch.length !== 1) return undefined;
  if (ch >= "a" && ch <= "z") {
    return { spec: { key: ch, code: `Key${ch.toUpperCase()}`, keyCode: ch.charCodeAt(0) - 32, text: ch }, shift: false };
  }
  if (ch >= "A" && ch <= "Z") {
    return { spec: { key: ch, code: `Key${ch}`, keyCode: ch.charCodeAt(0), text: ch }, shift: true };
  }
  if (ch >= "0" && ch <= "9") {
    return { spec: { key: ch, code: `Digit${ch}`, keyCode: ch.charCodeAt(0), text: ch }, shift: false };
  }
  if (ch === " ") return { spec: NAMED_KEYS.space!, shift: false };
  const punct = PUNCTUATION[ch];
  if (punct) return { spec: { key: ch, code: punct[1], keyCode: punct[0], text: ch }, shift: false };
  const base = SHIFTED[ch];
  if (base) {
    const inner = keyForChar(base);
    if (inner) return { spec: { ...inner.spec, key: ch, text: ch }, shift: true };
  }
  return undefined;
}

export type ParsedChord = {
  /** Modifier names in press order. */
  modifiers: (keyof typeof MODIFIER_BITS)[];
  /** CDP modifiers bitmask. */
  modifierBits: number;
  spec: KeySpec;
};

/**
 * Parse `Control+Shift+K`, `Meta+a`, `Enter`, `a`, `+` or `Shift++` into a chord.
 * Throws with a readable message for unknown keys.
 */
export function parseKeyChord(input: string): ParsedChord {
  const raw = input.trim();
  if (!raw) throw new Error("press: key is required (e.g. Enter, Tab, Control+a)");

  // Split on "+" but keep a literal "+" key (`+`, `Shift++`).
  let parts: string[];
  if (raw === "+") parts = ["+"];
  else if (raw.endsWith("++")) parts = [...raw.slice(0, -2).split("+"), "+"];
  else parts = raw.split("+");
  parts = parts.map((p) => p.trim()).filter((p) => p.length > 0);
  if (parts.length === 0) throw new Error(`press: cannot parse key "${input}"`);

  const keyName = parts[parts.length - 1]!;
  const modifiers: (keyof typeof MODIFIER_BITS)[] = [];
  for (const mod of parts.slice(0, -1)) {
    const norm = MODIFIER_ALIASES[mod.toLowerCase()];
    if (!norm) throw new Error(`press: unknown modifier "${mod}" (use Control, Shift, Alt, Meta)`);
    if (!modifiers.includes(norm)) modifiers.push(norm);
  }

  let spec: KeySpec | undefined = NAMED_KEYS[keyName.toLowerCase()];
  if (!spec && keyName.length > 1) {
    const modOnly = MODIFIER_ALIASES[keyName.toLowerCase()];
    if (modOnly) spec = MODIFIER_KEYS[modOnly];
  }
  if (!spec) {
    const ch = keyForChar(keyName);
    if (ch) {
      spec = ch.spec;
      if (ch.shift && !modifiers.includes("shift")) modifiers.push("shift");
    }
  }
  if (!spec) {
    throw new Error(
      `press: unknown key "${keyName}" (try Enter, Tab, Escape, Backspace, ArrowDown, PageDown, F5, a single character, or a chord like Control+a)`,
    );
  }

  const modifierBits = modifiers.reduce((bits, m) => bits | MODIFIER_BITS[m], 0);
  // With Control/Alt/Meta held, a key performs a shortcut rather than typing its character.
  const typesText = (modifierBits & (MODIFIER_BITS.ctrl | MODIFIER_BITS.alt | MODIFIER_BITS.meta)) === 0;
  return {
    modifiers,
    modifierBits,
    spec: typesText ? spec : { ...spec, text: undefined },
  };
}

export type KeyEventParams = {
  type: "keyDown" | "keyUp" | "rawKeyDown";
  key: string;
  code: string;
  windowsVirtualKeyCode: number;
  nativeVirtualKeyCode: number;
  modifiers: number;
  text?: string;
  unmodifiedText?: string;
  /** Editing commands for macOS shortcuts (`selectAll`, ...). */
  commands?: string[];
};

/** Editing commands Chromium needs on macOS for common Meta/Control shortcuts. */
const MAC_COMMANDS: Record<string, string> = {
  a: "selectAll",
  c: "copy",
  x: "cut",
  v: "paste",
  z: "undo",
};

/**
 * The full keyDown/keyUp sequence for a chord: modifiers down, key down/up, modifiers up.
 * `platform` decides whether Meta+A carries the macOS `selectAll` command.
 */
export function keyEventsForChord(chord: ParsedChord, platform: string = process.platform): KeyEventParams[] {
  const events: KeyEventParams[] = [];
  let bits = 0;
  for (const mod of chord.modifiers) {
    bits |= MODIFIER_BITS[mod];
    const m = MODIFIER_KEYS[mod];
    events.push({ type: "rawKeyDown", key: m.key, code: m.code, windowsVirtualKeyCode: m.keyCode, nativeVirtualKeyCode: m.keyCode, modifiers: bits });
  }

  const { spec } = chord;
  const down: KeyEventParams = {
    type: spec.text ? "keyDown" : "rawKeyDown",
    key: spec.key,
    code: spec.code,
    windowsVirtualKeyCode: spec.keyCode,
    nativeVirtualKeyCode: spec.keyCode,
    modifiers: chord.modifierBits,
  };
  if (spec.text) {
    down.text = spec.text;
    down.unmodifiedText = spec.text;
  }
  const shortcutMod = platform === "darwin" ? MODIFIER_BITS.meta : MODIFIER_BITS.ctrl;
  const command = MAC_COMMANDS[spec.key.toLowerCase()];
  if (platform === "darwin" && command && chord.modifierBits === shortcutMod) {
    down.commands = [command];
  }
  events.push(down);
  events.push({
    type: "keyUp",
    key: spec.key,
    code: spec.code,
    windowsVirtualKeyCode: spec.keyCode,
    nativeVirtualKeyCode: spec.keyCode,
    modifiers: chord.modifierBits,
  });

  for (const mod of [...chord.modifiers].reverse()) {
    bits &= ~MODIFIER_BITS[mod];
    const m = MODIFIER_KEYS[mod];
    events.push({ type: "keyUp", key: m.key, code: m.code, windowsVirtualKeyCode: m.keyCode, nativeVirtualKeyCode: m.keyCode, modifiers: bits });
  }
  return events;
}
