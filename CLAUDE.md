# captchasolver

Go CLI: Claude solves the CAPTCHA on an open tab of a Chrome started with
`--remote-debugging-port` (findjobs' hidden CDP Chrome, port 9333), by looking at pictures
of it and using the mouse and keyboard. Runs Claude through `claude-agent-sdk-go` on the
signed-in subscription (no API key; `ANTHROPIC_API_KEY` is unset for the run).
Public (MIT, github.com/orshih6/captchasolver). Built for the owner's own form filling (findjobs).

## Commands

```bash
make build && make vet && make test
bin/captchasolver --tab <url part> --detect --shots /tmp/x   # what it sees, no Claude
bin/captchasolver --tab <url part> [--success 'thank|submitted'] [--shots dir]
```

TESTS.md is the live test table against public demo pages; update it when a kind is re-tested.

## Invariants

- Never create or close tabs (closing the CDP Chrome's last tab quits it). Attach to one
  existing tab over its own websocket; detach on exit.
- Claude gets **no built-in tools** (`Tools: []`), only the in-process `captcha` MCP tools,
  `dontAsk` mode, no settings sources, no saved session.
- Claude sees only pictures of the CAPTCHA region, and clicks/drags are refused outside it
  (`Shot.ToPage`). Never widen that to the whole page: the form's own controls are the fill
  script's job, not Claude's. A text-image region is the picture, its captcha-named box and
  its answer field (one inside that box, or a field named captcha near the picture), at most
  650x300 CSS px; every other control in it (links, buttons, other fields, checkboxes,
  `[role=button]`, labels of other fields) is refused (`Region.Avoid`). Only the CAPTCHA's own
  refresh / new-picture control stays clickable (audio links do not).
- Keys never submit: the `key` tool has no Enter, `type` refuses control characters (`\r`,
  `\n`), and both are refused while the keyboard focus is on a part of the page that is not
  the CAPTCHA (`State.KeysAllowed`: the answer field, a CAPTCHA iframe/widget or nothing).
- A fake-CAPTCHA lure (ClickFix: "press Win+R", "paste in a terminal") is checked before any
  solved/passed test, after every action and in the final check: a lure ends `UNSAFE`, even
  when the page also shows a token or a passed state.
- "Solved" is decided by the page (a response token longer than 20 chars, the widget's own
  passed state for kinds with no form field: GeeTest v4, Shumei, Yidun, Cap; or the challenge
  gone after an action), never by Claude's answer. Text-image CAPTCHAs can only be `TYPED`;
  the form's submit tells whether they were right.
- Screenshot coordinates come from the real PNG size (devicePixelRatio is 2 on the Mac).
- Exit codes: 0 SOLVED/TYPED, 1 FAILED, 2 NONE, 3 ERROR/UNSAFE; one status line on stdout.
- Tests that need a browser start their own headless Chrome (`internal/chrometest`), never
  the CDP Chrome; they skip when none is installed, with `-short`, or when it is slow to start.
