import type { HelpCommand } from './types';

export const BROWSER_GROUP_COMMAND: HelpCommand = {
  name: 'browser',
  description:
    'Drive the browser built into the galaxia desktop app (works from any execution target that reaches the server)',
  usageText: 'galaxia browser <command> [...args] [--tab <id>] [--json]',
  subcommands: [
    ['browser tabs [--all]', "This thread's tabs (--all: every tab, with its thread)"],
    ['browser open <url>', 'Open a new tab for this thread and wait for it to load'],
    ['browser goto <url>', 'Navigate the tab and wait for the load'],
    ['browser back', 'Go back in the tab history'],
    ['browser forward', 'Go forward in the tab history'],
    ['browser reload', 'Reload the page'],
    ['browser snapshot', 'Accessibility tree of the page; interactive elements get refs e1, e2, ...'],
    ['browser click <ref> [--double]', 'Click an element from the last snapshot'],
    ['browser fill <ref> <text>', 'Replace a field\'s value (or pick a <select> option by label)'],
    ['browser type <text>', 'Type into the focused element'],
    ['browser press <key>', 'Press a key or chord: Enter, Tab, Escape, ArrowDown, Control+a, Meta+Shift+K'],
    ['browser scroll <up|down> [px]', 'Scroll the page (default: most of a screen)'],
    ['browser read [--max-chars n]', 'Title, URL and readable text of the page'],
    ['browser eval <js>', 'Evaluate JavaScript in the page and print the result'],
    ['browser wait [--selector css|--text t|--url part|--ms n]', 'Wait for the load, an element, text, or URL (--timeout <sec>)'],
    ['browser console [--level error] [--limit n]', 'Recent console messages of the tab'],
    ['browser screenshot [path] [--full]', 'Save a PNG locally and print its path (default: OS temp dir)'],
    ['browser close [tabId]', 'Close the tab'],
  ],
  optionGroups: [
    {
      title: 'Tab selection (default: newest tab of $GALAXIA_THREAD_ID)',
      options: [
        ['--tab <id>', 'Tab ID or unique prefix (`galaxia browser tabs` lists them)'],
        ['--thread <id|me>', 'Use another thread\'s newest tab / open tabs for it'],
        ['--json', 'Print the raw API result (screenshot: metadata + path)'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Inside an agent thread',
      examples: [
        ['galaxia browser open http://localhost:3000', 'Open your dev server in a tab of this thread (the user sees it live).'],
        ['galaxia browser snapshot', 'Read the page structure; note the [ref=eN] of the element you need.'],
        ['galaxia browser fill e3 "ada@example.com" && galaxia browser press Enter', 'Fill a field and submit.'],
        ['galaxia browser click e7 && galaxia browser wait --text "Saved"', 'Click and wait for the result.'],
        ['galaxia browser screenshot /tmp/after.png', 'Then embed it in your reply with ![after](/tmp/after.png).'],
      ],
    },
  ],
  options: [],
  notes: [
    'Alias: "br". The browser runs in the galaxia desktop app: without one connected, commands fail with browser_host_unavailable.',
    'Refs reset on every snapshot and navigation; take a new snapshot after the page changes.',
    'Tabs persist cookies/logins across restarts (session partition persist:ton618-browser).',
  ],
};

export const BROWSER_COMMANDS: HelpCommand[] = [
  { name: 'browser tabs', description: 'List browser tabs (this thread, or --all)', options: [] },
  { name: 'browser open', description: 'Open a URL in a new desktop browser tab', options: [] },
  { name: 'browser snapshot', description: 'Accessibility snapshot with element refs', options: [] },
  { name: 'browser click', description: 'Click / fill / type / press on the page', options: [] },
  { name: 'browser read', description: 'Readable page text (or eval JavaScript)', options: [] },
  { name: 'browser screenshot', description: 'Save a PNG of the tab', options: [] },
];
