# How pitwall works

pitwall has four parts that share one set of files under `~/.local/state/pitwall/` (`$XDG_STATE_HOME/pitwall/` when that is set):

- `pitwall` is the viewer, a Bubble Tea program that draws the status and takes what you type. It is one Go binary, built from `cmd/pitwall` and the packages in `internal/`, that also answers the hooks.
- `pitwall gate` is a Stop hook that keeps the status file current, for Claude Code and Kimi Code alike.
- `plugin/` (`pitwall-inbox`) and `pitwall inbox-wait` hand what you type to Claude. Kimi Code has no plugin, and the Stop hook does what it can in their place.
- `request-view-plugin/` (`pitwall-request-view`) draws a delivered request in the chat as you typed it.

## The files

Each project has a folder of its own, and each session a folder in its project's:
`<state dir>/<project>/<session id>/`. A project is named from the main worktree of the directory a
session starts in, which every worktree and jj workspace of the repo shares: its `origin`, normalised
(`git@github.com:team/app.git` and `https://github.com/team/app` are both `github.com-team-app`), else its
path under the home, `home-Work-notes`, or its whole path with each `/` as `-`. `internal/state` names
them: `ProjectName()`, `FindCheckout()`, `SessionDir()`, which finds a session's folder by its id, and
`SessionFile()`, which gives a session's file by its name, `inbox` in the session's folder, or
`<id>.inbox` in a state dir from before session folders. The SessionStart hook, `pitwall start`, makes the session's folder and names it to the agent.

| File | Written by | Holds |
| --- | --- | --- |
| `<project>/project.json` | hook, migrate | The remote or path the project is named from, and its checkouts on each machine; the pane shows the first |
| `<project>/moved-to` | `pitwall project move` | All a project moved into another keeps: the other's name, which `state.ProjectDir()` follows; its session folders leave links |
| `<project>/plans/<name>.md` | the agent | A plan under review, in Markdown; it shows in its own session's Plan tab, in place of the status |
| `<project>/plans/<n>-<name>.approved.md`, `.rejected.md` | viewer | A plan once decided, numbered within the project so none replaces another; every session's Plan tab lists the project's, its own first |
| `<project>/plans/<name>.owner` | gate, plugin | The session that wrote the plan, whose agent its comments go to; it follows the plan when decided |
| `<project>/plans/<name>.rounds.json` | viewer | The comments on the plan: each comment, the line it is on, and the plan's text when it was handed to the agent and when the agent marked it answered; and the plan as the user has reviewed it, the lines changed since marked. Moves with the decided plan |
| `<project>/plans/<name>.answered` | the agent | The numbers of the plan's comments the agent has answered, one per line, for the next to be handed over |
| `<project>/plans/<name>.thoughts` | viewer | The draft the plan was made from |
| `<project>/artifacts/<name>.md` | the agent | An artifact, with `<name>.owner`, `.rounds.json`, `.answered`, `.reviewed` and `.versions/` beside it; `archive/` holds those archived |
| `<project>/later/` | viewer, the agent | The Later list: an idea a file |
| `<session>/status.md` | the agent | The status: `# Goal`, `# Waiting on you`, `# Steps` |
| `<session>/start-dir` | hook | The directory the session started in, which named its project |
| `<session>/agents/<name>.md` | a subagent | The steps of a step handed over to the subagent `<name>`, in the status file's format; only that subagent writes it |
| `<session>/inbox` | viewer, `pitwall queue` | Requests you sent that the agent hasn't been given yet, one per line, with each `@N` already followed by its item's text |
| `<session>/delivered` | plugin or waiter | Requests handed to the agent, shown dimmed until it next rewrites the status; the viewer then deletes the file |
| `<session>/history` | viewer | What you sent, as typed, for ↑/↓ |
| `<session>/draft` | viewer | A half-typed line, saved on every key |
| `<session>/images/N.png`, `<session>/pastes/N.txt` | viewer | Pasted images and long pastes; a request carries them |
| `<session>/ratelimits.json` | `pitwall statusline` | Claude Code's rate limits as its status line was last given them, and when, for the pane |
| `<session>/resume.json` | `pitwall gate` | The usage limit the session stopped on and when it resets; removed once the request that resumes it is queued |
| `<session>/times` | viewer | When each step was first seen current and finished, for the durations in the right margin |
| `<session>/plan.draft.<n>` | viewer | A draft for a plan, until `/ready` hands it over as the thoughts of a plan |
| `<session>/replies.md` | the agent | Replies to questions asked in the pane, each a `## ` question line and the reply under it, newest last |
| `<session>/replies.dismissed` | viewer | The questions of the replies dismissed, one per line |
| `<session>/pause` | viewer | Asks the agent to stop after the tool call it is running; `/pause` writes it, and `/resume` cancels it |
| `<session>/paused` | plugin or viewer | The pause took effect: the plugin renames `pause` to it as it ends the turn, the viewer when the turn ended without a tool call; `/resume` deletes it and queues a request to carry on |
| `<session>/waiter.pid` | plugin or waiter | The pid of whatever delivers the inbox, so the hook knows something will |
| `<session>/move-offer-answers`, `<session>/previous-project` | viewer, hook | The answers to the pane's offers to move the session into a repo's project, and the project a checkout's origin named before it changed |
| `settings.json` | viewer | The choices every pane shares, such as where a tab shows its list, how the rate limits show and where the project does; it syncs |
| `settings.local.json` | `pitwall sync settings off` | Those choices on a machine that keeps them to itself; it never syncs |
| `.gitignore` | `pitwall sync` | What of the state dir syncs; everything else is ignored |
| `.git/pitwall-last-sync.json` | `pitwall sync` | When the last sync succeeded, and when the last one failed and why, for the Later tab's footer and `/settings` |

