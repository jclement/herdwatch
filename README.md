# herdwatch

A terminal dashboard to leave open while agentic coding sessions run in
[herdr](https://herdr.dev). One screen shows every agent (Claude Code, Codex
and anything else herdr detects), what each one is doing, who is stuck, and
what the machine is spending on them.

![herdwatch demo at 120x40](docs/demo-120x40.png)

herdwatch is **read-only**. It never sends keys or prompts to a pane, and never
starts, stops or closes anything. The only herdr commands it runs are
`herdr api snapshot`, `herdr pane process-info` and `herdr pane read`.

## What it shows

- **Header:** agent counts by state, then two btop-style bars:
  - `CPU`: machine CPU split into agents `█`, services `▓` and everything else `▒`,
    with a sparkline of the last few minutes and the load average.
  - `MEM`: memory in use split the same way, with the size of each part, and swap.
  In colour the parts are coloured solid blocks; in plain text (`--once`) the shading
  tells them apart. Resident sizes count shared pages more than once, so the parts are
  scaled down when they add up to more than is in use.
- **NEEDS YOU:** what is waiting on you, most urgent first:
  - `BLOCKED`: herdr sees an approval or question dialog. The question is read from the pane.
  - `RUNAWAY`: a process tree over `--hot-cpu` for longer than `--hot-for`, or over `--hot-mem`.
  - `STALLED`: herdr says the agent is working, but nothing has changed for `--stall`.
  - `ASKS`: the agent finished and its last message asks you something ("Want me to open the PR?").
  - `DONE`: finished, and not yet looked at in herdr. Three or more share one line.
