# The status file's format

A session's status file is `status.md` in the session's folder, `<state dir>/<project>/<session id>/`, the state dir being `$XDG_STATE_HOME/pitwall`, or `~/.local/state/pitwall` when that is unset. The agent writes it; pitwall reads it in three places: the pane draws it, the gate checks it at the end of each turn, and the plugins show its progress on each status write. All three read it as this document says, through one parser, `internal/status`.

Each rule below is shown by an example in [`status-format/`](status-format): a status file, `<name>.md`, and how it reads, `<name>.json`. The parser's tests read every pair, so the document, the examples and the code agree.

## Sections

A line that starts with `#` is a heading, whatever its level, and starts a section. The section's name is the line with its leading `#`s and spaces taken off, in lower case: `## GOAL` and `#Goal` both start the Goal section. Closing hashes stay in the name, so `## Goal ##` names a section called `goal ##`, which isn't read. ([headings](status-format/headings.md))

Three sections are read: `goal`, `waiting on you` and `steps`. Lines before the first heading, and in any other section, are ignored, steps and items there too. A section may come more than once; each adds to what came before.

## Goal

Each non-blank line of the Goal section, stripped, is part of the goal; the pane shows them joined with spaces, as one line in bold, the first item an `@N` can name. ([working](status-format/working.md))

## Waiting on you

A line whose text, after any leading whitespace, starts with `- ` is an item. An item at the start of its line is a **question**; an indented one is an **option** of the question above it, however deep the indent. ([questions](status-format/questions.md))

Any other non-blank line continues the item above it, joined with a space: a question wrapped onto two lines, or a line starting with `*`. Before the first item such a line is ignored.

An option before any question becomes a question.

### An item that says nothing waits

A question that only says nothing waits is left out, with its options. Agents write one, though the rules say to leave the section empty. It is matched whole, in any case, by `nothingWaitsPattern` in `internal/status`:

- one of `nothing`, `none`, `n/a`, `na`, or `no` with `question`, `questions`, `blocker`, `blockers`, `input`, `decision`, `decisions` or `action`, then optionally `needed` or `required`;
- then any number of `at the moment`, `right now`, `for now`, `yet`, `so far`, `currently`, `at this time`, `pending`, `needed`, `required`, `waiting`, `to do`, `from you`;
- in brackets or not, with an optional `.` or `!` after it;
- or a line of dashes alone: `-`, `—`, `–`.

The gate names the first such item and asks for the section to be left empty. ([nothing-waits](status-format/nothing-waits.md))

## Steps

A step is a line matching `^(\s*)- \[([x>~ ])\] (.*)$`: a dash, a space, a mark in brackets, a space and the text. ([headings](status-format/headings.md)) Its mark is its state:

| Mark | State | Drawn |
|---|---|---|
| `[x]` | done | `✓`, dim |
| `[>]` | in progress | `▶`, bold blue |
| `[~]` | paused: the current step while the session is idle | `▷`, blue |
| `[ ]` | planned | `○` |

Anything else is not a step and is ignored: `[X]`, an unknown mark, a missing space, `*` for `-`, and a step with no text, `- [x]` with no space after it.

A step at the start of its line is a top-level step. An indented one is a substep, nested by comparing its indent with those above it, not by its width: a step indented further than the substep above it is a substep of it; any other goes under the innermost step that substep is nested in and that is indented less, the top-level step if none is. So a step indented between two levels above it is a sibling of the deeper one. Substeps nest up to three levels under their top-level step, and a step indented further than a third-level substep is another third-level substep. Each level is usually two spaces further in than its parent, but any amount will do, a tab reaching the next multiple of four columns, as in Markdown. A substep before any top-level step is read as a top-level step. ([nested](status-format/nested.md))

### The current step

The current step is the top-level step marked `[>]` or `[~]`. It shows its substeps, and so does a step drawn with `!` (below); the substeps of any other step are folded into its line, `· <done> of <total> done`, and not numbered. The same holds at every level: a substep shows its own substeps while it is `[>]` or `[~]` or drawn with `!`, each level drawn three columns further in than its parent. In the pane, a click on any step's mark, or ← and →, folds or opens its substeps by hand, whatever its state. ([folds](status-format/folds.md), [nested](status-format/nested.md))

### A step handed over to a subagent

A step, at any level, whose line ends with ` → <name>` is handed over to the subagent `<name>`: letters, digits, `.`, `_` and `-`, starting with a letter or digit. Anything else after the arrow, such as `→ not a name!`, is part of an ordinary step's text. ([handed-over](status-format/handed-over.md))

The subagent owns the step, and keeps its steps in a file of its own, `agents/<name>.md` in the session's folder, in this same format. The pane reads that file with the status: its steps take the place of the step's substeps, and the step's state follows them, `[>]` while one is in progress, `[~]` while one is paused, `[x]` once all are done, `[ ]` otherwise. Until the file has a step, the step reads as the main agent wrote it.

A handed-over step is not the main agent's current step, whatever its state: it is left out of the contradictions below and of the gate's check that a turn ending with a current step says why. While it is current, it shows the subagent's steps, checked by the same rules as the main agent's, each current one with its own substeps further in, nested as the subagent's file nests them. A step that holds a current handed-over step among its substeps, at any depth, shows its substeps too, so the subagent at work is never folded away. Until it is done, a line under it gives the subagent's name and, in the pane, how long ago it last wrote its file, or that it has no file yet.

### What makes the steps contradict themselves

The gate refuses a status whose steps contradict themselves, and the pane draws each such step with `!` in red, its substeps shown. There are three ways: ([contradictions](status-format/contradictions.md))

- more than one top-level step that isn't handed over is `[>]` or `[~]`: `<n> top-level steps are [>] or [~]: `<text>`; `<text>``;
- a step that isn't `[x]` has substeps, all `[x]`: for a `[ ]` step, `` `<text>` is started but not marked current: all its substeps are [x] ``, which the pane also writes after the step, `· started but not marked current`; for a `[>]` or `[~]` step, `` `<text>` is not [x] although all its substeps are [x] ``;
- a step that is `[x]` has a substep `[>]` or `[~]`: `` `<text>` is [x] while a substep is still [>] or [~] ``.

The last two hold at every level, a substep's own substeps being its substeps; several current substeps beside each other are no contradiction. Each is one line of the gate's reason, the first first, then the others in the steps' own order, each step before its substeps.

### Progress

The progress line, which the plugins show beside each status write, is `<done>/<total> ◼ <current>`:

- `<done>` counts the top-level steps marked `[x]`, `<total>` all the top-level steps;
- `<current>` is each current top-level step's text, each followed by its own substeps marked `[>]` or `[~]`, each of those followed by its own in turn, joined with ` › `; `no step in progress` when there is none.

### Folded runs

A run of finished steps folds into one line, all but its last step: two or more `[x]` top-level steps in a row, or three or more `[x]` substeps in a row, at any level. The line reads `✓ <n> done: <text> · <text> …`, cut with `…` to fit on one row. A click on it, or right in selection, opens the fold; the steps then show one by one, the first with `▼` in the right margin. ([folds](status-format/folds.md))

## Numbers

What a request names with `@N` is the N-th item as the pane shows it, counted from 1 in the order drawn: the goal, then each question, then each of its options, then each step shown, the substeps it shows after it, each before its own. A folded run's line has no number, nor does a step in it until the fold is opened. An option's text, for `@N`, is `<question> › <option>`.

In the examples' `lines`, each line the pane draws is shown with its number in front, without wrapping; a blank line separates the goal, the questions with options and the steps.