A state dir laid out as before session folders, every file named `<session id>.<suffix>` side by
side, keeps working until `pitwall migrate` moves it, with every pane and session stopped.

## Moving sessions and projects

A session that started outside a repo and then changes files in one is offered, once per repo, a move
into that repo's project: `offerToMove()` puts the offer above the view, and `/accept-move` runs
`projects.MoveSession()`, which moves its folder, leaving a link where it was, and the plans and artifacts
it owns, then queues a request naming their new paths. When `pitwall start` finds the session's checkout
listed in another project's `project.json` than its origin names now, it writes `previous-project`, and the
pane offers to move that project into this one; `/decline-move` drops the checkout from the other's record.
`pitwall project move <from> <to>`, and `/accept-move` there, run `projects.MoveProject()`: every plan, artifact,
idea and session folder moves, under `-2`, `-3` and so on when its name is taken, decided plans taking the
next numbers, oldest first, and ideas naming a path moved are rewritten.

## Syncing between machines

`internal/statesync` makes the state dir the working tree of a git repo, one branch, `main`, whose
`.gitignore` lets in only each project's `later/`, `plans/`, `artifacts/`, `project.json` and `moved-to`, and
`settings.json`. `pitwall sync`, `Sync()`, takes a `flock` on `.git/pitwall-sync.lock`, so a second run
leaves at once, and then:

1. commits whatever changed, rewriting `.gitignore` first so it matches the binary;
2. fetches `origin`; when that fails, it stops there, and the commits wait for the next sync;
3. pushes when the remote has nothing this machine lacks; otherwise
4. `Merge()`s this machine's changes since the commit both share with the remote's, in plumbing: it lists
   the three trees, settles each document, writes the result into a temporary index and makes it a
   commit whose only parent is the remote's, so the history stays linear, as a rebase would leave it;
5. checks that commit out with `git read-tree -m -u`, which refuses to overwrite a file a pane or an
   agent wrote since step 1, and moves `main` to it;
6. tells the owner of each plan or artifact it moved, through its inbox, and applies each project move
   another machine made, as its `moved-to` file says, with `projects.ApplyMovedTo()`;
7. pushes. A refused checkout, a push the remote moved on from and an applied project move each start
   it over, up to five times.

It runs git with hooks and commit signing off, and ssh in batch mode, so nothing waits on a prompt, and
records how it went in `.git/pitwall-last-sync.json`.

