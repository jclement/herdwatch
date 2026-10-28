# herdwatch-gui: design note

A desktop window that shows what the terminal dashboard shows, with themes. It is a
separate program in this repository; the terminal binary is unchanged.

## Shape

```
cmd/herdwatch-gui/            its own Go module (replace → ../..), so the TUI's go.mod,
│                             its CGO-free release build and its tests are untouched
├── main.go                   flags (the TUI's, plus --serve), then one of two shells:
│                               default   a Wails v3 native window (webkit2gtk-4.1)
│                               --serve   the same page on 127.0.0.1 for a browser
└── server/                   pure Go, no cgo: testable anywhere
    ├── server.go             one loop calls internal/watch every interval; HTTP handler
    │                         serves the page, /api/state (long-poll) and /api/prefs
    ├── view.go               watch.State → a JSON view with the TUI's arithmetic
    └── web/                  plain HTML, CSS and JS, embedded; no npm, no build step
```

- **Read-only, by construction.** The GUI calls `watch.NewCollector` with the same
  `herdr.Client` as the TUI, so it runs the same three herdr commands and nothing else.
  The page has no action that reaches herdr; the only thing it can write is its own
  theme preference (`$XDG_CONFIG_HOME/herdwatch/gui.json`).
- **One collector, any number of viewers.** The loop collects on the interval and
  publishes; viewers long-poll for the next frame, so a second window or browser tab
  costs no extra herdr calls.
- **No listener in the native window.** Wails serves the handler in-process. `--serve`
  binds 127.0.0.1 only and rejects other Host headers (DNS rebinding).

## Why Wails v3 and a web front end

LCARS is rounded elbows, solid colour blocks and a condensed typeface: CSS and SVG do
that directly; Fyne and Gio would need custom widgets for every shape. Wails v3 is a plain
Go library (no CLI, no generated bindings), and the page only uses `fetch`, so the same
files work in the window and in a browser. Its default Linux backend is GTK4 with
webkitgtk-6.0; the `gtk3` build tag uses webkit2gtk-4.1, which Arch already has.

## Look

- Same sections, same order: header (counts, CPU and memory bars split into agents,
  services and other, with history and swap), AGENTS grouped as needs you / working /
  idle, then SERVICES and TOP PROCESSES side by side (stacked when narrow).
- One screen, no page scroll (when the window is at least 561×480):
  - There is no separate NEEDS YOU list, which repeated every agent in it. Each agent in
    the needs-you group says why on its row, in its state's colour, with the TUI's
    wording (`watch.Attention` run on that row). Three or more agents that are simply
    done fold into a line of chips, as the TUI's strip folds them. What is left of the
    strip, runaway processes, shows above the agents only when there is one.
  - Idle agents are a line of chips by default; hovering or focusing one shows a card
    with everything its row would. `i` cycles chips, rows, hidden.
  - Density (`d`): roomy, compact (one line, except why an agent needs you), dense
    (smaller, no second lines). Auto, the default, takes the roomiest that fits without
    the list scrolling, re-chosen every frame and on resize, before the browser paints.
  - The agents list takes the height that is left and scrolls only if even dense rows
    do not fit; services and processes are capped and scroll on their own.
- Rows are keyed by pane, updated in place, and bars animate between frames, so nothing
  flashes. The 6s group settling from the collector applies unchanged.
- Columns drop as the window narrows (doing, then repo, then workspace); below ~700px
  each agent becomes a two-line card.
- Themes are CSS variables, switched at runtime (`t`, or the picker) and remembered:
  - **LCARS**: black, orange/peach/lavender/blue blocks, elbowed frame, Antonio (OFL).
  - **Dusk**: calm dark slate, one accent.
  - **Paper**: light.
  - **Phosphor**: green CRT, glow and faint scanlines.
- `--demo` uses the TUI's demo frames, for screenshots.
