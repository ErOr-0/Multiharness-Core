# Multiharness Core: `harness-bridge`

**One coding agent plans and reviews; another writes the code.** For example,
Claude Code plans, Codex CLI implements, and Claude Code reviews the result.
`harness-bridge` connects the two. Any supported pairing works.

## Contents

**Get started**
- [Install](#install): one line, then three questions
- [Use it](#use-it): what you do after setup
- [Turning it off](#turning-it-off): disconnect or uninstall
- [Updating](#updating): new releases, automatically or by hand

**Reference**
- [How it works](#how-it-works): the MCP server and its six tools
- [Supported agents](#supported-agents): which agents can plan and implement
- [Routing with Jev or Laya](#routing-with-jev-or-laya): skip planning for small requests
- [Command line](#command-line): the same tools from a shell
- [What it does not enforce](#what-it-does-not-enforce)

**Contribute**
- [Development](#development): checks, project layout, building from source
- [Releasing](#releasing)

## Install

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/ErOr-0/Multiharness-Core/main/install.ps1 | iex
```

**macOS or Linux**:

```sh
curl -fsSL https://raw.githubusercontent.com/ErOr-0/Multiharness-Core/main/install.sh | sh
```

The script downloads the latest release for your system, checks its checksum
and starts the setup. Setup asks three questions:

```text
Which agent should plan and review your work?
  1) Codex CLI     will be installed
  2) Claude Code   installed
  …
Which agent should write the code?
Which model should Codex CLI use?
  Codex CLI has no command that lists its models. Type a name, or press Enter for its default.
  Press Enter for Codex CLI's own default.
Model [default]:
How hard should Codex CLI think on each job?
  Press Enter for Codex CLI's own default.
Reasoning [default]:
Before planning, ask a decision model whether a request needs a plan at all?

Here's what happens next:
  • Install Codex CLI:  npm install --global @openai/codex
  • Connect harness-bridge to Claude Code for all your projects
  • Let Claude Code use harness-bridge's tools without asking each time
  • Sign in to any agent that isn't signed in yet (your browser opens)
  • Save these choices (run harness-bridge again to change them)
Continue? [Y/n]
```

After you pick the implementer, setup also asks which model it should use and
how hard it should think, for every job. The model list comes from the CLI
itself where it has one (Command Code, OpenCode); Claude Code offers names
that always mean its newest models; for Codex CLI and Muse Code you type a
name. Press Enter at either question to keep the CLI's own default; a job can
still name another model or level.

After one confirmation, the setup finishes on its own:
- it installs missing agents in the background, with a progress line;
- it opens each agent's sign-in, the one step that needs you;
- it connects itself to the planner.

The binaries are not code-signed, so Windows SmartScreen or macOS Gatekeeper
may warn the first time.

## Use it

After setup there is nothing more to run:

1. Open your planner in any project. Start a new session, because planners
   load MCP servers when a session starts.
2. Ask for a change, as you normally would. You type requests in the planner,
   not in harness-bridge.
3. The planner writes a plan, hands it to the implementer, and reviews the
   result before it reports back to you.

To change your choices later, run `harness-bridge` again.

## Turning it off

```sh
harness-bridge disconnect            # undo setup for your planner
harness-bridge disconnect --all      # every planner it was connected to
harness-bridge uninstall             # disconnect everything and remove harness-bridge
```

`disconnect` removes what setup added to the planner:
- the MCP server registration;
- Claude Code's allow rule;
- the instructions block in Claude Code's global `CLAUDE.md` or in OpenCode's or Command Code's global `AGENTS.md`.

The planner then works as it did before; run `harness-bridge` to connect again.

`uninstall` asks once, then also deletes your saved choices, the job logs, the
program and, on Windows, its PATH entry. Your agent CLIs stay installed.

## Updating

When the planner starts harness-bridge, it checks for a new release at most
once an hour, downloads it, checks its checksum and installs it in place. You
can do the same by hand:

```sh
harness-bridge update          # install the latest release
harness-bridge update --check  # only report whether one is available
```

The new version takes effect the next time your coding agent starts
harness-bridge, so restart the agent to move onto it. To turn automatic updates
off, set `HARNESS_BRIDGE_NO_UPDATE=1`, or add `"no_auto_update": true` to
`harness-bridge/config.json` in your user config folder.

Installs older than this release have no updater yet: re-run the install
command above once to get it.

## How it works

Setup registers `harness-bridge mcp` as an MCP server with the planner, once,
for all projects. For Claude Code that is `claude mcp add --scope user`, and it
writes its instructions into the global `~/.claude/CLAUDE.md`. The
planner starts the server itself whenever it runs. The server gives the
planner six tools, and its instructions tell the planner how to use them:

| Tool | What it does |
| ---- | ------------ |
| `delegate` | Starts the implementer on a plan, in the background, and returns a job id |
| `wait`     | Returns the result, or the latest progress while the job runs |
| `cancel`   | Stops a job |
| `jobs`     | Lists recent jobs, newest first, to find one whose id was lost |
| `route`    | Asks Jev or Laya whether a request needs a plan at all |
| `agents`   | Lists the agents, whether each is installed, and their roles |

The implementer runs headless, with the plan on stdin. The result says:
- the job's `status`;
- the `session_id`, for sending fixes;
- the agent's final `message`;
- the files and commands it reported;
- any actions it was refused;
- `git`: what `git status` and `git diff --stat` show afterwards, plus `job_changes` and `job_diff_stat`, which show only what changed while the job ran, even in a workspace that already had uncommitted changes.
- `checks`: the commands passed as checks, which harness-bridge runs itself after the agent completes, with their exit codes and the end of their output (the full output is in `checks.log` next to the job log).

The planner reviews the repository itself, not just the report, and sends
fixes to the same session.

## Supported agents

| Agent        | Plans (MCP) | Implements | Continues a session | Notes |
| ------------ | ----------- | ---------- | ------------------- | ----- |
| Claude Code  | yes | yes | yes | Gets its instructions through `~/.claude/CLAUDE.md`. Runs shell commands only through `allow` rules such as `Bash(go test:*)` |
| Codex CLI    | yes | yes | yes | Commands have no network unless you allow it |
| OpenCode     | yes | yes | yes | v1 and v2; gets its instructions through `~/.config/opencode/AGENTS.md`. Headless it rejects permission prompts; see `opencode.json` or `--auto` |
| Command Code | yes | yes | yes | Gets its instructions through `~/.commandcode/AGENTS.md`. Version 1.88 edits files headless only with `--yolo`, which also lets it run any shell command, so harness-bridge passes `--yolo` by default for write jobs and no manual approval is needed |
| Muse Code    | no  | yes | no  | No shell headless, so the planner runs the checks |

Planner and implementer can be the same CLI, for example Claude Code planning
on Fable and writing the code on Sonnet with one subscription: pick the
implementer's model in setup. harness-bridge tells the implementer it is the
implementer and refuses to delegate from inside a job, so the two never hand
work back and forth. Each agent is one
adapter file in [internal/agent](internal/agent), for example
[codex.go](internal/agent/codex.go). The file holds the agent's command
line, its event parser, its installer and its sign-in check.

## Routing with Jev or Laya

If you choose a router in setup, the planner first asks it whether a request
needs a plan. The answer is `answer`, `needs_planning` or `direct_implement`.

- **Laya** is self-hosted. It reads `LAYA_ENDPOINT` (default
  `http://127.0.0.1:8765/v1/systemone`); `LAYA_MODEL` and `LAYA_API_KEY` are
  optional.
- **Jev** is reached through OpenRouter and needs `OPENROUTER_API_KEY`.

When the model is unreachable or unsure (below 0.75 confidence), it returns
the safe choice and says why. From a shell:

```sh
echo "fix the typo in README.md" | harness-bridge route --provider laya
```

## Command line

Everything the MCP tools do is also available from a shell, for scripts and for
planners without MCP:

```sh
harness-bridge start < plan.md        # the implementer chosen in setup; prints a job id
harness-bridge wait JOB --max 9m      # repeat while status is "running"
harness-bridge start --session ID < fixes.md
harness-bridge cancel JOB
harness-bridge jobs --dir . --status running   # find a job whose id you lost
harness-bridge run --to opencode < plan.md   # block until it ends
harness-bridge start --check "go test ./..." < plan.md   # also run the checks after the agent
harness-bridge setup --planner claude --implementer codex --yes   # setup without questions
harness-bridge setup --planner claude --implementer codex --model NAME --reasoning LEVEL   # the implementer's model and reasoning for every job
harness-bridge setup --planner muse --implementer codex --dir PROJECT   # instruction files instead of MCP
```

Run `harness-bridge help` for every option. A few places to know:
- **Choices:** saved in `harness-bridge/config.json` in your user config
  folder.
- **Jobs and their logs:** kept for 7 days in the user cache folder.
- **Install logs:** written to the temp folder.

## What it does not enforce

The workflow is instructions to the planner, so a planner can skip a step. The
bridge itself guarantees:
- timeouts and cancellation that stop the whole process tree;
- a report with independent Git evidence for every job, and the results of the checks the planner passed, run by harness-bridge itself;
- no prompt ever passes through a shell;
- installs only after you confirm, in setup.

Checks run without a shell, as the user, in the project folder: the same access
the planner's own shell commands have.

The MCP tools can't install anything.

## Development

```sh
make check            # gofmt, vet for Linux/macOS/Windows, build, tests, race tests
make lint security lint-workflows
```

The tests drive every agent, the MCP server, the wizard and the setup against
fake CLIs. They don't run real agents.

### Project layout

| Path | What it holds |
| ---- | ------------- |
| `cmd/harness-bridge` | `main.go` only: sets the version and calls the dispatcher |
| `internal/app` | The command dispatcher, and the tests that run whole commands |
| `internal/cli` | Exit codes, the usage text, the version and the terminal check |
| `internal/agent` | One adapter per agent CLI, the request, the report and the code that runs one headless turn |
| `internal/job` | Jobs: `start`, `run`, `wait`, `cancel`, `jobs` and the background worker |
| `internal/route` | The `route` command for Jev and Laya |
| `internal/mcp` | The MCP server and its six tools |
| `internal/setup` | `setup`, the wizard, each planner's connection, `disconnect` and `uninstall` |
| `internal/update` | Checking for a new release and installing it in place |
| `internal/config` | The saved setup choices |
| `internal/jsonfile` | Reading JSON files and replacing them in one step |
| `internal/testkit` | Fake CLIs and helpers shared by the tests |
| `web` | The website, with its own tests |
| `install.sh`, `install.ps1` | The one-line installers; they stay at the root because the install URLs point there |

### Building from source

Instead of the install script, with Go installed:

```sh
go install ./cmd/harness-bridge
```

## Releasing

Push a version tag, for example `git tag v1.0.0 && git push origin v1.0.0`.
The [release workflow](.github/workflows/release.yml) runs the checks, builds
Windows, macOS and Linux binaries for amd64 and arm64, and publishes them with
`checksums.txt`. The install scripts take the latest release.