`Merge()` works on documents, not files. `documentOf()` groups a plan or artifact with what is kept
beside it under its name (`.owner`, `.rounds.json`, `.answered`, `.thoughts`, `.reviewed`, `.seen`,
`.versions/`; an archived artifact's are in `artifacts/`), and an idea with the plan stashed as it, in
`<idea>.plan/`. A document changed on one side takes that side's files; changed on both in different
files, it merges file by file. Where both changed one of its files differently: one side deleted it, and
the other side's whole document stays; both added it, and the remote's keeps the name while this
machine's moves to `freeStem()`; else this machine's stays and the remote's is filed under `freeStem()`.
`freeStem()` is `<name>-2`, `-3` and so on, free across the project's plans and artifacts, or within the
Later list's folder; for a decided plan, the project's next number. Files kept only to mark a document,
`.owner`, `.reviewed`, `.seen`, `.versions/` and `.answered`, never split one: `.answered` takes both
sides' lines, and the others this machine's. `project.json` merges each machine's checkouts, and
`settings.json` key by key. Last, `renumberDecidedPlans()` gives this machine's decided plans whose
number the remote's took the next numbers.

`state.ProjectDirOf()` follows `moved-to`, so a session whose folder is still in a project another
machine moved finds its plans and artifacts in the new one. `SettingsFile()` is `settings.json`, or
`settings.local.json` once `pitwall.syncSettings` is false in `.git/config`. `pitwall sync timer on` writes
`~/Library/LaunchAgents/pitwall.sync.plist` and bootstraps it, or writes the `pitwall-sync` service and
timer in `~/.config/systemd/user/` and enables the timer, both with the PATH of the shell that ran it.

`/settings` reads `statesync.ReadStatus()`, which parses `.git/config` for `origin`'s URL and
`pitwall.syncSettings`, looks for the timer's files and reads `.git/pitwall-last-sync.json`, without
running git, as it is drawn on every frame. Its sync lines run the pane's own binary, `pitwall sync`,
`pitwall sync timer on|off` or `pitwall sync settings on|off`, as a `tea.Cmd` once the frame is drawn;
the sync's `flock` keeps it from overlapping the timer's.

## Delivering a request

1. You type a line in the pane and press Enter. The viewer replaces each `@N` with `@N ("item text")`, so the reference still means the same item after the plan changes, and appends the line to `inbox` in the session's folder.
2. The `pitwall-inbox` plugin checks the inbox. Only between Claude's own turns, background agents running or not, does it rename the inbox to `inbox.taken`, submit its lines as a prompt, and append them to `delivered`. It finds the session's folder by listing the state dir's projects for one holding a folder named by the session's id. Renaming first means a line typed meanwhile goes into a fresh inbox instead of being lost.
3. Without the plugin, `pitwall inbox-wait`, run in the background, does the same: it waits until the inbox has something in it, prints it, and exits, which wakes the session.
4. Whenever a turn ends with requests in the inbox, `pitwall gate` hands them over itself, even with the plugin running. The plugin waits for Claude's turn to end, and a run of back-to-back turns, such as subagent reports arriving one after another, can put that off for long. The chat then shows them as a Stop hook message rather than as typed.

5. While Claude works, the plugin's `tool.call` hook takes the inbox after every tool call and hands its requests to Claude as context on that call's result, which Claude reads on its next step. The plugin keeps them by the call's `tool_use_id` and draws them under that call's result in the chat. With nothing queued, it leaves the result alone.

A comment on the plan under review takes a step more. `InputLine.Queue()` gives it to `Model.queuePlanComment()`, through `InputLine.QueuePlanComment`, rather than the inbox, which adds it to the plan's `.rounds.json` as the last comment, numbered on from every number there and in the plan's `.answered`, so a mark left for an earlier plan never answers it. `handover.Comments()` reads the answered marks: the comment being answered gets the plan's text as its `PlanAfter` once Claude has added its number, and with none being answered on any of the session's plans under review, the next comment waiting, the earliest written, gets the plan's text as its `PlanBefore` and goes to the inbox as `@plan-comment <name> <n>: ` and the comment. A plan no session owns becomes the session's then. It does the same for each artifact the session owns, or takes over from an owner that no longer runs, as `@artifact-comment <name> <n>: `. Whatever queues a comment runs it for the session that owns the document, so a comment typed while none is being answered goes at once, and so do `pitwall gate` at the end of every turn, before it takes the inbox, and at each of Kimi's tool calls, and `pitwall inbox-wait` every second; the `pitwall-inbox` plugin then delivers what they queued. The pane hands over nothing: each frame it only records answers, `handover.RecordAnswered()`, so the Plan tab shows them at once. `instructions.md`, which every session loads, tells Claude to change the plan for that comment only and then mark it; the requests themselves come with the inbox header alone. Up can't take a handed-over comment back, since Claude has it; deciding the plan hands over the ones still waiting at once.

`pitwall queue` adds an editor's comment on a plan under review or an artifact to its rounds the same way, `commentedDocument.queue()`: it finds the item the pane would select for each source line, numbered after the goal and the questions as in the Plan tab, and takes the document over for the session given when the session that owns it no longer runs.

Every change to a `.rounds.json` goes through `rounds.Update()`, which reads the file afresh and writes it under a `flock` on its directory, so that a comment `pitwall queue` adds while the gate hands over the next isn't written over. Whoever hands over checks again under that lock that no comment is being answered, so of two processes handing over at once, a pane from a build that still hands over comments itself among them, only one does. The pane reads the rounds every frame from its cache and takes the lock only once they need changing.

6. In a Claude the pane started itself, the pane types the requests into Claude's input instead: `typeQueuedRequests()` takes the inbox with `state.TakeInbox()` while Claude's record says it is busy or idle, and pastes the header and the requests as one bracketed paste, then presses Enter. The pane starts Claude with `PITWALL_PANE_PASTES_REQUESTS=1`, under which `pitwall gate`, `pitwall inbox-wait` and the plugin leave the inbox alone and no waiter is asked for.

Each way moves the requests to `delivered`, so the pane can tell what Claude has: a request still in the inbox shows `▶` and counts in the footer as not yet seen by Claude, and a delivered one shows `▷`, dimmed, with `✓` in the right margin.

## The Stop hook

`pitwall gate` blocks the end of a turn, and says why, when the turn did more than read files and any of these is true:

- The status file wasn't rewritten with Write or Edit after the turn's last tool call that did more than read.
- Nothing will deliver the inbox.
- The steps contradict themselves.

It uses the viewer's own `status.Parse()` and `Contradictions()`, not copies of them.

A subagent handed a step is held to its own file the same way, by the plugin rather than the Stop hook. Its `agent.spawn` hook keeps, by the new subagent's id, the file under a session folder's `agents/` its brief names; its `tool.call` hook counts that subagent's calls, noting the last that wrote the file and the last that did more than read; and its `classic.SubagentStop` hook, the SubagentStop event under its classic name, blocks the subagent's end once, with the reasons, when the file is missing, is behind its work, or `pitwall status --stop-reasons` finds its steps contradict themselves or a step still `[>]`. Claude Code gives SubagentStop the same id `agent.spawn` returned, for a background fork and any other background subagent alike.

The checks are the same for every agent. `--agent` picks the adapter that reads the turn's tool calls and gives the block: `Claude` reads the transcript Claude Code names and prints `{"decision":"block"}`, and `Kimi` reads Kimi Code's `wire.jsonl` and exits with code 2 and the reasons on stderr. A turn the user paused from the pane is not gated.

## Kimi Code

Kimi Code runs the hooks `install.sh` appends to `~/.kimi-code/config.toml`, each with `--agent kimi`. With no plugin, the gate does three jobs, by the payload's `hook_event_name`:

- `Stop`: the checks above, on the `tool.call` records of `wire.jsonl` since the last `turn.prompt` the user typed. A Stop hook's continuation is a turn of its own there, with `origin.kind` `system_trigger`, but no new prompt. The path of a Write or Edit is the call's `display.path`, which Kimi has resolved; `args.path` is as the model passed it, often relative. Kimi also fires Stop for a subagent, with the subagent's transcript, `agents/<name>/wire.jsonl`, which the gate ignores. It never asks for `pitwall inbox-wait`: nothing wakes an idle Kimi session.
- `PostToolUse`, for Write and Edit: when the call wrote this session's status file, it takes the inbox and appends its requests to the call's result as `updatedToolOutput`. The hook is given only a result's first 2000 characters, so a longer result is left alone. The payload doesn't say which agent made the call, which is why only status writes carry requests: only the main agent writes the status file.
- `PreToolUse`: while `pause` exists in the session's folder, it denies every call, subagents' too, with a reason that tells Kimi to end its turn. The viewer renames the file to `paused` once the session is idle.

`pitwall start --agent kimi` answers Kimi's `SessionStart` with JSON. Kimi fires it at a TUI session's first prompt, when the session is created, and in `kimi -p` too, so a print-mode run gets a status file as well. A Kimi session id starts with `session_`, and so do its files.

## The viewer, from file to screen

`Model.render()` runs these stages after every key or click, and every half second without one:

```
status.md ──Parse──▶ Status ──RenderStatus──▶ lines ──Wrapped──▶ rows ──VisibleRows──▶ shown rows ──Draw──▶ screen
                                                                                          ▲
                       inbox, delivered, draft, times, folds opened ──────────────────────┘
```

### Parse: text to `Status`

`status.Parse()` reads the file line by line and keeps the current section from the last `#` heading.

- **Goal** collects lines.
- **Waiting on you** keeps each `- ` item. An indented one is an option of the item above, and a line that isn't an item continues the one above.
- **Steps** matches `- [x]`, `- [>]`, `- [~]` and `- [ ]`. An indented step becomes a substep: of the substep above it if indented further, up to three levels under its top-level step, otherwise of the deepest step above it indented less.

While the input line holds an `@`, the viewer doesn't reparse, so the `@N` labels keep pointing at the same items.

### RenderStatus: `Status` to lines

`RenderStatus()` turns the status into a list of `Row`s: `Text`, `Attr` (colour and style), `Label` (the `@N`, or empty) and `MarginNote` (a duration or fold arrow, or empty). Indentation is part of `Text`. Along the way it builds:

- **`NumberedItems`**: the text of the goal and of every question, option, step and substep shown, in screen order. `@N` refers to item N in this list, and an option's entry is `question › option`.
- **`FoldKeyByLine`**: which fold a click on a given line toggles.

What it emits, in order:

1. The goal, bold, an item like the questions and steps, then a blank line.
2. `? WAITING ON YOU`, then each question as `• text` at column 0 and its options as `◦ text` three columns in. A blank line follows a question that has options.
3. The steps, through `addSteps` in `status.Layout()`:
   - A run of finished steps folds into one `✓ N done: a · b…` line, cut to fit one row with `▶` in its margin. The fold covers every step of the run but its last. Top-level runs fold from two steps, substep runs from three.
   - An opened fold (its key is in `OpenedFolds`) has no line of its own. Its steps show with `▼` beside the first, and a click on any of them folds the run again.
   - Each other step gets its mark (`✓ ▶ ▷ ○`, or a red `!` when it contradicts itself) and its duration from `StepTimes`.
   - Only a current step, `[>]` or `[~]`, shows its substeps, three columns further in, at every level, unless its `StepFoldKey()` is in `FoldedSteps`: then its line stays, with `▶` in the margin and, dimmed after its text, `SubstepsDoneNote`, how many of its substeps are done. `HiddenKeys` keeps the keys of the lines the fold hides, those folded inside it too, whose selection moves to the step (`RenderedStatus.FoldedStepByHiddenKey`). Each line under a current step carries `EnclosingStepFold`, the innermost such fold, which ← folds (`StepFoldBySelection`); → opens it, and a click on the step's mark toggles it. Unlike a run's, a step's fold is open until folded, so `Model.foldedSteps` keeps the folded ones, across reloads too, and Ctrl+O folds or opens them with the runs.
   - A step handed over to a subagent, its line ending ` → <name>`, has a dim line under it until it is done: the name and how long ago the subagent last wrote `agents/<name>.md`, or that it has no file yet. `Status.ReadSubagentFiles()`, called as the viewer reads the status, makes the subagent's steps the step's substeps and the step's state follow them. While the step is current they show under it, checked by their own rules, each current one with its substeps further in.
4. Under any item that a pending request names with `@N`, the words of that request, in cyan: `▶` while queued, `▷` dimmed with `✓` in the margin once delivered. A request that only picks an option (`OptionPickedBy()`) draws no line: its question shows that option alone, underlined, with the `✓` once delivered.

### Wrapped: lines to rows

`Wrapped()` breaks each line to the width of the text area. Continuation rows are indented two columns past the line's own indent. The label and margin note stay on the first row only.

Each row also carries, in `Links`, the URLs it shows, found by `URLsIn()` and placed by `wrappedLinks()`: a URL wrapped onto several rows is in each row as the whole URL, with the columns of its piece. The draft and Later editors do the same in their own layout.

### VisibleRows: what fits, and what stays pinned

Given the scroll offset and the height available, `VisibleRows()` decides what to show:

- Once the top of the Waiting on you section scrolls to the top of the pane, the whole section stays pinned there, provided it takes less than half the height. The rest of the status scrolls under it.
- The last heading scrolled past (an unindented line, such as the current step above its substeps) is pinned too, underlined.
- A dotted rule ends the pinned rows. Pinned rows take rows of their own and never cover the rows below them.

`ScrollLimit()` finds the furthest scroll that still brings the last row into view.

### Draw: rows to columns

```
col 0      4                                                 W-4      W-1
    │ @12 │ ▶ Current step text, wrapped within the text area  │  │  3m │
    └─┬───┘                                                    └──┬────┘
   label gutter (LabelGutterWidth = 4):                    right margin (RightMarginWidth = 4):
   @N right-aligned in 3 columns, then a blank one          a blank column, then the margin note,
   ↑/↓ scroll arrows at column 0 when no label is there     right-aligned in 3 columns
```

- Text starts at column 4 and stops four columns short of the right edge, so the labels and margin notes appear or disappear without moving any text.
- `UsableWidth()` returns the width less the right margin, and every other width is worked out from it.

### Links

Each cell of the `Screen` can carry a URL. Each frame, after everything is drawn:

1. `Draw()` has listed each URL piece of the body it drew. `showLinks()` reads the screen's rows back and keeps the parts still shown, since a box may cover them, and adds any other URL on screen, such as one in a box, as a link of its own. The input area is left out.
2. It underlines them, keeping their colours, and gives their cells the URL.
3. `Screen.Render()` writes each run of cells with a URL inside `ESC ]8;id=…;<url> ESC \`, with one id per URL, so the terminal opens the whole URL from any piece.

Below the status is the bottom area, fixed to the foot of the pane:

1. Requests that name no item on screen, if any, under a dotted rule.
2. A rule, the input line (`❯`), wrapped as you type, and another rule.
3. The footer: whether Claude is working, waiting on a dialog or idle, only when the pane has no Claude tab to put its dot on, and a hint. The hint depends on what is open: the answer box's keys, "not updating while the input has @", or "Tab answers · @N names an item".

### The answer box

When the last `@N` before the cursor names a question, `AnswerBoxAtCursor()` returns an `AnswerBox`. It is drawn over the bottom of the status, just above the input line, from the pane's left edge. The box shows the question, its options with `❯` at the chosen one, and a hint:

- `@N` of a question: ↑/↓ choose an option, and Enter sends the line with that option's text after the `@N`. Typing on hides the box, and what you type becomes an answer of your own.
- `@N` of an option: the box opens with that option chosen, and words after the `@N` are a comment on it. ↑/↓ rewrite the `@N` to another option's number, so the comment stays.
- Tab types `@N ` of the first question, and Tab or Shift+Tab right after it moves to the next or previous question.
- Esc hides the box until the line is edited.

### Keys and the mouse

Bubble Tea turns on the terminal's mouse reports and reads them, and `mouse()` turns each into rows to scroll or a clicked row. A click on a row that `FoldKeyByLine` knows opens or folds that run of steps. Ctrl+O opens every fold, or folds them all when all are open.

A press of the left button on a link drawn in the last frame is noted rather than handled; a release on the same cell opens the link with `open`, or `xdg-open` on Linux, as Kimi Code does. `linkOpener()` finds that command only where the pane runs on the user's own machine: not over SSH, and on Linux only with a display. In an editor, a click places the caret instead.

The rest goes to `InputLine.Press()`: editing keys, ↑/↓ through history, Ctrl+V to paste an image, and Enter to queue the line.

### Selection in the status view

With selection on (Ctrl+R, `/select`, or `PITWALL_SELECTION=on`), the `Model` keeps `selectedKey`, the text of the selected item, or `status.FoldSelectionKey()` of the fold for a fold line, so the selection stays on its item when the status is rewritten; an item that is gone gives way to its question, if it was an option, or to the current step. `RenderStatus()` takes it as `Selected`, draws that line in reverse video and leaves the comment placeholder under it, and returns the keys that can be selected in screen order, `Selectable`, which ↑/↓ walk. The placeholder and the comment typed in its place work as in plan mode, below.

### Tabs

`tabBar()` draws the top line, the tabs `shownTabs()` gives: Status, Replies, Plan, Changes, Later and Claude, with Replies only once the session has a reply or while it is shown, and Claude only for a Claude the pane started, its name followed by a dot coloured by the agent's state. How long ago the status changed ends the line, before the rate limits. It returns where each tab sits so a click on row 0 can open it; `Draw()` takes a `HeaderRow` as a list of `Segment`s, each with its own attributes. Which tab is shown is the `Model`'s `tab`; Ctrl+T steps from the one shown to the next, Ctrl+Shift+T to the one before. A rule follows the header in every tab.

### Replies

`replies.Read()` cuts `replies.md` into `Reply`s at each `## ` line outside a code block, oldest first; `replies.DismissedQuestions()` and `SetDismissed()` keep the dismissed questions in `replies.dismissed`, and `NotDismissedNewestFirst()` gives the rest newest first. Every frame reads both before the notifications, so `ReplyNotifications()` can tell a reply whose question wasn't there at the last read. The Replies tab is `replies.Document()`, the replies newest first, drawn by `RenderPlan()` with each dismissed reply's heading added to `FoldedSections`; `toggleReplyDismissed()` finds the reply of the selected line by its heading above. In the Status tab, `ReplyCardRows()` lays out the newest reply not dismissed as a box, its text drawn by `RenderPlan()` too; the frame puts as many empty rows at the top of the bottom rows, under the body, so the body shrinks by the card's height, at most half of what it had, and `DrawBox()` draws the card over them.

### Later tab

`later.IdeasDir()` is `later/` in the folder of the project of the session's working directory, so every worktree of a repo shares it; the working directory comes from `changes.Session`, which reads it from either agent's records, passing over one inside the state dir (`state.Within()`), where an agent goes only to edit its own files; `agents.SessionTranscriptReader` does the same for the Claude tab's border, `/agent`, `/sessions` and `pitwall --resume`. `OpenIdeasEditor()` opens the drafts' `MarkdownEditor` on a `later.List`, whose lines show each idea's file through `IdeaEditorLines()`, its first line as a `- ` bullet and the rest indented. `List.Save()` cuts the lines into ideas with `IdeaBlocks()` and matches them to the ideas as last saved with `difflib`, so an edit rewrites only its own idea's file, a bullet with new text gets a file from `AddIdea()`, named by the time and created without overwriting, and an emptied or merged idea's file goes to `dropped/` through `DropIdea()`. `ReadIfChanged()` compares `ideaFileMtimes()`, each file's name and mtime, with the one last read or written, and reads the list again when another writer changed it, the caret staying on its idea. Ctrl+A renames the caret's idea to the next `plan.draft.<n>` in the session's folder and writes the idea's name beside it in `<draft>.idea`, by which `/discard` and `/stash` put it back under that name; `/ready` forgets it. `MoveToUnusedName()` does every move, so none replaces a file. `/stash` on a plan under review, `stashPlan()`, adds an idea naming it, "reviewed" when `planIsReviewed()`, and moves the plan, its thoughts and its rounds into `later.StashedPlanDir()`, `<idea>.plan/`, as `plan.md` and `thoughts.md`; `IdeaFiles()` lists only `.md` files, so the folder is not an idea of its own, and `DropIdea()` moves it with its idea. Ctrl+A on such an idea, `unstashPlan()`, moves them back to the project's `plans/` under a name no plan or artifact there has; `Rounds.RenumberUnansweredForReview()` unpins the rounds and gives each comment never answered a number above every one the rounds and the session's other plans hold, so it waits to be handed over again and no mark left from another plan answers it. `IdeaFolds` says which ideas show their details: those `later.ReadUnfoldedIdeas()` finds named in the list's `unfolded` file, written back by `WriteUnfoldedIdeas()` without ideas whose file is gone, and those `openIdeasGivenDetails()` finds gained their first detail, or appeared with one, since it last looked, after every read and save; the Model keeps it, so the tab's editor opened anew doesn't forget. `hiddenLines()` are a folded idea's lines from its second to its last detail, which `Layout()` skips, putting `foldMarks()` in the right margin; moves go by `nextShownLine()`, `keepCaretShown()` takes the caret off a folded detail after a read or a fold, and an edit that would join or indent into a folded detail calls `openFoldedIdeaAt()` instead. `dropDetailsOfEmptiedFoldedIdea()` takes a folded idea's details out with its emptied first line, so `List.Save()` drops it whole. Drafts in Claude Code's old `plan-drafts/` move into the list once per project the pane sees.

### Changes tab

`changes.Session.Read()` runs in the background at most once a second. Its repos are the working directory's, touched from the transcript's first record since Claude often edits through Bash, and those of the files `Write` and `Edit` touched outside `state.Dir()`; a repo with nothing changed is left out. For each repo it finds the uncommitted files, the session's commits since the base kept in `repos`, and `readFilesSinceReview()`: every file changed since that base, each a `ScopedFile` whose `Base` is the blob recorded in `reviewed` by Ctrl+Y (`MarkReviewed()`, with `git hash-object -w`) or else the base commit. `FileDiff()` diffs one file from its base, or against HEAD in the uncommitted scope, and `FileDiffDocument()` turns it into Markdown for `RenderPlan()`, with `addHunks()` shared with `DiffDocument()` for a whole commit. Ctrl+Y on a hunk applies just that hunk to the file's base (`BaseContent()`, `WithHunkApplied()`) and records the result as the file's reviewed blob, so the diff from it shows the hunks left; `reviewedAt` keeps when each file was reviewed in this pane, and `readChangesFiles()` leaves a reviewed file out of Since review `reviewedFileStaysListedFor` after. Shift+↑↓ move between `### ` hunk headings, setting `pendingHunkIndex` when they cross into another file. `FileListRows()` draws the file list as the tree `DirectoryTree()` makes of each repo's files, which `FilesInScope()` sorts by path so Ctrl+N follows the tree; `Draw()` takes a `ListWidth` so the diff can sit beside it when `ChangesListWidth()` says so. With `IsDiff`, `RenderPlan()` gives each added or removed line its colour in the row's attributes, so the rows `Wrapped()` breaks it into keep it, and `ChangedSpansByLine()` pairs each run of removed lines with as many added ones after it: `ChangedSpans()` diffs a pair's `words()` with `difflib` for the spans that differ, each of which goes in the row's text between `ChangedSpanStart` and `ChangedSpanEnd`, which `Wrapped()` closes and reopens at a row break and `Draw()` turns into bright reversed text on the dimmed line. The Commits scope is `CommitGraphDocument()`: per repo, from the start commit kept in `Snapshot.StartCommits`, the rows `JJGraphRows()` reads from `jj log` with a template that splits each id at its `shortest()` prefix, or in a repo without `.jj` the rows `GitGraphRows()` reads from `git log --graph --boundary` with `--abbrev=4` for the shortest unique hash, its characters mapped to jj's. `Draw()` bolds each id's prefix from the `UniquePrefixLengths` it returns; `openedCommits` holds the commits → has opened to list their files, and the graph is rebuilt only when it or the read changes. Below `NarrowestSplitWidth` columns no list sits beside the diff or the plan, whatever `/split` says. The pane turns off the terminal's XON/XOFF so Ctrl+S reaches it.

### Plan mode

While the session has a plan under review, or on the Plan tab, the body is `RenderPlan()`'s lines in place of the goal and steps. The Waiting on you section shows only in the Status tab, but `RenderStatus()` still numbers the goal and the questions first, so an `@N` names the same line in every tab:

- `plans.StyleLine()` styles one Markdown line at a time: a heading bold at the left edge without its `#`s, underlined at levels 1 and 2 and dimmed from level 4, so the levels tell apart; list items with `•`, `○` or `✓`, quotes with `│`, code dimmed; everything but headings is two columns in, so `VisibleRows()` pins the last heading scrolled past. Code fences are dropped.
- A run of `|` lines whose second is a delimiter row (`plans.IsTableDelimiterRow()`) is a table: `newTableGrid()` sizes its columns to `PlanRenderOptions.Width`, each its text's full width when they fit, else its longest word and a share of what's left, and draws it with box-drawing borders. Each table row is one item whose cells `Wrap()` inside their columns, set as the `Row`'s `PrewrappedRows`, which `Wrapped()` keeps as they are. A table too narrow to give every cell three characters is drawn as plain plan lines.
- Each non-blank line is an item after the goal and the questions in `NumberedItems`, so a comment is an ordinary request: Enter puts `@N` of the selected line before the typed words, and `CommentByItem()` draws them under that line.
- The selected line is in reverse video. Under it `RenderPlan()` leaves a row labelled `CommentDraftLabel`, which `Model.render()` replaces after wrapping with the line being typed, if any, and the cursor goes there. There is no input line at the bottom.
- An `@N` of plan lines in the line being typed selects them all (`plans.MentionedLines()`), and the comment goes under the first. A line starting with `/` is a command, so it is typed in the input line at the bottom instead.
- Shift+← adds the heading of the selected line's section to `foldedSections`, and `RenderPlan()` then skips the section's lines up to the next heading of its level or above, with ▶ in the heading's margin; Shift+→ removes it. Ctrl+O, `/fold-all` and `/open-all` go through `setEverySectionFolded()`, Ctrl+O folding unless `anySectionFolded()`. Plain ← moves to the list of plans: beside the plan when `left` leaves room for it (`planListFocused`), else `planListCoversBody` in its place. Shift+↑↓ move between headings.
- `ScrollToShow()` keeps the selected line and the comment under it in view after ↑/↓ or a key.
- `planHeaderRows()` makes the line fixed above the plan: under review or approved, the unanswered questions (Waiting on you and the plan's unticked Open questions), the open comments and how to approve, on a second row what doesn't fit. `Draw()` takes it as header rows.
- What each comment changed is found by comparing versions of the plan line by line, a line being one of `RenderPlan()`'s selectable lines, the thing a comment names (`selectablePlanLines()`), so a paragraph is one line however it wraps. `rounds.CompareLines()` matches lines by their text, not their place, so one that only moved hasn't changed; of the rest it pairs a new line with the old one it keeps most of, if that is more than half as `plans.ChangedSpans()` measures it, and the others are added or removed. A version that kept fewer than half the old lines, unchanged or changed, is a rewrite. `comparePlans()` keeps its last comparisons, since every frame makes the same ones again.
- The Plan tab shows the plan file as it is, except while the input line has text: `render()` then keeps `Model.planText` from the frame before, so a comment is written against the version read, and `readingOlderVersion()` says when the file has changed since, which `roundsHeaderParts()` puts in the header. Sending or emptying the line reads the file again, and the selection follows its line with `plans.LineMovedTo()`. `toggleRounds()`, on Ctrl+D or `/comments`, shows `RenderRounds()`'s rows, what each comment changed, in place of the plan; leaving them calls `Model.showLatestVersion()`, which selects the first line changed. `/approve` while an older version is held calls it too, for Enter to approve the latest.
- The first comment also sets `Rounds.Reviewed`, the plan as the user has reviewed it, which no later comment clears. `planChangesSinceReviewed()` compares it with the version shown, and `PlanRenderOptions.ChangeMarks` then has `RenderPlan()` set `Row.ChangeBar`, a bar `Draw()` puts in the gutter of every row the line wraps onto, mark the changed words with `ChangedSpanStart` and `ChangedSpanEnd` as the Changes tab does, and draw each removed line after the line it followed, red and struck through, as a selectable line of its own (`RenderedPlan.RemovedLines`). On a row without a colour pair, `changedWordsAttr()` draws those words reversed in green, or in red on a line's old text (`Row.IsOldText`) in the view of what each comment changed, and keeps them so on the selected line rather than flipping its reverse video back.
- Ctrl+Y, `reviewSelectedPlanLine()`, takes the selected line's change into `Reviewed` with `rounds.WithLineChangeApplied()`, as `WithHunkApplied()` takes a hunk into a file's reviewed content: it edits the reviewed text's source lines, so the comparison afterwards no longer finds that change. `/review-all` and Ctrl+Shift+Y make the version shown the reviewed one. Shift+← on a changed or removed line adds its `changeFoldKey()`, the line's text or the line a run of removed lines follows, to `Model.foldedChanges`; `PlanRenderOptions.FoldedChanges` has `RenderPlan()` draw a folded changed line without its changed words, and a folded run as one dim line, `RenderedPlan.FoldedRemovedRuns`. Shift+→ opens a folded section before a folded change, and Ctrl+O folds or opens every change with the sections. `queuePlanComment()` takes a comment only on a line the shown text has, so one on a removed line goes to the inbox as an ordinary request. In the view of what each comment changed, `RenderRounds()` makes every line selectable, the headings and the lines alike, and the text shown is the plan file's.
- `/approve` renames `plans/<name>.md` to `plans/<n>-<name>.approved.md` and queues the approval; `SlashCommands()` lists the commands that apply, `/help` and `/shortcuts` in either view, which `CommandRows()` draws above the footer while the line is a bare `/word`. After a command's name and a space, `commandMenu()` lists its arguments instead: `CommandArguments()` gives the values of the commands that step through a setting (`settingCommands()`), `/scope`'s and `--resume`'s, each marked when in effect, and `MatchingArguments()` keeps those that start with what is typed, a flag only once a `-` is; `/base` and `/source` offer the repo's revisions, read once into `inlineRevisionPicker` while the line starts with the command. `frame.argumentsCommand` names the command whose arguments are listed, so Tab completes the argument after its name and Enter puts the chosen one on the line before `run()`. The choice starts on the argument the command would take without one (`namedOrNext()`), so Enter right after Tab does what it did before arguments were listed.

### Claude tab

`pitwall` with no session beside it, nor in Rex nor in tmux (`TmuxAgentSessionID()` finds a Claude whose process descends from another pane's), runs `claude --session-id <new uuid>`, or `--resume` with `LastClaudeSessionIn()`, the newest transcript in the directory's project folder, or with the session `pitwall --resume <id>` or `/sessions` names, through `childterm.Start()`: a pseudo-terminal from `creack/pty`, whose output feeds a `charm.land/cvt` emulator that keeps the screen. `--append-system-prompt` tells Claude the pane is already there. `NewWithClaude()` follows that process by its pid, with `ClaudeProcessOf()`, whichever session it moves to. The Claude tab's `drawClaude()` copies the emulator's cells onto the frame with their own SGR, and gives Claude's terminal the body's size. Keys and pastes go to Claude through the emulator, which encodes them for the modes Claude turned on, while `keysGoToClaude()`: in the tab, Claude's record says `waiting`, or Ctrl+K handed them over. `readStatus()` puts `ClaudeWaitingItem` first under Waiting on you while Claude waits. The pane quits when Claude exits, and `child.End()` hangs Claude's terminal up when the pane does. `/update` and SIGUSR1 clear close-on-exec on the terminal and names it, Claude's pid and the status file in `PITWALL_HANDED_OVER_CLAUDE`; the restarted pane, the same process and so still Claude's parent, `Adopt()`s it and sends Claude a SIGWINCH to draw its screen again.

`sessionlist.In()` builds the list `/sessions` and `pitwall sessions` show, read once when asked for: the Claude transcripts of the directory's project folder (`ClaudeTranscriptsIn()`), titled by `SessionTranscriptReader`, and the Kimi sessions `session_index.jsonl` gives the directory as their `workDir` (`KimiSessionsIn()`), skipping archived ones and dated by their `state.json`'s `updatedAt`. Each gets its goal and step counts from its status file, when pitwall kept one, and `live` from `SessionRunning()`. Picking one goes through `askToSwitchAgent()` with the session's id as what to resume, which asks first while the agent works or the session is live; `startAgent()` passes it to Claude as `--resume <id>` and to Kimi as `--session <id>`.

### Following the session

`ClaudeProcess` reads `~/.claude/sessions/<pid>.json`, which is undocumented, to learn the session's current id and whether Claude is busy, waiting or idle. After `/clear` or `/resume` the id changes, and the viewer switches to that session's files. `SessionTitleReader` reads the transcript for the session's title and puts it in the pane's title bar.

For a Kimi Code session, `KimiProcess` does the same from Kimi's files, as undocumented. A process with a session open keeps `presence/<pid>-<uuid>.json` in the session's directory, listed in `~/.kimi-code/session_index.jsonl`; the session's lock file is no use, as it is there only while a turn runs. When the process's presence file turns up in another session's directory, after `/new` or resuming, the viewer follows it there. Busy, waiting or idle come from `wire.jsonl`: `turn.prompt` and `turn.ended`, `interaction.request` and `interaction.resolved`. The title is `title` in the session's `state.json`, and the Changes tab reads the files Kimi edited from `wire.jsonl`. In Rex, a pane's Kimi is found by its foreground pid's presence file, not by name: the npm install's process names itself `kimi-code`.

### Updating pitwall

`internal/selfupdate` holds what the pane knows of its own clone, the one `CloneDir()` finds from the binary's path. `Check()` reads how far `HEAD` and `@{u}` have parted (`rev-list --left-right --count`) and whether the clone has changes not committed; `CanPull()` is a clone only behind, with nothing of the user's in it. The pane runs `Fetch()` then `Check()` off the drawing loop a minute after it starts and every six hours, unless `settings.json` says `"update_check": false`, and `updateWords()` turns the result into the footer's note. It also keeps the clone's `HEAD` from when it started, to tell when the clone has newer code than it runs.

`/update` runs `install.sh`, as `pitwall update` does, when `CanPull()`, and otherwise `Build()`s the clone as it is. Then it restarts the other panes on the clone and quits for the binary to start again in its place, as SIGUSR1 has a pane do. Each pane writes `panes/<pid>` under `RuntimeDir()` once it handles SIGUSR1, holding its clone and when its process started; `OtherPanes()` keeps only records whose process still started then, since hooks run the same binary and SIGUSR1 would end one, and `RestartPane()` signals one and waits for it to write its record again, which the restarted pane does, exec keeping its pid. Each check a pane makes is kept per clone in `update-check.json` under `RuntimeDir()`, by `RecordCheck()`, so `/settings` in any pane shows the last one.
