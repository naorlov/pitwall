# pitwall

A coding agent works for minutes at a time, and its plan lives only in a scrolling
transcript. You can't see at a glance where it is, what it's waiting on you for, or what
comes next, and steering it means interrupting.

pitwall gives an agent session a live plan you can see and talk to. The agent keeps a
short Markdown file with the goal, what waits on you, and a checklist of steps. A terminal
pane beside the session redraws it whenever it changes. Type a request into the pane and it
is queued for the agent: picked up at the end of the current turn, or at once if the session
is idle. A hook keeps the agent honest: a turn can't end while the plan is stale or
contradicts itself.

![The pitwall pane: a request typed into it, answering a question with @3 and pasting a screenshot, is delivered to the agent and becomes a step in the plan](demo/demo.gif)

<sub>The recording replays a scripted session; run `vhs demo/demo.tape` ([vhs](https://github.com/charmbracelet/vhs)) to regenerate it.</sub>

Works today with Claude Code, in any terminal multiplexer (tmux, Rex, a second terminal
window), or with Claude Code running inside the pane. Building it needs Go 1.26 or newer, and the install script needs `python3`, which macOS
ships. MIT licensed.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/naorlov/pitwall/main/install.sh | sh
```

The script downloads the latest release for your system (Linux or macOS, on x86-64 or arm64), checks
it against the release's `checksums.txt`, unpacks it into `~/.local/share/pitwall` (set
`PITWALL_CLONE_DIR` to change that, and `PITWALL_VERSION` for a release other than the latest), links
`pitwall` and [`garage`](#browsing-a-disk-with-garage) into `~/.claude/bin` and into the first
writable one of `/usr/local/bin`, `~/.local/bin` and `~/bin` on your PATH (never with sudo), and runs
`pitwall setup`. It needs only curl or wget, tar, and sha256sum or shasum: no Go, git or Python.

On macOS, a tarball downloaded in a browser rather than by the script won't run as is: the binaries
aren't notarized, and macOS blocks a download the browser marked as from the internet. Clear the mark
on the folder you unpacked it into first, with `xattr -dr com.apple.quarantine <folder>`.
install.sh, Homebrew and npm don't set the mark, so their installs run as they are.

Or install it with a package manager, then run `pitwall` once, which offers to set itself up, since a
package can't edit `~/.claude`:

| | |
|---|---|
| Homebrew, on macOS and Linux | `brew trust naorlov/pitwall`, then `brew install naorlov/pitwall/pitwall`; older Homebrew, which has no `brew trust`, needs only `brew install` |
| mise | `mise use -g 'github:naorlov/pitwall[bin_path=build]'` |

For aqua, add pitwall's registry to `aqua.yaml`:

```yaml
registries:
  - name: pitwall
    type: github_content
    repo_owner: naorlov
    repo_name: pitwall
    ref: v0.4.27
    path: packaging/aqua/registry.yaml
packages:
  - name: naorlov/pitwall@v0.4.27
    registry: pitwall
```

**From source**, following `main` rather than releases, `install.sh --source` clones the repo to
`~/.local/share/pitwall` and builds `pitwall` and `garage` in it, which needs Go 1.26 or newer:

```sh
curl -fsSL https://raw.githubusercontent.com/naorlov/pitwall/main/install.sh | sh -s -- --source
```

Once that folder is a clone, the script always updates it from source, so an install from a clone
stays one, and every path it set up stays where it was.

`pitwall setup` registers the hooks in `~/.claude/settings.json`, sets `pitwall statusline` as Claude
Code's status line command (wrapping the one you had, which still shows), imports
[`instructions.md`](instructions.md) into `~/.claude/CLAUDE.md` with an `@` line, so updating pitwall
updates the instructions without reinstalling, and installs the `pitwall-inbox` and
`pitwall-request-view` plugins. Running it again skips what's already in place. The
`## Live session status` section an earlier install copied into `~/.claude/CLAUDE.md` is left alone;
delete it and rerun to get the import. See [Updating pitwall](#updating-pitwall) for updates, and
[Uninstalling](#uninstalling) to take it all out again. The pane and the agent keep their files in
`~/.local/state/pitwall`, or in `$XDG_STATE_HOME/pitwall` when that is set: a folder per project,
named from the repo's `origin` (`github.com-team-app`) or its path under the home (`home-Work-notes`),
holding the project's plans, artifacts and Later list, and a folder per session in it, holding the
session's status file and the rest; `pitwall paths` prints a session's. A state dir from before
session folders, every file named `<session id>.<suffix>` beside the others, moves into them with
`pitwall migrate`, run once with every pane and agent session stopped. `pitwall project move <from>
<to>` merges one project into another, as when a repo moves to a new origin; the pane offers it when a
checkout's origin changes, and offers a session started outside a repo a move into the project of the
repo it changes files in. The offer shows above the view: `/accept-move` makes the move, and
`/decline-move` keeps things where they are and stops offering.

With [Kimi Code](https://github.com/MoonshotAI/kimi-code) 2.9.0 or newer on your PATH, setup
also appends pitwall's hooks to `~/.kimi-code/config.toml`, with rules that let status writes run
without asking. It only ever appends to that file, which holds your API key, and skips it once the
hooks are there. It links `~/.kimi-code/AGENTS.md` to `instructions.md`, or, when you have an
AGENTS.md of your own, keeps a copy of the instructions in it between `<!-- pitwall -->` markers,
which every run rewrites. Kimi Code sessions started afterwards get a status file from their first
prompt. See [Kimi Code](#kimi-code) for what differs from Claude Code.

With [pi](https://pi.dev) on your PATH, setup installs pitwall's install folder as a pi package
(`pi install`), whose extension, `pi/pitwall.ts`,
asks pitwall's hooks and wakes an idle pi with what you type in the pane. It links
`~/.pi/agent/AGENTS.md` to `instructions.md` as for Kimi Code, and makes pi's default provider
`kimi-coding`, your Kimi Code subscription, unless you chose one. Sign pi in to it once with
`/login kimi-coding`. The extension points the sign-in, and setup points `kimi-coding` in
`~/.pi/agent/models.json`, at the region (kimi.com or kimi.ai) Kimi Code's own config names. The pane
starts pi only when asked, with `pitwall pi` or `/agent pi`.

Then ask the agent to "watch the status" and open the pane beside it, for example
`tmux split-window -h pitwall <session id>`. With no session ID, inside Rex the viewer follows
the Claude Code or Kimi Code running in another pane of its tab (of several, the one whose
status was written last), and in tmux the Claude Code running in another pane of its window.

## Sharing Later lists, plans and artifacts between machines

The Later list, plans and artifacts of every project, and the panes' settings, can be shared between
machines through a private git repo of your own: the state dir becomes the repo's working tree, and each
machine commits, pulls and pushes it.

```sh
pitwall sync init git@github.com:you/pitwall-state.git
pitwall sync timer on
```

`pitwall sync init` makes the state dir a repo with that remote as its `origin`, and syncs: on a second
machine, that first sync merges what the machine has with what the remote has. `pitwall sync timer on`
syncs every two minutes from then on, from a launchd agent on macOS or a systemd user timer elsewhere,
and `off` stops it; `pitwall sync` syncs once. A pane syncs only when asked, with `/sync-now`: the
Later tab's footer says when the last sync was, or why it failed, and [`/settings`](#settings) shows
the remote, the timer and the full error. A machine that can't reach the remote keeps committing,
and pushes on its next sync, so neither machine needs the other to be up.

What leaves the machine is what the repo's `.gitignore`, which pitwall writes, lets in: each project's
`later/`, `plans/`, `artifacts/`, `project.json` and `moved-to`, and `settings.json`. Session folders stay:
statuses, replies, the inbox, drafts and the Changes tab's review marks mean something only on the
machine the session runs on.

When both machines changed one thing between syncs, nothing is lost:

- an idea, plan or artifact both changed keeps this machine's version under its name, and the other's
  is filed beside it as `<name>-2`, with what is kept beside it, such as its comments;
- one decided, dropped or archived on one machine and changed on the other comes back as the other left it;
- a name both gave a different document stays with the remote's, and this machine's becomes `<name>-2`;
  its session's agent is told the new path;
- decided plans numbered alike on both: this machine's takes the project's next number;
- `project.json` keeps each machine's checkouts, a plan's answered comments are those of both, and
  settings are merged key by key.

A project moved with `pitwall project move` on one machine reaches the other as its `moved-to` file. The
other moves what it still has of the project after it, and its sessions in the old folder find their
project's plans and artifacts in the new one; their own folders stay until `pitwall project move` runs
there too.

`pitwall sync settings off` keeps this machine's panes' settings to themselves, in `settings.local.json`,
a copy of `settings.json` to start with, and `on` goes back to the shared file. The choice is kept in the
repo's own git config, `pitwall.syncSettings`, so it never reaches the other machines; panes started
afterwards use the file it names. pitwall knows the remote only as the repo's `origin`, so moving it is
`git -C ~/.local/state/pitwall remote set-url origin <url>` on each machine.

## Claude Code inside the pane

With no Claude session beside it, `pitwall` starts Claude Code itself, in the working directory,
so one command in any terminal, such as an editor's, gives the whole setup. `pitwall --resume`
starts it on the directory's last session instead. Claude runs as itself, in a pseudo-terminal the
pane owns: its login, settings, hooks and plugins work as usual. It ends with the pane, and the pane
with it; Ctrl+C or Ctrl+D twice, or `/exit`, ends both. Without `claude` on the PATH but with `kimi`, `pitwall` starts Kimi
Code instead (see [Kimi Code](#kimi-code)); with neither, it follows the most recently updated status
file, as before. `pitwall claude` and `pitwall kimi`, each with `--resume` if you like, start that
agent whatever runs beside the pane.

`/agent claude` and `/agent kimi` end the agent the pane started and start that one in its place, in
the directory the old one last worked in; `/agent kimi --resume` takes up the directory's last Kimi
session. If the agent is in the middle of a turn, the top line asks first: Enter goes on, Esc keeps it.
The old session stays on disk, to resume. A pane following an agent it didn't start offers no `/agent`.

`/sessions` lists the past Claude Code and Kimi Code sessions of the directory the session works in,
newest first, over the tab: each with its title, its agent, how long ago it was last active, and,
when pitwall kept a status for it, its goal, its steps done out of all, and a `?` when something
waits on you. `this` marks the session shown and `live` one another process has open. ↑↓ choose, and
Enter takes the session up in the agent's place, as `/agent` does, starting the session's own agent:
a Kimi session picked from Claude's pane puts Kimi in its place. A live session asks first, since two
processes on one session fork it. Esc closes the list. A pane following an agent it didn't start shows
the list only.

`pitwall sessions` prints the same list, of the directory it runs in, a line a session: on a
terminal in columns, else tab-separated for scripts and `fzf`, as the session id, agent, last active
(RFC 3339), steps done/total, questions waiting, `live` (or `not here`), title and goal. `--all` adds
the sessions of the directory whose folder pitwall kept but whose agent's record isn't on this
machine, marked `not here`. `pitwall --resume <session id>` starts the pane on that session, with
the agent it belongs to, in the directory it last worked in; `pitwall claude --resume <id>` and
`pitwall kimi --resume <id>` do the same for their own agent's sessions. A directory inside pitwall's
state dir never counts as where a session works: an agent goes there only to edit its plans and status.

The Claude tab, or `/claude`, shows Claude Code's own screen: its answers, its questions and its
permission prompts. It is read-only; what you type goes to the input line. When Claude waits for a
key, on a question or a permission prompt, the top line and Waiting on you say so and Ctrl+T goes to
the Claude tab, where keys go to Claude until it moves on. Ctrl+K in the tab hands every key to
Claude, for anything the pane doesn't cover, until Ctrl+K again. The tab's border shows the directory Claude
last worked in; `/cd <dir>` and `/rename <name>` type Claude Code's own `/cd` and `/rename` into it.
`/new` starts a new session, typing the agent's own command for it: `/clear` into Claude Code,
`/new` into Kimi Code and pi. The pane follows the agent onto it, and the old session stays, to resume. `/session-id` shows the
session's id and copies it.

The pane types each request into Claude's own input, as one pasted message, rather than leaving it
in the inbox for the plugin or `pitwall inbox-wait`: Claude Code queues a message typed while it
works, so nothing waits for its turn to end. Requests wait while Claude waits for a key or has the
keys after Ctrl+K. `/update` hands the same Claude to the restarted pane; its screen comes back
as Claude draws it again.

## Selecting items in the status

Ctrl+R or `/select` turns on selection in the status view: ↑/↓ move a highlight over the goal, the
questions, options, steps and folded runs of finished steps, and typing writes a comment right under the selected
item, sent as its `@N`. Shift+↑/↓ or Shift+click extend the selection to several lines, as in a plan:
a comment on them names them `@N-M`, the first item to the last, followed by the quoted text of the
first, and ↑/↓, a click or Esc go back to one. A line of only `@N` moves the selection to that item and leaves the line
empty for the comment. Enter with nothing typed picks a selected option, or opens the answer box on a
question; → opens a folded run and ← folds it again. A folded run's line takes no comment: with it
selected, the input line shows only once you type, and what you type is a request. A step shows its
substeps while it is current or marked `!`, and folds them otherwise, leaving its line with `▶` in the margin and
how many of them are done, `· 4 of 12 done`. ← on a step, or on any line under it, folds away the substeps of the
innermost one; → opens them again, and a click on a step's mark does either, whatever its state. Esc or Ctrl+R turns selection off, and ↑/↓ recall
earlier requests again. Set `PITWALL_SELECTION=on` in the environment to start every pane with
selection on.

Every tab has the same two modes, and Ctrl+R switches the one shown: selecting, where ↑/↓ move over
its lines and typing comments on the selected one, and typing, where Enter sends a request about
nothing in particular and ↑/↓ recall earlier ones. The plan and the changes start in select mode.
Ctrl+↑/↓ recall earlier requests in either mode, and `/history` lists the last nine: a number puts one
on the line. Ctrl+O opens or folds every run of finished steps in the status, along with every step's
substeps, and every section of a plan or a diff. Esc steps back one thing at a time: a box, then the line being typed, then a list or a
commit, then to the status. The footer shows at most four keys that do something right then, and `/`
for the rest.

## Copying

In select mode, Ctrl+C copies the lines selected to the clipboard, as their file has them: a step with
its mark and indent, a plan's lines with the blank ones between them, a diff's lines with their `+`
and `-`. It doesn't count towards the two presses that end the pane. `/copy` does the same, or copies
the whole text shown when nothing is selected, and `/copy all` always copies the whole text, however
tall. The footer says how many lines went. The copy goes to the terminal as an OSC 52 escape, so it
lands on the clipboard of the machine you look at, even when the pane runs over SSH; a terminal that
doesn't take OSC 52 copies nothing. Inside tmux it goes unwrapped, for tmux's `set-clipboard`, and wrapped for
passthrough too where `allow-passthrough` is on; a copy above 100 kB, more than tmux passes on, isn't
sent, and the footer says so. The Claude tab leaves copying to the agent: a copy it makes reaches the
clipboard the same way.

## Updating pitwall

How pitwall updates depends on how it was installed:

| Installed with | Update with |
|---|---|
| `install.sh`, from a release | `pitwall update`, or run `install.sh` again |
| `install.sh --source`, a clone | `pitwall update`, or `/update` in a pane, below |
| Homebrew | `brew upgrade pitwall` |
| mise | `mise upgrade` |

After an update from a package manager, pitwall reruns its setup itself the next time you run it, when
the new version's setup changes anything.

A pane whose binary was built in a clone of pitwall fetches that clone's upstream a minute after it
starts and every six hours after, and the footer then says what's new: `pitwall: 3 new commits ·
/update`. A clone with changes not committed, or commits of its own, as a checkout you work in, gets
`pitwall: 3 new commits upstream` instead, since a pull would fail or get in your way. A pane still
on older code than its clone has, as after `pitwall update` in a shell, says `pitwall: clone has newer code ·
/update`. `"update_check": false` in the state dir's `settings.json` stops the checks, as does its line
in `/settings`, which also shows when a pane last checked.

`/update` pulls the clone and installs it again, as `pitwall update` does, when the clone is behind
its upstream with nothing of yours in it; otherwise it builds `pitwall` again from the clone as it
is. Then it restarts the other panes running from the same clone, one at a time, and this one, each
keeping the view, the selection, folds and the line being typed. Code that fails to build leaves the
pane running and shows the error; an install that fails says why in the footer, with what
`install.sh` printed in `update.log` in the session's folder. A pane that hasn't come back within a
minute is left as it is, and the footer names it. Each pane notes itself in `panes/<pid>` under
`$XDG_RUNTIME_DIR/pitwall` (or `pitwall-<uid>` in the temp dir) while it runs, which is how
`/update` finds the others. `SIGUSR1` restarts one pane on a build of its clone as it is.

## Uninstalling

```sh
pitwall uninstall
```

takes out what setup put in: the hooks and the status line in `~/.claude/settings.json` (putting back
the status line pitwall wrapped), the import in `~/.claude/CLAUDE.md`, pitwall's block in Kimi Code's
`config.toml` and in each `AGENTS.md`, the plugins and pi's package, the links to pitwall and garage,
and the install folder, except a clone with changes or commits of its own. It edits each file only
where pitwall wrote, saves a copy of each first in `~/.local/share/pitwall-backups/<date-time>/`, and
with `--dry-run` only says what it would change. It keeps your plans, artifacts and Later list in
`~/.local/state/pitwall`; `--purge` removes those too, after asking. With no `pitwall` left on your
PATH, `install.sh --uninstall` runs it:

```sh
curl -fsSL https://raw.githubusercontent.com/naorlov/pitwall/main/install.sh | sh -s -- --uninstall
```

A package manager can't touch `~/.claude`, so take pitwall out of it first, then remove the package:

| Installed with | Uninstall with |
|---|---|
| Homebrew | `pitwall uninstall --keep-binary`, then `brew uninstall pitwall` |

## Settings

`/settings` opens a box over the tab, and Esc closes it. It shows what runs in the background and how
it last went, in red where that failed, as of now, since it is read again each time it is drawn:

- **Sync**: the remote, when the last sync went through, and the whole error of one that failed.
  `/sync-now` syncs, `/sync-timer` turns the two-minute timer on or off, and `/sync-settings` shares
  the panes' settings with the other machines or keeps this machine's to itself, as `pitwall sync`,
  `pitwall sync timer on|off` and `pitwall sync settings on|off` do. A sync run here and one the timer
  starts never overlap: whichever comes second leaves at once.
- **Update check**: the clone, when a pane last looked for new commits, and what it found.
- **Google Docs**: when each Doc artifact last synced, or why it didn't.
- **Widgets**: when each of the session's widgets last ran, and how a failed run ended.
- **Choices**: the choices kept in `settings.json`, with the command that changes each.

↑↓ pick a line and Enter acts on it: syncs now, turns the timer or the sharing of settings on or
off, or steps a choice on as its command does.

## Centred scrolling

`/centre`, or `PITWALL_SCROLL=centre`, keeps the selected line in the middle of the pane: it moves
down to the middle, the text then scrolls under it, and once the end of the text is shown the line
moves on to the bottom. Without it, the text scrolls only when the selected line reaches an edge.

## Notifications

The pane rings the terminal's bell, and on macOS shows a notification, when Claude asks a new
question under Waiting on you, writes a plan for review or replies to a question. `/notify` steps through: questions only,
then also when Claude stops with steps left, then off; `/notify all` names one. `PITWALL_NOTIFY` sets where a new pane
starts: `questions` (the default), `all` or `off`.

A pane exits when its terminal closes, even where the hangup signal is ignored.

## Rate limits

The pane shows how much of the account's rate-limit windows is used, dimmed, at the end of the tabs'
line: `42%/2h10m@5h`, 42% of the 5-hour window used with 2h10m of it gone. A window used faster than
its time goes by shows in the warning colour. The 5-hour window always shows; the 7-day one, and Kimi
Code's monthly one, only once its use runs 10 points ahead of its time. With no 5-hour window, as
on Claude's Ultra plan, the 7-day one always shows. `/usage-view` steps through
the ways to word them: as above, with the time gone in percent too (`42/43@5h`), or as how far from
an even pace (`+1@5h`; below zero is ahead of pace), or with the time gone as days:hours, or
hours:minutes under a day (`16%/2:04@7d`). `/usage-place` steps through where they show:
the tabs' line, the footer, both, or nowhere. Either takes the one wanted after it, as
`/usage-place top`. Both choices are kept in `settings.json` as
`usage_view` and `usage_place`. A figure more than 10 minutes old is dimmed whole.

The session's project shows dimmed too, as what it is named after: its repo's origin as
`github:naorlov/pitwall`, a `.com` host without its `.com`, or the directory it started in
outside a repo, such as `~`. `/project-place` steps through where: the end of the tabs' line,
before the rate limits; the Claude tab's frame, after its working directory; the footer; the tabs'
line only in Plan, Artifacts and Later, whose files are the project's; or nowhere; `/project-place
footer` names one. It is kept in
`settings.json` as `project_place`, and gives way when the line has no room for it.

Claude Code gives its rate limits only to the status line command, so the install sets
`pitwall statusline` as it, which keeps them in `ratelimits.json` in the session's folder and prints nothing;
a status line already set is wrapped, `pitwall statusline -- '<your command>'`, and still shows. An
account on an API key has no such limits, and the pane shows none. For a Kimi Code session, the pane
asks Kimi's usage endpoint, the one Kimi's own `/usage` reads, every 5 minutes, with the token Kimi
keeps in `~/.kimi-code/credentials`: it only reads that token, and sends it only in that request.

## Profiling

The pane writes a line per frame to `profile` in the session's folder, beside the status file: when the frame
started, what it was for (a key, a wheel step, the half-second tick), and how long it took in all
and in each part, such as reading the status, the plan's files, wrapping the text and drawing it.
Past 4 MB the file moves to `.profile.old`. `PITWALL_PROFILE` names another file, or `off` stops
it. `PITWALL_PPROF=localhost:6060` also serves Go's profiles there, for
`go tool pprof http://localhost:6060/debug/pprof/profile?seconds=10`.

## Debugging the pane

`pitwall screen` prints a session's pane as it would draw it, without a terminal, so an agent can see
what the user sees without driving the user's pane:

```
pitwall screen --session <session id> --size 100x30 --tab plan --keys ctrl+b,down
```

The keys are pressed in turn, named as tmux names them (`M-p`, `C-b`, `S-Down`, `Enter`) or as Rex
does (`alt+p`, `ctrl+b`, `shift+down`, `enter`); any other name is typed. The screen is printed once
what the pane reads in the background has come in, such as the changes and each widget's first run,
or after 2 s; `--ansi` keeps its colours. It runs on a copy of the session's project folder and the
state dir's settings, removed after, so it changes nothing there; Enter sends nothing typed on the
input line, and no Google Doc is synced. Widgets do run, to show their output, and reading the
changes may write git objects into the repo, as the pane does.

## Replies

A request that only asks for information, such as why the tests are slow, gets its reply in the
pane rather than in the plan. Claude adds it to `replies.md` in the session's folder as a `## ` line with the
question and the reply under it, and says it in a sentence or two in the chat as well.

The newest reply you haven't dismissed shows as a card at the bottom of the Status tab, with the
question in its border and "1 of 3" when more are not yet dismissed. It takes at most half the status's
rows, so a long reply is cut short there. Typing and other keys work as usual while the card is shown; Ctrl+Y or
`/dismiss` dismisses it, and Enter on an empty line opens the Replies tab.

The Replies tab, which shows once the session has a reply, keeps them all, newest first, drawn as
a plan is. A dismissed reply is folded to its question, which loses the underline the others keep; Ctrl+Y on any of a reply's lines
dismisses it or brings it back. `/replies` switches to the tab, and the tab bar counts the replies
not yet dismissed. The pane keeps the dismissed questions in `replies.dismissed` in the session's folder.

## Editing a request

While a request is still queued, before Claude has read it, ↑ on an empty line, or `/edit`, takes the
last one back onto the line to edit; Enter queues it again. An item it names by @N gets the number
the item has now.

## Changes view

The Changes tab, reached with Ctrl+T, a click on it or `/changes`, shows what the session changed in
the repo of its working directory and every repo it wrote or edited a file in (but not
`~/.local/state/pitwall`, where the pane's own files live), one file's diff at a time, added lines green and removed ones
red, and where a removed line is followed by the added line that replaced it, the line dimmed and each word that changed
bright and reversed. It opens on **since review**: each file changed since the session first touched its repo, diffed
from the version you last reviewed, or from where the session started if you haven't, commits and
uncommitted work together. It shows the first file you haven't reviewed.

- Ctrl+N and Ctrl+P show the next and previous file. Alt+↓ and Alt+↑ go to the next and previous
  hunk, on into the next or previous file past the last one.
- Ctrl+B shows the file list with the focus in it, and hides it again. The list is a directory tree, a chain of directories
  with nothing else in them on one row, and Ctrl+N goes through it in order. ↑↓ pick a file, Enter shows its diff, typing comments on
  the file, the directory or, on a repo's heading, the repo. In the list, ← folds the directory picked,
  or a repo's heading when there are several, to the count of files under it, and → opens it again; ←
  on a file picks its directory. In the diff, ← and → fold and open its sections. Ctrl+N, Alt+↓ and the next file to review skip what is folded. From 120 columns the list stays on the left beside the diff, and Esc moves the focus
  between them; below that, Ctrl+B shows the list in place of the diff. `PITWALL_DIFF=wide`, `narrow` or a width overrides where that starts, and `/split`, Ctrl+B or a
  click on the ◀ or the list's divider turns the list beside the diff, or the plan, on or off in a
  running pane.
- In Since review, Ctrl+Y in a file's diff marks the hunk under the selection reviewed: it leaves the
  diff and the next hunk is selected, and the last one marks the file. Elsewhere, Ctrl+Y marks the
  file reviewed as it is on disk and moves to the next one not yet reviewed. In the
  list it shows ✓, and ● once it changes again, when its diff shows only what changed since. In the
  list ↑↓ stop on directories too: Ctrl+Y on one marks every file under it reviewed, and a comment
  typed there is on the directory.
- `/review-all`, Alt+Y, or Ctrl+Shift+Y where the terminal tells it from Ctrl+Y, marks every file in
  the list reviewed.
- Ctrl+X in the file list, or `/hide-repo` for the file shown, hides a repo from the session's
  changes, such as `~/.claude` where the session only kept its memory: its files, commits and counts
  leave every scope. The repos hidden are kept in `hidden-repos` in the session's folder, and `/show-hidden-repos`
  brings them all back.
- A reviewed file leaves Since review 15 seconds after its review, unless it is the one shown, and
  comes back with ● if it changes again.
- `/side-by-side`, or `PITWALL_SIDE_BY_SIDE=on`, shows the old lines on the left and the new on the
  right, each run of removed lines beside the added lines after it; a comment on a row names its new
  line, or its old one when it has none.
- Ctrl+S, or `/scope since_review`, `/scope uncommitted`, `/scope commits`, `/scope branch`, shows instead the uncommitted
  changes against HEAD, or the session's commits as a graph, as `jj log` draws it, from the commit
  before the session's first. Each commit shows its change id (in a jj repo) and its hash, the first
  characters that tell each apart in bold, then its description; → lists its files under it and ←
  folds them, and Alt+↑↓ move from commit to commit. Enter on a commit opens it: the message, then
  each file and hunk; Ctrl+Y on a commit marks each file it touched reviewed as it was in it. A
  comment on a commit's description is `@commit <hash>:message …`.
- The fourth scope, `/scope branch`, shows what a pull request would: every file that differs from
  where HEAD forked from `main`, else `master`, else the remote's default branch, uncommitted changes
  included. `/base` picks another base and `/source` something other than the files on disk to
  compare with it, from a menu of the repo's branches, jj bookmarks, tags and recent commits; typing
  filters it, and Enter takes the entry chosen, or what is typed as a revision, such as `HEAD~3` or
  `trunk()`; Ctrl+R in the menu swaps the two. `/base v1.2` and `/source feature-x` name one directly,
  and a click on either name above the file list opens its menu. The header then reads
  `main..feature-x · 12 files`. The diff starts where the source forked from the base; `/scope branch
  exact` compares the two ends themselves, `/scope branch` the fork again, and `/scope branch default`
  goes back to the defaults. Each repo keeps its own range, the selected file's repo being the one
  changed, in `ranges` in the session's folder. Ctrl+Y on a file between two commits marks it reviewed for those
  two, kept in `range-reviewed` in the session's folder, so a branch that moves shows it unreviewed again; a
  reviewed file stays listed.

Select a line of a diff and type to comment on it: the comment goes to Claude as
`@file <path>:<line> ("the line") …`, or `@commit <hash> <path>:<line> …` in a commit, and shows under
the line until Claude has it and moves on. On a removed line the line number is the old one, marked
`(old)`. In the branch scope with a range chosen, the range follows the line number:
`@file <path>:<line> (main..feature-x) ("the line") …`. Lines selected together, from one file, are named by the first and last,
`@file <path>:<line>-<line> ("the first line") …`, and the comment shows under the first. A comment on a commit is `@commit <hash> …`. A request typed with no line selected starts
with what the tab shows: the file's `@file <path>`, the commit's `@commit <hash>` or the repo's `@repo <repo>`. Reviewed versions are kept in
`reviewed` in the session's folder and in the repo's object store. Esc steps back: from the list to the diff, from
a commit to the commits, then to the status.

In the plan and the changes, a click selects a line; a click on a selected commit opens it.

A web link anywhere in the pane is underlined, and a click on it opens it in the browser, even
when it wraps onto more rows: each row opens the whole link. In a draft or the Later tab a click
places the caret, so a link can still be edited. Where the pane runs over SSH, or on Linux with
no display, a click doesn't open links; Cmd+click, or the terminal's own link click, opens them
in a terminal that supports OSC 8 hyperlinks, as Rex, iTerm2, kitty, WezTerm and Ghostty do.

Comments on the changes show only in the Changes tab. `/review-in-status`, or
`PITWALL_REVIEW_IN_STATUS=on`, shows them in the status too, under a Review heading after the
steps, grouped by the file or commit they are on, until Claude has them.

## Plan mode

Ask the agent for a plan to review and it writes one, ADR-like, to
`plans/<name>.md` in the project's folder, named for what it is about; several can be under
review at once, each in its own session's Plan tab, and comments on it go to the session that wrote it,
which `<name>.owner` beside it names. Once that session ends, as on `/clear`, the plan shows in
every session's Plan tab, and the first comment on it makes the session it was typed in its owner. The pane shows it as Markdown in place of the status, a
heading's level in its style: `##` underlined, `###` bold only and deeper ones dimmed; the
questions that wait on you stay in the Status tab. ↑/↓ select a line, Shift+↑/↓ or Shift+click extend
the selection from it to another line, and ↑/↓, a click or Esc go back to one; Alt+↑/↓ go to the previous or next section, Shift+←/→ fold and unfold the section the line is in, and Ctrl+O folds or opens
them all, as `/fold-all` and `/open-all` do; the footer shows Ctrl+O in place of ↑/↓. A ticked list item, in a plan or
an artifact, starts folded to its first row, ending in `…`, with the items nested under it hidden, so the open ones come into
view: → opens it, ← folds it again, and `/open-ticked` and `/fold-ticked` open or fold them all, as `/open-all` and `/fold-all` do too. The session's plans are listed beside the plan from 120 columns, as the files are beside a
diff: Esc moves between the list and the plan, ↑/↓ in the list show another plan, and → or Enter go back to it (only Enter in the Artifacts tab); typing there comments on the whole plan, or
artifact in the Artifacts tab, as typing on an empty one does. Ctrl+X in the list, or `/archive`, moves the
decided plan picked to `plans/archive/`, listed under an Archived row at the end of the list, and brings it back;
what is kept beside it stays in `plans/`, and its number stays taken. A plan under review or a draft can't be archived.
Shift+↑/↓ in the list, of plans or artifacts, select several entries from the one picked, for Ctrl+X to archive
or bring back them all; ↑/↓ or Esc go back to one. ←
and → in the plan fold and open its sections. Ctrl+B hides the list, or shows it with the focus in it, on a
narrower pane in place of the plan. Start typing and you write a comment on the selected line, just
under it; on several lines selected, it names them `@N-M`, lines N to M, followed by the quoted text of line N only. An `@N` of plan lines in the comment selects them all instead. Enter queues the comment with
the line's text, and it stays under the line until the agent answers by revising the plan or asking you
something. The agent can ask under Waiting on you or as `- [ ]` items in the plan's
`## Open questions` section. A line above the plan counts the unanswered questions of both kinds and
the open comments, and says how to build it; with several plans under review, it says how many first.

Comments on the plans under review go to the agent one at a time, across all of them, in the order you wrote
them, each naming its plan, so each change to a plan belongs to one comment. The comments wait their turn, `▶` under their lines,
and the next goes over only once the agent has marked the last one answered, when its turn ends, so it
reaches the agent with no pane open; a request that isn't about a line of the plan goes at once. The Plan tab shows the plan as it is, so the plan updates as the agent answers: every line
changed since the plan as it was before your first comment has a bar in the margin, its changed words on
green, and the lines removed show where they were, red and struck through: "Your 7 comments changed 9 lines".
A line that only moved isn't a change. While the input line has text, the plan holds still, so a comment is
written against the version you read, and the header says when a newer one waits; Enter, or emptying the
line, shows it, the selection following its line. Ctrl+Y marks the selected line reviewed, which drops its
mark, and moves on to the next one marked; Ctrl+Shift+Y, or `/review-all`, marks them all, so the plan as it
is becomes the starting point. The marks stay until you review them. Shift+← on a changed line folds its
change, drawing it without its changed words, and on a removed line folds the run into one line, "‹ 3 lines
removed ›"; Shift+← again folds the section, and Shift+→ opens the section first, then the change. Ctrl+O
folds or opens every change with the sections. A comment on a removed line goes to the agent at once, as a
request quoting it. Building while the plan holds a version the agent has changed since shows the latest
one first, its changes marked, for Enter to build it.

Ctrl+D, or `/comments`, shows what each comment changed, in place of the plan: each comment, newest first,
under the line it was on as you saw it, then what the agent changed for it: each line changed, its old text
dimmed above the new and the words that changed on red in the old and on green in the new; the lines added;
and the lines removed, dimmed and struck through. A comment still being answered or waiting its turn says
so. Every line there can be selected, as in the plan: a comment on one the plan has is a comment on the
plan, and on any other an ordinary request quoting it. Ctrl+D again shows the plan, the first line changed
selected. When the agent kept fewer than half of the lines it is a new plan rather than nearly every line
changed: the plan shows unmarked under "Rewritten after your comment", and the view of what each comment
changed folds the plan as it was before the rewrite under the comment, for → to open.

`/reject` saves the plan shown as `plans/<n>-<name>.rejected.md` and tells the agent not to implement it.
`/stash` sets the plan shown aside, whole, to come back to: it moves into the Later list as an idea, `Plan:` and
its title, then `reviewed` when every comment on it is answered and no line is left changed to review, else
`not reviewed`, and any words after the command on the next line, as a note. Its thoughts and comments go with
it, in a folder beside the idea's file, and the agent is told to stop work on it. In the Later tab, Ctrl+A on
it makes it the plan under review again, in this session or another of the repo: a reviewed plan with
nothing marked, ready to build; its comments never answered go to the agent again. It comes back beside any
other plans under review, named for its title.
A decided plan keeps its comments and what each changed, as `plans/<n>-<name>.rejected.rounds.json` or `.approved.rounds.json`, and Ctrl+D
shows them there too; the comments still waiting their turn go to the agent ahead of the decision.
Type `/build`, or press Ctrl+A and Enter, to build the plan shown: words after the command go to the
agent with the approval, and `/approve`, its old name, still works. The pane renames the plan to `plans/<n>-<name>.approved.md`, numbered within the project so
no decided plan replaces another, and every session of the project lists it, tells the agent to implement it, handing the work off to a subagent so
it stays free for your requests, and shows the status again, or the next plan under review. The
session's plans are listed beside the plan, under a `+ New plan` row and the session's drafts (`✎`), the one
those under review first (`●`), then the decided ones, newest first, each name wrapped to show in full; ← moves to the
list, and a click, → or Enter opens one. On a
pane too narrow for the list beside, ← or a click on ◀ shows it in place of the plan. A paragraph or list item
wrapped over several lines of the file shows, and is selected and quoted, as one line.

Enter or → on `+ New plan`, or `/new-plan` anywhere, opens a draft in a small editor: a page to write thoughts for a plan
on before the agent makes one of them. Typing goes in at the caret; ←→ move it a character, Ctrl+←→ or
Alt+←→ a word, ↑↓ a row as drawn, Home and End to the ends of the row, PgUp and PgDn a page, and a click
puts it where it lands. Backspace and Delete join lines at their ends, Ctrl+W deletes a word and Ctrl+K the
rest of the line. Lines wrap at spaces to the pane, every line but the caret's is shown as Markdown, and
the caret's shows its source, styled, its marks dimmed. Enter on a list item starts the next one, numbered
on, and on an empty item ends the list; Tab and Shift+Tab indent and outdent an item; Enter after a
paragraph leaves a blank line, so the next one is a paragraph of its own. Every change is saved at once
to `plan.draft.<n>` in the session's folder, written once there is text in it, so a draft left empty leaves nothing
behind. Esc leaves the text for the input line, where the draft's commands are typed, and Enter goes back
into it. There is no undo. Ctrl+A and Enter, or `/ready`, hand
it to the agent, which writes a plan for review from it. The Plan tab then shows the plan being written
(`◌` in the list): the thoughts, until the agent's plan takes their place. The draft is kept as the plan's thoughts, in
`plans/draft-<n>.thoughts` in the project's folder, which the agent renames to `<name>.thoughts` once it names the plan,
and moves with the plan when it is decided; each draft handed over has its own. Ctrl+G or `/thoughts` shows a
plan's thoughts in its place, and again goes back. `/discard` deletes the draft; `/stash` moves it into the
Later list, below.

The Later tab holds ideas put off for later in the session's repo, the same list in every session of it,
whichever agent runs it. It is edited as a draft is, saved as you type, but shown as a bullet list: Enter
starts the next idea, and Tab makes a line a detail of the idea above, indented under it. The tab opens with
every idea's details folded, so it reads one line per idea, ▶ and how many lines are folded in the right
margin: Shift+← on an idea or any of its details folds them, Shift+→ opens them, ▼ in the margin, and Ctrl+O
opens every idea, or folds them all. ↑↓ step over folded details, Enter at a folded idea starts the next one
after them, and an edit that would change one opens the idea instead. Which ideas are open is kept in an `unfolded`
file beside them, so every session of the repo opens the list as it was left; an idea given its first detail
while the pane runs stays open. Underneath, each
idea is a plain-text file of its own in `later/` in the folder of the repo's project, its first line the idea: an edit rewrites only that idea's file, so one the agent
adds meanwhile, as the instructions tell it to when you put something off, is never overwritten, and shows
as soon as it is written. Ctrl+R or Esc moves to the input line, where a line goes to the agent as a request
or runs as a command, such as `/drop`, and Ctrl+R, or Enter on an empty line, goes back into the list.
Emptying an idea's line, or `/drop`, moves its file to `dropped/`. Ctrl+A moves the
idea at the caret into a new draft in the Plan tab, and `/discard` there puts it back; on a plan set aside
with `/stash`, it makes it the plan under review again. The first time the
pane opens a Claude Code session, the drafts an older pitwall stashed in the project's `plan-drafts/` move
into the list.

The top line holds four tabs, Status, Plan, Changes and Later, the one shown underlined, each with how many
things wait in it: questions in the status, open questions in the plan, comments on the changes.
Ctrl+T moves to the next tab, round from the last, and Ctrl+Shift+T to the one before; a click on a tab, or `/status`, `/plan`, `/changes` or
`/later`, goes straight to it. So does Alt with the tab's underlined letter, from anywhere, even while typing: Alt+S Status,
Alt+R Replies, Alt+P Plan, Alt+A Artifacts, Alt+C Changes, Alt+L Later and Alt+K the agent's tab; the letter of the tab
shown goes back to the tab before. Ctrl+Shift with the letter does the same where the terminal tells it from Ctrl, and on a
Mac Alt needs the terminal to send Option as Meta. Until you have jumped five times, reaching a tab the slow way, with
Ctrl+T, a click or Esc, shows its jump in the footer for a few seconds. In select mode, ↑ from the first line selects the tabs: ←→ show
the one before or after, and ↓ or Enter go back to its lines. The Plan tab is there even before there is a plan. Typing `/` lists the commands that apply, as in Claude Code: ↑/↓ choose, Tab completes, Enter
runs. After a command's name and a space, the list is its arguments, where it takes some from a
known list: the values of `/usage-view`, `/usage-place`, `/project-place` and `/notify`, the value
in effect marked current; `/scope`'s scopes; the revisions `/base` and `/source` offer; and
`--resume` after `/agent claude` or `/agent kimi`, once a `-` is typed. The argument the command
would take without one is chosen first, so Enter does what it did before the list. `/help` and `/shortcuts`, in the status view too, show what the pane does and its keys in a box
that any key closes.

## Artifacts

An artifact is a document the agent keeps current as it works, which you go through over time rather
than approve once: a merge or release plan, a migration checklist, a runbook. The agent writes it to
`artifacts/<name>.md` in the project's folder, and the Artifacts tab appears once the project
has one. It lists the project's artifacts, the session's own first, each the one changed last first, as the Plan tab lists plans,
and shows the one picked. Lines the agent changed since you last reviewed it carry the changed-line bar,
and the line above counts them. Ctrl+Y on a marked line marks its hunk reviewed, the run of changed
lines it is in, and selects the next hunk; the other hunks stay marked. Alt+Y, Ctrl+Shift+Y or
`/review-all` marks the whole artifact reviewed as it is; one you haven't reviewed yet counts as reviewed
when you first leave it. The pane keeps each version it sees, in `<name>.versions/`, and Ctrl+D steps
back through them.

Select a line and type to comment on it: the comment reaches the agent as `@artifact-comment <name> <n>:`,
one at a time, the next once the agent has marked the last answered in `<name>.answered`, as with comments on
a plan. Space ticks or unticks the box of a `- [ ]` line, in the file itself; on several lines selected, it
ticks every box among them, or unticks them all when all are ticked. Ctrl+X in the list, or
`/archive`, moves the artifact picked to `archive/`, listed under an Archived row at the end of the list;
Ctrl+X on it brings it back. A Google Doc's tabs are archived and brought back together, from the Doc's
row or any of its tabs, and an archived Doc is no longer synced.

### Google Docs

`/gdoc <the Doc's address>` opens a Google Doc as an artifact, `artifacts/gdoc-<title>.md`, marked `G`
in the list. A Doc of several tabs opens as an artifact a tab, `gdoc-<title>--<tab>.md`, a tab inside
another `gdoc-<title>--<tab>--<inner tab>.md`, and the list shows the Doc as one entry: its title, how
many tabs, and whether any has lines changed or failed to sync. → and ← on it show and hide its tabs
under it, and Enter opens the first; the Doc opens unfolded on the tab the address names. You comment on
an artifact's lines as on any artifact, and the agent answers by editing the Markdown, which the pane
writes back to the Doc, into the artifact's tab:

- In **edit** mode, the default for a Doc you own, each paragraph the agent changed is replaced in the
  Doc, keeping its heading or list style. Formatting inside a rewritten paragraph comes from the
  Markdown: bold, italics, links and underline, which the artifact marks as `<u>…</u>`, are kept;
  anything else Markdown can't hold is lost. Paragraphs the
  agent didn't touch, and other people's comments and suggestions, are left alone.
- In **propose** mode, the default for someone else's Doc, the Doc's text is left alone: each change is
  posted as a comment on the old text, "Proposed: …", for the Doc's owner to make. Google's API can't
  create suggestions. `/gdoc-mode edit` or `/gdoc-mode propose` switches; switching to edit writes the
  pending proposals and resolves their comments.

Other people's edits come into the artifact as new versions, marked as the agent's are. The pane reads
the Doc's revision every 5 seconds while it shows the Doc and every minute otherwise; `/gdoc` alone reads
it at once. When someone else changed a paragraph the agent changed too, the pane writes nothing for it
and hands the agent both versions to resolve. The line above the Doc says its mode, who edited it last,
the proposals pending and what went wrong at the last look; `/gdoc-comments` shows the comments left on
the Doc, which aren't handed to the agent.

The pane builds each tab's Markdown from the Docs API itself: headings, the title as `#` and the subtitle
as `##`, bulleted, numbered and checklist items, bold, italics, underline and links. Tables, images and
drawings are left out of the artifact, and stay in the Doc, since only the paragraphs changed are written
back. When the Doc changes, the pane reads all its tabs at once and writes only the artifacts whose text
changed. A tab added to the Doc gets an artifact, a renamed one keeps its own, and a deleted one's
artifact is archived. A tab whose artifact you archived isn't recreated; `/gdoc` on its link does.
The mode and the comments are the Doc's, for all its tabs.

Beside the artifact, `<name>.gdoc` keeps the Doc's and the tab's id, the revision, mode and comments,
and `<name>.gdoc-base` the tab's Markdown as last read. The sign-in is kept in `~/.config/pitwall/google.json`, mode 0600, outside the
state dir that `pitwall sync` shares.

Pitwall signs in through an OAuth client of your own Google Cloud project. To make one, once:

1. In the [Google Cloud console](https://console.cloud.google.com/), create a project.
2. Under *APIs & Services → Library*, enable the **Google Docs API** and the **Google Drive API**.
3. Under *Google Auth Platform → Branding*, fill in the app's name and your email, and choose **External**
   for the audience.
4. Under *Audience*, press **Publish app** so that it is **In production**. Don't send it for
   verification. Left *In testing*, the sign-in would expire every 7 days.
5. Under *Clients*, create a client of type **Desktop app**, and keep its client ID and secret.

Then run `pitwall gdoc login`. It asks for the ID and secret the first time, and prints an address to
sign in at. Google warns that the app isn't verified: choose *Advanced*, then go on to it. The browser
comes back to `127.0.0.1:47615`, where `pitwall gdoc login` waits. Over SSH, forward that port first with
`ssh -L 47615:127.0.0.1:47615 <host>`, or paste the address of the page that won't load into
`pitwall gdoc login`.

## Widgets

A widget is a shell script the agent writes to `widgets/<name>.sh` in the session's folder, to show
how background work is going, such as a copy's progress read from its log. The pane runs each widget
and shows its latest output in the Widgets tab, Alt+W, which appears once the session has one: a box
each, in a grid as wide as the pane allows. ←→↑↓ move between boxes by where they sit, Enter opens one
full size, with its lines selectable, and Esc goes back. Shift+↑↓ make the box picked a line
shorter or taller, from 3 lines to the pane's height, and Shift+→ gives it the grid's whole width,
Shift+← its share back; the size is kept in `widgets/sizes.json`, over what the script asks for, until
`/widget-size-reset`. Typing on a box, or on a line of an opened
one, sends the agent `@widget <name>:` with what you typed.

A script runs with `/bin/sh`, or what its `#!` line names, in the directory the session works in. Its
settings are lines anywhere in it, `#widget <key> <value>`, the last of a key counting:

- `title <text>`; `every <duration>`, how often it runs while you can see it, 5s by default and 1s at
  the shortest. Hidden, it runs at the longer of a minute and that, or at `hidden-every`, and at once
  when it comes into view.
- `timeout <duration>`, up to a minute; by default a run may take its interval, 10 seconds at most.
  A run past it is stopped, and the box says so. Output past 64 kB is cut. A non-zero exit shows in
  red in the box's title. Its colours are kept.
- `progress <regex>`, a percentage or `n/total` from the last match, its first group if it has one,
  drawn along the box's title; `chart <regex>`, a number from each run, drawn as a sparkline of the
  last 120. `chart:<name> <regex>` adds a series of that name. A `{chart}` or `{chart:<name>}` in a
  line of the output puts that sparkline there, filling what the line leaves of the box's width, or
  `{chart:<name>:<width>}` columns; a series no line places gets a line of its own at the bottom.
  A widget opened full size with Enter draws its charts the same way, filling the width the pane
  gives its output.
- `done-when <regex>` marks the widget done, stops it and notifies you; `notify-when <regex>`
  notifies you each time the output starts matching; `tell-agent-when <regex>` sends the agent
  `@widget <name>:` with the output's last lines instead, so it can act.
- `size wide` takes the grid's whole width, `height <lines>` the box's height, 6 by default; Shift+arrows in the grid change both.
- `step <text>` names the step the widget belongs to, as a step's line ending ` ⧉ <name>` does: the
  Status tab then shows one dimmed line under that step, the widget's progress, or the first line of
  its output when it has none, and runs it at its interval while the Status tab is shown. Enter on the
  step opens the Widgets tab on that widget.

## Requests during a turn, and a pause

With the `pitwall-inbox` plugin, a request typed while the agent works reaches it with the result
of its next tool call, not only when the turn ends, and the chat shows it under that tool call's
result. A long tool call, such as a test suite, still holds it until the call ends.

`/pause` asks the agent to stop after the tool call it is running, and the pane's top line says so;
the line turns to `Paused` once it has stopped. Ask what you like meanwhile, then `/resume` lets it
carry on with the current step. Before it has stopped, `/resume` cancels the pause.

## Browsing a disk with garage

`garage [--session <session id>] [<folder>]` shows what takes the space in a folder, the home folder
by default, as ncdu does, and sends what you want done with it to an agent session. It counts the
blocks in use on the folder's disk alone, so other disks and network mounts under it aren't entered,
and a file with several hard links once. The scan is kept in `~/.local/state/garage/scans`, so the
folder opens at once next time; the header says how old it is, and `r` scans the folder shown again.

Each row is an entry of the folder, biggest first: its size, a bar against the biggest, its share of
the folder, how long ago anything in it last changed, and its name, `/` after a folder. `j`/`k` or
↑/↓ move, `l`, → or Enter open a folder, `h` or ← go back out, and Tab sorts by name, then oldest
first, then by size again. Space marks entries, and `c` opens a comment box for those marked, or the
one chosen: Enter queues it for the session as a request, `@disk` and the comment, then a line for
each entry with its path, size, kind and last change. The entries commented on carry a `•`, kept in
`comments.jsonl` beside the scans. `d`, Backspace (the Mac's Delete) or forward delete deletes them
instead, for good, once `y` answers `Delete 3 entries, 1.2 GB? y/n`; any other key keeps them. A
folder with another disk mounted inside isn't deleted. Each deletion is logged in `deleted.log`, and on
macOS `T` thins Time Machine's local snapshots, which hold deleted files' space for up to a day.

With no `--session`, comments go to the session the pane would follow there: the agent in another
pane of the Rex tab or tmux window, else the session whose status was written last. The header names
it, `s` picks another from the sessions with a status, and with none found `c` asks for one first.

## Resuming after a usage limit

A Claude Code session that runs out of its usage limit with a step still in progress picks its work
up again by itself, two minutes after the limit resets. The gate notices the stop: Claude Code's
`StopFailure` hook on a `rate_limit` error or the limit's message, that error at the end of the transcript, or a
window in the rate limits at 100%. It then records the wait in `resume.json` in the session's folder
and starts a one-shot timer (`systemd-run --user` on Linux, a launchd agent on macOS) that runs
`pitwall resume-fire <session id>`. Whichever of the timer and the pane comes first queues one
request in the inbox: "Your usage limit has reset: carry on with the current step."

Meanwhile the pane's top line reads `Usage limit · resumes 06:32 (in 3h12m)`, and the current step
shows as waiting for the limit to reset. Nothing is queued if you typed a request since the stop or
no step is left in progress. `/resume-off` keeps the session waiting for you instead.

## Usage with Rex

In [Rex](https://www.superlogical.com/rex), `rex/claude-with-pitwall.lua` defines an action
that starts Claude Code in the focused pane and opens its pitwall pane to the right. If the
pane already runs a session, for example after you closed its pitwall pane, it only reopens
the pitwall pane. Load it in `~/.config/rex/init.lua`, bind a key, and run
`rex config reload`:

```lua
dofile(os.getenv("HOME") .. "/.local/share/pitwall/rex/claude-with-pitwall.lua")

rex.bind("cmd+u", "claude_with_pitwall")
```

![Cmd+U in Rex starts Claude Code with its pitwall pane; a request typed into the pane becomes a step](demo/rex.gif)

<sub>A real Claude Code session in Rex, played at 3× speed.</sub>

## Kimi Code

Kimi Code has no plugin like `pitwall-inbox`, so its hooks do what they can in its place:

- A request typed while Kimi works reaches it with the result of its next status write, not of
  every tool call, or when the turn ends. Kimi's TUI doesn't show either: the request is in the
  pane, and Kimi acts on it.
- A request typed while Kimi is idle waits for its next turn: nothing can wake an idle Kimi session.
- `/pause` denies every tool call Kimi makes until its turn ends, subagents' too.

A Kimi the pane started itself, with `pitwall kimi`, works as the Claude inside the pane does, in a
tab named Kimi: the pane pastes each request into Kimi's input and presses Enter, which also wakes an
idle Kimi. Kimi Code can't be started on a session id chosen beforehand, so the pane follows the
process until it opens its session, at its first prompt. A request typed in the pane before then
becomes that first prompt: once Kimi's input shows, empty, the pane pastes the requests waiting and
presses Enter, unless you have typed something there yourself. Until Kimi has a session, the footer
says so. `pitwall kimi --resume` runs `kimi --continue`, Kimi's own resume of the directory's
last session. Its start hook is told, in place of Claude's `--append-system-prompt`, that the pane is
there and types the requests. `/cd` and `/rename` are Claude Code's own commands, so a Kimi tab
doesn't offer them.

Before it works in a folder it hasn't been told to trust, the agent the pane started, Claude Code or
Kimi Code, asks whether to trust it. The pane doesn't answer that itself unless told to, and types no request while
the question shows: Claude Code's cursor starts on the choice that exits. The footer and Waiting on
you say the agent is asking. Answer it in the agent's tab (Ctrl+T), or type `/trust`: the pane moves
the agent's cursor to the choice that trusts the folder one arrow key at a time, waiting for the
cursor to move after each, and presses Enter only once it is there; if three keys don't get it
there, it stops and says so, with no Enter pressed. `/auto-trust home` has the pane do that by
itself whenever the agent asks in your home directory; `/auto-trust off`, the default, stops it.

Kimi Code's session files are undocumented, so pitwall reads them as Kimi Code 2.9.1 writes them,
and the tests run on a session recorded from that version.

## Other agents

The viewer and the file format don't depend on the agent. Each agent needs a small adapter
for the end-of-turn check and for waking an idle session with a request.

| Agent | Status | End-of-turn check | Wakes an idle session |
| --- | --- | --- | --- |
| Claude Code | works | Stop hook | `pitwall-inbox` plugin |
| Kimi Code | works, 2.9.0 and newer | Stop hook | when the pane started it, by pasting the request into its input |
| [pi](https://github.com/earendil-works/pi) | works, 1.10.0 | extension on `agent_before_settle` | the extension sends the request as a message |
| [opencode](https://github.com/anomalyco/opencode) | after pi | no hook can stop a turn ending; the plugin re-prompts the agent on `session.idle` | plugin on `session.idle` |
| Codex | after opencode | Stop hook | no way yet |

## Files

- `pitwall <session id>` is the viewer. It shows
  `status.md` in the session's folder and folds finished steps into one line, and three or more finished substeps in a row too; click
  a fold line to open it and any of its steps to fold it again, or press Ctrl+O for all of them.
  The right margin marks a fold line with ▶ and an opened fold with ▼, and shows beside each step
  how long it took or has run so far, such as `3m`. The status file has no times, so the viewer
  times a step from when it first sees it current and keeps the times in `times` in the session's folder. When `/clear` or
  `/resume` moves the running Claude Code to another session, the viewer shows that session's
  status instead. It gives its pane the session's title, the one Claude Code generates or
  `/rename` sets. A dot after the Claude tab's name says whether Claude is working (yellow), waiting
  on a dialog such as a permission prompt (magenta), or idle (dim), so a line you queued during a long
  turn doesn't look lost; a pane following a Claude elsewhere, with no Claude tab, says it in the
  footer. How long ago the status changed, such as `3m ago`, ends the tabs' line, before the rate
  limits, and gives way first when the line has no room. It
  scrolls with the mouse wheel and PgUp/PgDn. A line you type is appended
  to `inbox` in the session's folder. It is typed in a rounded box titled with where Enter sends it, `Claude`,
  `Command`, `Comment on @N` or `Answer: …`, and its first column says what kind of text it is: `❯`
  a request, `@` a comment on a line, `?` an answer. The text wraps between words; Shift+Enter or
  Alt+Enter starts a new line, which the inbox holds indented by two spaces under the request's
  first. The box grows to a third of the pane, then scrolls, `↑ N more` on its border. A paste
  over five lines or 500 characters goes in as `[Pasted text #N +L lines]`, kept in
  `pastes/` in the session's folder, which Backspace removes whole and the request is sent with in full.
  Under 40 columns the box drops its sides. ←/→ move the cursor, Alt+←/→ by word, Home/End or
  Ctrl+A/Ctrl+E to a row's ends, ↑/↓ between the rows and, from the first or last, bring back
  earlier lines, and a half-typed line survives closing the pane. The footer says
  `@N names an item`; typing `@` labels the goal, the questions under Waiting
  on you and the steps on screen `@1`, `@2`… in blue, and holds the status still until the `@` is sent
  or deleted, so the labels don't move. `@3` in a line you send reaches Claude followed by item
  3's text, so it still means that item after the status changes, and until Claude answers,
  the pane shows what you said about it in cyan under item 3, with a ✓ in the right margin once
  Claude has it; the footer counts the requests Claude hasn't seen yet. A request that does no
  more than pick an option, such as a bare `@3` of an option or one sent from the answer box,
  shows as that option alone, underlined, in the request's colour and with its mark. If the item
  has left the plan by then, the line shows below the plan with the item's text quoted. Ctrl+V pastes the clipboard's
  image as `[Image #1]`, saved as `images/1.png` in the session's folder, and the sent line carries the
  file's path so Claude can read it. The viewer reads the clipboard the same way Claude Code
  does: `osascript` on macOS, `wl-paste` on Wayland or `xclip` on X11. A terminal that pastes an
  image as the path of a file it saved, as Rex does, gets `[Image #1]` for that path too. It
  takes the mouse to read the wheel, so hold Shift while dragging to select and copy text, as
  in most terminals. When `@N` right before the cursor names a question, a box above the line
  shows it with its options, if it has any: ↑/↓ choose one, and Enter sends the line with it after the `@N`, so it
  shows under the question like any request about it. Typing on instead gives an answer of your
  own, and Esc hides the box until you edit the line. `@N` of an option opens the same box with
  that option chosen: a comment typed after it stays with it, and ↑/↓ turn the `@N` into another
  option's. When something waits on you, the footer
  also says `Tab answers`: Tab types `@N` of the first question, and Tab or Shift+Tab right
  after it moves to the next or previous one.
- A step the agent has handed over to a subagent ends with ` → <name>`. The subagent keeps its own steps
  in `agents/<name>.md` in the session's folder, and the pane shows them under the step, live, with a dim line
  saying how long ago the subagent last wrote them; the step is ticked when all of them are. Such a step
  is the subagent's, so it can be current beside the agent's own and other subagents'.
- `pitwall start` is a SessionStart hook. It gives every new interactive session (not
  `claude -p`, not a resumed one) a starter status file and tells the agent to keep it updated, so you can
  type requests into the pane before the agent's first reply.
- `pitwall gate` is a Stop hook. Once a session has a status file, the hook blocks the
  end of a turn when:
  - the turn did more than read files and the status file wasn't rewritten after the turn's last non-reading tool call;
  - requests are waiting in the inbox: the hook hands them to the agent itself and moves them to
    `delivered` in the session's folder, even while the plugin runs, since the plugin delivers only between the
    agent's turns and back-to-back turns can put that off. The chat shows these as a Stop hook
    message rather than as typed;
  - nothing will deliver requests (neither the plugin nor `pitwall inbox-wait` is running);
  - the steps contradict themselves: more than one top-level step of the agent's own is `[>]` or `[~]`, a step
    isn't `[x]` although all its substeps are (for a `[ ]` step, that it is started but not marked
    current), or a step is `[x]` while a substep is still `[>]` or `[~]`. The viewer
    marks such steps with a red `!` and shows their substeps.

  It is also a PreToolUse hook: once requests are delivered, it denies every tool call but a read
  or a write under pitwall's state dir until the status file is rewritten after them, so the pane shows
  answered questions gone before the agent acts on them. A Claude Code subagent's calls pass, as it
  can't write the status file.

  And it is a PostToolUse hook on Write and Edit: when the status file, or a subagent's file in
  `agents/`, has just been written with steps that contradict themselves, it tells the agent at once,
  so a `!` doesn't stay in the pane until the turn ends.

  The plugin holds a subagent handed a step to its file in `agents/` in the session's folder in the same way: it
  can't end while the file is missing or behind its work, its steps contradict themselves, or a step
  is still `[>]`.
- `plugin/` is the `pitwall-inbox` plugin. It hands what you type in the pane to the session
  as a prompt the moment the agent's turn ends, even while a background agent runs. It draws each write or edit of a status file in the chat as one line, `● Status
  1/3 ◼ Build it › Write the code`: top-level steps done out of the total, then the current step
  with its parent steps, in place of the diff, which ctrl+o shows.
- `request-view-plugin/` is the `pitwall-request-view` plugin. It draws a request the inbox
  plugin delivers as you typed it, without the line `The user queued these requests in the pitwall
  pane:` and the image paths it carries to Claude. Under it, dimmed, each `@N` in the request is
  followed by the item text Claude received for it, so you can see what Claude took the `@N` to
  mean, in ctrl+o too. It is a plugin of its own
  because Claude Code doesn't run a plugin's hooks on the rows of the prompts that plugin submits.
- `pitwall sync` commits the state dir's Later lists, plans, artifacts and settings, merges the
  remote's changes with this machine's and pushes; see
  [Sharing Later lists, plans and artifacts between machines](#sharing-later-lists-plans-and-artifacts-between-machines).
- `pitwall inbox-wait <session id>` does the same without the plugin: it exits as soon as the
  inbox has something in it, printing the requests. Run as a background command, its exit
  wakes the session.
- `pitwall queue [--session <session id>] <file>:<line>[-<line>]` queues the comment on its stdin,
  on those lines of the file, as a comment typed on them in the Changes tab:
  `@file <path>:<line> ("the line") …`, the path shown from the directory the session started in.
  `--old` marks lines of a diff's old side, `--range <base>..<source>` names the revisions a diff
  compares, and `--line-text` gives the first line as the editor shows it, else it is read from the
  file. On a plan under review or an artifact, the comment joins its comments as one typed in the
  Plan or Artifacts tab, for the session that owns it to get in its turn; while
  that session runs, `--session` isn't needed, and once it has ended, the session given takes it
  over. A line the pane gives no comment, such as a blank one, takes none.
- A front end not written in Go, such as a page in another editor, draws the pane's tabs from
  commands that print JSON, and acts through commands as a request typed in the pane does. Each
  takes `--session <session id>`, else the session it runs in, and the JSON has `[]` for none:
  - `pitwall sessions --json [--all]`: the directory's sessions, newest first:
    `[{id, agent, title, goal, lastActive, live, resumable, stepsDone, stepCount, questionCount}]`.
  - `pitwall status --json [--open <fold key>]…`: `{sessionId, statusFile, progress, contradictions,
    questions: [{text, options}], lines, queued}`. `lines` are the Status tab's, in order:
    `{kind, text, number, state, contradicted, foldKey, marginNote, subagent, subagentFileWritten}`,
    `kind` one of `goal`, `blank`, `waitingHeading`, `question`, `option`, `step`, `fold` and
    `subagent`, `text` with its indent and mark, and `number` the `@N` that names it, none on a
    line that isn't an item. A fold's `foldKey` is the text of its first step; `--open` with it
    shows the fold's steps, each then numbered. `queued` are the requests the agent hasn't been
    given yet.
  - `pitwall replies --json`: `[{question, text, dismissed}]`, oldest first.
  - `pitwall plans --json`: the Plan tab's plans, those under review first:
    `[{name, file, title, text, owner, state, decidedNumber, openQuestions, thoughts,
    commentableLines, rounds, reviewedText, changesSinceReviewed}]`, `state` one of `under-review`,
    `approved` and `rejected`. `commentableLines` are the lines that take a comment, of a plan under
    review only: `{lineNumber, lastLineNumber, text, number}`, the lines of `text` it spans, from 1,
    more than one for a wrapped paragraph, and its `@N`. `rounds` are the comments, `{number,
    comment, line, state, written, handedOver, answered, textWhenHandedOver, textWhenAnswered}`,
    `state` one of `waiting`, `answering` and `answered`. `reviewedText` is the plan as last
    reviewed, and `changesSinceReviewed` each line changed since, `{kind, old, new, lineNumber}`:
    `kind` one of `added`, `removed` and `changed`, `lineNumber` its line in `text`, or for a
    removed line the line it was after, 0 at the top.
  - `pitwall artifacts --json [--versions]`: the same for each artifact, archived ones last, with
    `archived` and `versions: [{time, text}]`, `text` only with `--versions`; an archived one has
    no `commentableLines`.
  - `pitwall changes --json [--scope since_review|uncommitted|commits|branch]`: `{scope,
    sessionWorkingDirectory, hiddenRepos, repos: [{root, startCommit, branchRange, files,
    commits}]}`. `files` are the scope's, each `{path, counts, base, source, reviewed, diff}`,
    `diff` from `base`, or `source`, to the file; `commits` are those made since the session
    started, `{hash, subject, files, diff}`, `diff` only in the commits scope. `branchRange` is what
    the branch scope compares, jj's revisions included: `{baseRef, baseCommit, missingRevision,
    source, sourceCommit, exact, chosen}`, `chosen` whether it differs from the defaults.
  - `pitwall revisions --json [--side base|source] <repo>`: what `/base`, or `/source`, offers in
    the repo, `[{name, label}]`: its branches, jj bookmarks, tags and recent commits, `label` saying
    which, or a commit's subject; for the source, the files on disk first, named `working-copy`.
  - `pitwall later --json`: the Later list of the directory's project, `[{file, title, text,
    stashedPlan}]`, `stashedPlan` the file of a plan set aside in it.
  - `pitwall queue [--open <fold key>]…`, with no lines named, queues the request on its stdin, each
    `@N` numbered as `status --json` numbers them with the same folds opened.
  - `pitwall plan approve|reject|stash [--note <text>] <name>` decides or stashes a plan under
    review, as `/build`, `/reject` and `/stash` do; a stashed plan goes in the Later list of the
    directory's project.
  - `pitwall replies dismiss <question>` dismisses a reply, and `pitwall later add` adds the idea on
    its stdin to the directory's Later list.
  - `pitwall range [--default] [--base <revision>] [--source <revision>] [--exact|--fork] [--swap]
    <repo>` changes the branch scope's range in the repo, which the pane shows too, as `/base`,
    `/source`, `/scope branch exact|default` and Ctrl+R in their menu do: `--default` first goes
    back to the defaults, `--exact` compares the two ends and `--fork` from where the source forked,
    and `--swap`, last, swaps the base and the source.

[`docs/how-it-works.md`](docs/how-it-works.md) explains how the parts fit together and how the viewer lays
out and draws the pane.

## Tests

The viewer's tests are in two tiers.

The Go tests run after every change. They drive the viewer's model as a terminal would, keys decoded
from the bytes an xterm sends, and read the screen off the frame it draws, without a terminal; a test
moves the pane's clock on rather than wait. They take under ten seconds; with the Go packages' unit
tests, the changes package's slowest, a run takes about twelve:

```sh
go test ./...
```

The pi extension's tests run it against a stub `pitwall`, and `tests/test_pi.py` runs the real pi
against a fake model it serves, so it needs no sign-in; it is skipped without pi on the PATH:

```sh
node --test pi/pitwall.test.ts
```

`tests/test_viewer.py` runs the viewer inside tmux as an `xterm-256color` terminal, for what only a
real terminal shows: the wheel and drags as it reports them, the cursor, the window title,
hyperlinks, an exit when the terminal closes, rebuilds on `/update` and SIGUSR1, and the commands
the viewer runs, such as `osascript` and the clipboard tools. `tests/test_gate.py` tests the hooks.
They build the binary with Go and need tmux, and spread over one worker per core they take about ten
seconds. Run them once a feature is done, before its last commit:

```sh
uv run --no-project --with pytest --with pytest-xdist pytest tests -n auto
```

`plugin/hooks/*.test.tsx` and `request-view-plugin/hooks/*.test.tsx` test the plugins' drawing:

```sh
claude plugin test plugin
claude plugin test request-view-plugin
```

`task test` runs the Go tests, pi's extension's tests and the pytest suites as CI runs them, and
`task doctor` says which of the tools they need are missing.

## Releasing

Releases are tags `vX.Y.Z` on `main`, built and published by CI on basilisk and a macOS runner, from
the tasks in [`Taskfile.yml`](Taskfile.yml), which run on Linux and macOS alike. Until the repo has a
macOS runner, which the repo variable `MACOS_RUNNER_ENABLED` says it has, releases go out by hand:
`task release:manual -- 0.4.28` on basilisk tests macOS on the Mac over `ssh mac`, and `task release`
refuses.

| Task | What it does |
|---|---|
| `task build:all -- 0.4.28` | cross-builds every target into `dist/`, packed as `pitwall_<version>_<os>_<arch>.tar.gz`, with `checksums.txt`; the same tag builds the same bytes anywhere |
| `task release:notes` | drafts `dist/notes.md` from the commits since the last tag, grouped by their area, to edit |
| `task release -- 0.4.28` | checks the checkout, the version and the notes, tests and builds, then tags and pushes the tag, which CI publishes |
| `task release:watch` | follows the release's run in CI, and prints its URL once it's out |
| `task release:install-check -- 0.4.28` | installs the published release as a user would, and checks it and the tap's formula |
| `task release:manual -- 0.4.28` | does what CI does, from this machine, when CI can't run; `--untested macos` or `linux` releases without the other platform's tests, and the notes say so; `--to github,tap` publishes to only those channels |

A version must be higher than the last tag, and a minor bump when a commit since then starts
`Layout:` or `Setup:`. The scripts the tasks run are in [`scripts/release`](scripts/release), and the
Homebrew, AUR, npm and aqua packages they write from a release are in [`packaging`](packaging).

## Status file

```markdown
# Goal
One line.

# Waiting on you
- A question or decision for you
  - An option, nested under it

# Steps
- [x] Done
- [>] In progress (▶), or [~] paused while the session is idle (▷)
  - [ ] A substep
- [ ] Planned
```

## Supported systems

Checked on 8 December 2026: every test passes on macOS 27 and on Fedora 44. pitwall needs a Unix;
it doesn't build for Windows.