- **AGENTS:** one row per agent pane, in three groups: **needs you** (blocked, stalled,
  asks, done), **working**, then **idle**. Each row: state, Claude (`C`) or Codex (`X`),
  workspace, agent name, repository and branch, how long it has been in this state, a CPU
  bar (one full bar is one core) and figure, memory, the task (herdr's terminal title)
  and what it is doing now (its last tool call or message).
- **SERVICES:** what plain herdr panes are running (dev servers, watchers) and Docker
  containers, with the TCP ports they listen on. Container ports are shown in
  brackets, `(:5432)`: they are the container's own, and the port published on the
  host may differ.
- **TOP PROCESSES:** the rest of the machine's heaviest processes, summed by name
  (`chromium ×31`), largest memory first.

### Why rows don't jump around

Inside each group, agents stay in workspace order, so a row only moves when its agent
changes group. A change must also hold for a few seconds (6s, two refreshes) before
the row moves, so an agent that flickers between working and idle between tool calls
stays put; its state cell shows the change at once. CPU is a bar on each row rather
than a sort order. Press `s` to sort each group by CPU, then by memory, then back.

At 120x40 working agents get two lines (task, then what it is doing) when there is
room. Wider terminals use a separate DOING column; narrower ones drop columns. When
space runs out, idle agents are hidden first (`i` shows them), then the bottom tables
shrink; agents come before the tables.

| | |
|---|---|
| 170x45 | ![wide](docs/demo-170x45.png) |
| 80x30 | ![narrow](docs/demo-80x30.png) |

### Where the information comes from

| | Source |
|---|---|
| Panes, agents, states, names, task titles | `herdr api snapshot`, once per refresh |
| Process tree of each pane | `herdr pane process-info` once per pane (the shell pid is cached), then `/proc` |
| What an agent is doing | the tail of its session log: `~/.claude/projects/<dir>/<session>.jsonl` or `~/.codex/sessions/…/rollout-*-<session>.jsonl`, re-read only when the file changes |
| Blocked question, and agents without a session log | `herdr pane read` of the last 30 lines |
| Repository and branch | `.git/HEAD`, read directly; no `git` process |
| Machine totals | `/proc/stat`, `/proc/meminfo`, `/proc/loadavg` |
| Listening ports | `/proc/net/tcp{,6}` matched to the sockets in each pane process's `/proc/<pid>/fd`; for containers, `/proc/<pid>/net/tcp` inside the container |

herdr reports an agent's current state but not when it entered it, so ages
are measured from when herdwatch first saw the state. On first sight the age is a
lower bound and is shown as `≥3h10m`, seeded from the session log's last write.

An agent counts as **stalled** when herdr says it is `working` and neither its
session log nor its pane output (ignoring spinners and timers) has changed for
the stall time. A long build or a `wait` command will trip it; the DOING text
shows what it is waiting on.

## Desktop version

`herdwatch-gui` shows the same thing in a window, with themes: LCARS, Dusk (calm
dark), Paper (light) and Phosphor (green CRT). It is laid out to fit one screen:
agents that need you are the first group of the agents list, each saying why on its row;
idle agents fold into a line of chips (hover one for its details); rows get tighter as
agents are added; and only the agents list scrolls, when even the densest rows do not
fit. `t` or the picker switches theme, `s` sorts, `i` shows idle agents as chips, rows
or not at all, and `d` picks a density (auto fits the window); the choices are
remembered in `~/.config/herdwatch/gui.json`.

| | |
|---|---|
| LCARS | ![LCARS](docs/gui-lcars-1440x960.png) |
| Dusk | ![Dusk](docs/gui-dusk-1440x960.png) |
| Paper | ![Paper](docs/gui-paper-1440x960.png) |
| Phosphor | ![Phosphor](docs/gui-phosphor-1440x960.png) |

It is a separate program (`cmd/herdwatch-gui`, its own Go module) that collects with
the same code as the terminal dashboard, so it is read-only in the same way and runs the
same three herdr commands. It takes the same flags, plus:

```sh
herdwatch-gui                          # open the window
herdwatch-gui --demo                   # fake agents
herdwatch-gui --serve 127.0.0.1:7878   # no window: serve the page to a browser (loopback only)
```

It is built with [Wails v3](https://v3.wails.io) and needs cgo and webkit2gtk-4.1 on
Linux (`pacman -S webkit2gtk-4.1`, `apt install libwebkit2gtk-4.1-dev`). It is not in
the release archives or the Homebrew formula yet; build it with `mise run gui:build`.
The design is in [docs/gui-design.md](docs/gui-design.md).

## Install

```sh
brew install jclement/tap/herdwatch
```

Or download a release archive from
[GitHub releases](https://github.com/jclement/herdwatch/releases). Linux and macOS,
amd64 and arm64. Process figures come from `/proc`, so on macOS only the herdr and
session-log parts work.

## Use

```sh
herdwatch                  # live dashboard; q quits, r refreshes, i toggles idle agents, s changes the sort
herdwatch --demo           # fake agents, no herdr needed
herdwatch --once           # print one frame as plain text and exit
herdwatch --once --color --width 160 --height 45
```

| Flag | Default | |
|---|---|---|
| `--interval` | `3s` | refresh period |
| `--stall` | `5m` | working with no output for this long is stalled (also `HERDWATCH_STALL`) |
| `--hot-cpu` | `80` | CPU% at which a process tree is hot |
| `--hot-for` | `45s` | how long a tree must stay hot to be called runaway |
| `--hot-mem` | `4096` | MiB at which a tree is runaway at once |
| `--herdr` | `herdr` | herdr binary |

`--once` exits 1 if herdr could not be read, so it doubles as a check.

## Develop

Everything goes through [mise](https://mise.jdx.dev), which pins Go,
golangci-lint, goreleaser and freeze in `mise.toml`.

```sh
mise run setup         # install tools and Go modules
mise run dev           # live dashboard (give it its own terminal or herdr tab); flags after --
mise run golden        # rewrite the demo-frame golden file
mise run demo          # demo mode
mise run test          # unit tests, with the race detector
mise run lint          # gofmt check, go vet, golangci-lint; changes nothing
mise run fmt           # format
mise run check         # lint + test: must pass before a change is done
mise run build         # ./bin/herdwatch
mise run screenshots   # regenerate docs/*.png and docs/*.txt from demo mode
mise run release-check # validate .goreleaser.yaml and build a snapshot into dist/
```

The desktop version has its own tasks, kept out of `check` so the terminal gate needs no
webview: `gui:build` (`./bin/herdwatch-gui`), `gui:dev`, `gui:demo`, `gui:serve`,
`gui:test`, `gui:lint`, `gui:fmt`, `gui:check` and `gui:screenshots`.

The parsing tests replay sanitised recordings of real herdr output in
`internal/herdr/testdata` and `internal/watch/testdata`. The demo frame at
120x40 is a golden file; after an intended layout change, regenerate it with
`mise run golden`.

## Release

Push a tag and the release workflow runs `mise run check`, then goreleaser,
which publishes the archives and updates the formula in
[jclement/homebrew-tap](https://github.com/jclement/homebrew-tap):

```sh
git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0
```

The workflow needs a repository secret `HOMEBREW_TAP_TOKEN`: a token with
write access to `jclement/homebrew-tap` (a fine-grained PAT with Contents: read and
write on that repository).

## License

MIT
