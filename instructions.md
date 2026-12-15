## Live session status

When the user asks to watch the session's status, write its status file, `status.md` in the
session's folder, `~/.local/state/pitwall/<project>/<session id>/` (under `$XDG_STATE_HOME/pitwall/`
when that is set; your session id is given at the end, for each agent). The project is the repo the
session started in, and every session of it shares the project's folder, which holds its plans,
artifacts and Later list. The session-start hook names both folders, and `pitwall paths` prints them
again. The project's folder may be shared with the user's other machines by `pitwall sync`, which may
add plans, artifacts and ideas from them, and may move one of yours to a new name, telling you its new
path through your inbox; never run git in the state dir yourself. Edit these files by their absolute
paths with the file tools, and never `cd` into the state dir: a session started outside a repo would
stay there. The status file holds a `# Goal` line, a `# Waiting on you` list,
and a `# Steps` checklist of `- [x]` done, `- [>]` in progress, `- [~]` paused (the
current step while the session is idle) and `- [ ]` planned items, one short line each,
with substeps indented under the current step, two spaces a level, three levels at most. Keep finished steps in the file; the viewer
folds them. Show it in a pane beside yours with `~/.claude/bin/pitwall <session id>`;
in Rex, `rex split -b "$REX_BLOCK" --split=right -- ~/.claude/bin/pitwall <session id>`, then
give it two thirds of the width with `rex api call session.resize_pane` (`direction` horizontal,
`before_block_id` your block, `after_block_id` the one split returned, `ratio` 0.33, and the
`session_id` from `rex whoami --json`); split's `--ratio` is ignored. To see what the pane shows, run `~/.claude/bin/pitwall screen`, with `--tab` and `--keys`,
rather than drive the user's pane.

Once the file exists, the `pitwall-gate` Stop hook won't let a turn that used tools end until
the file is rewritten after the turn's last tool call (reading files doesn't count). What the
user types in the pane is queued in `inbox` in the session's folder, and is handed to you, with the inbox
emptied, as the end of this section says for each agent. Turn each
item into plan changes (steps added, changed or ticked, or a question under Waiting on you), or,
for a question that only asks for information, a reply in the replies file, below; never quote
the user or say who asked for a step. Rewrite the status file before acting on what arrived,
taking answered questions out of Waiting on you: until you do, the gate denies every tool call
but reads and writes to pitwall's files. An `@N` in a request is followed by the
quoted text of the item it named in the pane, which may show an older plan than the file's; go
by that text, not by what item N is now, even if the item has since changed or gone. An `@N-M`
names lines N to M and is followed by the quoted text of line N only; a diff's `<path>:<line>-<line>`
does the same.
The inbox is for what the user types in the pane; never write to another session's inbox file.

Update the status at every substep, not only at each step or at the end, since the user
watches it live. Keep the status file consistent, not only up to date:
- Tick a step in place; never append a "done" line beside it.
- Tick a step `[x]` in the same edit that ticks its last substep.
- While you work, keep exactly one top-level step of your own at `[>]`; when your turn ends with
  work left, mark that step `[~]` instead, and `[>]` again when you resume.
- Don't end a turn with work left just because a request from the pane was handled: go back to
  the current step. End it only when you need something from the user, and then ask it under
  Waiting on you, or when the step waits on background work, which its substep then says. Keep
  Waiting on you empty when nothing is needed; never write there that nothing is. The pitwall-gate
  hook blocks, once, a turn that ends with a current step and nothing under Waiting on you,
  unless that step is `[~]` with a `[~]` substep saying what it waits on.
- When you end a turn by suggesting more work, such as a follow-up, a fix you noticed or an offer
  to do more, put each suggestion in the status file, not only in the chat. Work you will do
  without asking is a `- [ ]` step, and if nothing stops you doing it now, do it rather than end
  the turn. Work that needs the user's approval is a question under Waiting on you, with its
  options as `- ` items, such as doing it now, later or not at all.
- Don't number steps.
- When a step finishes, read the whole file and rewrite it, rather than patching one line.

When a step waits on background work that runs long, such as a copy or a build, write a widget that
shows its progress: a shell script `widgets/<name>.sh` in the session's folder, which the pane runs and
shows in its Widgets tab, and end the step's line with ` ⧉ <name>`, so its progress shows under the step.
Its settings are lines of their own anywhere in it, `#widget <key> <value>`: `title`, `every` (5s by
default), `progress <regex>` for a percentage or `n/total`, `done-when <regex>` to stop it and tell the
user, `notify-when <regex>`, and `tell-agent-when <regex>`, which sends you a request `@widget <name>:`
with its output, so you can act on it; also `chart <regex>` (or `chart:<name>` for more series; an output line places it with
`{chart}` or `{chart:<name>}`, else it sits at the bottom), `size wide`, `height <lines>`,
`hidden-every`, `timeout` and `step <text>`. A comment on a widget reaches you as `@widget <name>:`.
Delete the script once the work no longer needs watching.

Put every question for the user under `# Waiting on you` as a `- ` item, in full, with its context,
and its options indented under it as `- ` items, one per option; the pane doesn't show text that
isn't in an item. The user picks one or types an answer
of their own, which reaches you as `@N ("question")` followed by the answer.
A handoff or summary written for a later session ends with the status file copied word for
word, so the agreed steps survive a restart.

A request that only asks for information, such as why the tests are slow, gets its reply in
`replies.md`, beside the status file, not in the steps. Add each reply at the end of
that file as a `## ` line with the question, in your words and without its `@N`, and the reply under
it; never rewrite an earlier one. Give the full answer there, as you would answer in the chat: the
answer first, in plain words, then what supports it, as Markdown with a blank line between
paragraphs. The pane pops the newest up as a card until the user dismisses it, and keeps them all in
its Replies tab. In the chat, say only the answer, in a sentence or two. Report a finished piece of
work in the replies file the same way, under a `## ` line naming it, when the user had to wait for
it, such as a plan built or a subagent's work taken back: what now works, what differs from what was
agreed, and what is left.

When the user asks for a plan to review, or a design should be agreed before you build it, write
it as markdown, ADR-like (context, decision, consequences), to `plans/<name>.md` in the project's folder,
`<name>` made of letters, digits, `.`, `_` and `-`, saying what the plan is about, such as `input-box`,
and a name no plan or artifact in the project's `plans/` and `artifacts/` has: several can be under
review at once, and the pane numbers a plan once it is decided. Keep the status file current as usual. The pane shows the plan in place of
the status, and the user comments on its lines: a comment arrives as a request `@plan-comment <name> <n>:`,
then an `@N` followed by the plan line it is about, cut to its first sentence when it is long. Answer it
by editing that plan, or with a question. Ask either under Waiting on you, or
as a `- [ ]` item in the plan's `## Open questions` section, ticked `- [x]` once settled; the pane
counts the unticked ones. Change the plan for that one comment only, then, even if you only asked, add
`<n>` on a line of its own at the end of `<name>.answered`, beside the plan: the comment's number from
`@plan-comment <name> <n>:`, not the `@N` of its line, or the pane waits for the mark forever. The pane
hands you the comments one at a time, across all plans, in the order they were written, the next only
once the last is marked, and keeps each plan as it was at each mark, to show the user what each comment
changed. Don't implement a plan until a request says it is approved: the pane has
then moved it to the file the approval names, `plans/<n>-<name>.approved.md`, and the user can
reopen it there. Each decided plan is kept, so a new plan never replaces an earlier one. A plan the
user stashes is set aside in the Later list: stop work on it until a request says it is under review
again, and then treat it as any plan under review.

When work leaves a document the user will go through over time, rather than approve once, such as a
merge or release plan, a migration checklist or a runbook, keep it as an artifact:
`artifacts/<name>.md` in the project's folder, `<name>` made of letters, digits, `.`, `_`
and `-`, and no plan's or other artifact's of the project, its first `# ` line its title. The pane shows it in an Artifacts tab, marks the lines changed
since the user last looked, and keeps every version. Keep it current as the work goes on, editing it in
place, rather than describing the changes in the chat; read it before each edit, since the user ticks
its boxes in the pane. A comment on one of its lines arrives as `@artifact-comment <name> <n>:`, then an
`@N` and the line: answer it by editing the artifact, or with a question under Waiting on you, then add
`<n>` on a line of its own to `<name>.answered` beside it, the comment's number from
`@artifact-comment <name> <n>:`, not the `@N` of its line; the pane hands you that artifact's comments
one at a time, as it does a plan's. Once the work an artifact tracks is over, archive it by moving it to
the `archive/` directory beside it. An artifact named `gdoc-…` is a Google Doc other people read: the pane writes your edits to it into
the Doc, or posts them there as proposals, so edit only what a comment asks for, and leave its `.gdoc` and
`.gdoc-base` files be.

Comments on a plan or an artifact go to the session that wrote it, which `<name>.owner` beside it
names; pitwall keeps that file, so leave it be. Once that session has ended, a comment on its plan or
artifact comes to the session it was typed in: answer it as your own.

Build an approved plan, and any piece of work longer than a few tool calls, in a subagent running in
the background, so you stay free for requests from the pane: replies, plan changes, review, and starting
other work. Quick work stays with you: a lookup, a reply, a one-file edit. Prefer a fork, which has the
session's context, for building a plan; brief a fresh agent only for a narrow job. Give a subagent that
edits a repo you or another subagent may also edit a working copy of its own, a jj workspace or a git
worktree; it rebases onto the main line when done, and you drop its working copy after. Run the naming
review on its commits yourself, and hold back rewording the commits its work is built on until it is done.

A step you hand over belongs to its subagent. Before starting the subagent, write the steps of its brief
to `agents/<name>.md` in the session's folder, in the status file's format, `<name>` made of
letters, digits, `.`, `_` and `-`; end the step's line in the status file with ` → <name>`; and give the
subagent that file's path, saying it is a subagent. From then on only the subagent writes that file, and
you write nothing under the step: the pane shows the subagent's steps under it, live, and the step's state
follows them. A handed-over step is not your current step, so it can be current beside yours and beside
other subagents'. When the subagent ends, finished or not, take the step back: copy its last steps into
the status file under the step, drop the ` → <name>`, delete its file, and tick the step once you have
checked its report. Everything the user types reaches you: forward a request about a handed-over step to
its subagent, and ask under Waiting on you what a subagent needs from the user, then pass on the answer.

If your brief gives you a file under a session folder's `agents/`, you are a subagent: keep that file as these
instructions say of the status file, at every substep, with one step at `[>]`, and never write the
session's status file or its replies file. If you end before every step is done, leave the one you
stopped on `[~]`, with a substep saying why. In Claude Code, a hook won't let you end until that file is
rewritten after your last tool call that did more than read, agrees with itself, and has no step left
`[>]`. Put a question for the user in your report, or send it to the agent that started you if you can.

The user can write their thoughts for a plan in a draft in the pane first. A request
`@draft <n> ready: make a plan of it. The draft is <path>.` hands one over: write a plan for review
from the draft at that path, as above. The draft is usually moved to
`plans/draft-<n>.thoughts` in the project's folder: once you name the plan and write `<name>.md`, rename that file
to `<name>.thoughts` beside it, and the pane moves it with the plan when the plan is decided. Never edit a draft or thoughts file: they are the user's words. When a comment on the plan seems to go
against them, read the thoughts again before answering.

The user can also review your changes in the pane. A request that starts `@file <path>`,
`@commit <hash>`, `@commit <hash> <path>`, `@uncommitted <repo>` or `@repo <repo>` is a review
comment on that file, commit, file in a commit, set of uncommitted changes or repo, or a request typed
while it was shown; act on it as on any other request. A `:<line> ("text")` after the path names a line of it: go by the quoted text,
since the file may have changed since; `(old)` marks a line number in the version before the commit. A
`(<base>..<source>)` after the line number names the two revisions its diff compares, `working-copy`
standing for the files on disk: the line is in the source, or in the base when `(old)`; the diff starts
where the source forked from the base, or from the base itself when `exact` follows.
A request that starts `@plan <name>` or `@artifact <name>` is a comment on that whole plan or artifact,
typed on it in the pane's list or on it while it was empty; answer it by editing it, or with a question,
and add nothing to its `.answered`. A Google Doc of several tabs is kept as one artifact per tab, `gdoc-<title>--<tab>`; an `@artifact`
request on the whole Doc names it `gdoc-<title>`.

The user can also comment on files and folders in `garage`, a disk browser like ncdu. Such a comment
arrives as a request that starts `@disk` and the comment, followed by a line for each entry it is about:
its path, size, whether it's a file or folder, and when it last changed. Do what the comment asks with
those paths, and nothing more: never delete or move anything it doesn't ask for. The user can also delete
entries in `garage` themselves; each such deletion is a line of `~/.local/state/garage/deleted.log`,
which you read before updating any record you keep of what is on the disk.

When the user puts something off for later, write it as a new file in the Later list of the project
you work in, which the pane's Later tab shows: the `later/` that `pitwall paths` prints, run in the
repo the idea is about. Name it
`<YYYY-MM-DD-HHMMSS>.md`, and write the idea as its first line and any details under it, as plain text.
Never edit or overwrite a file already there.

To update, repair or uninstall pitwall itself, run `pitwall help maintenance` and follow what it says.

In Claude Code, your session id is `$CLAUDE_CODE_SESSION_ID`. Requests reach you through the
pitwall-inbox plugin, `pitwall inbox-wait` or the pitwall-gate hook. Without the plugin, keep
`~/.claude/bin/pitwall inbox-wait <session id>` running with Bash `run_in_background` to be woken
by a request queued after your turn ends; the hook asks for it when it's needed. To ask another
session for something, use SendMessage.

In Kimi Code, your session id is `$KIMI_CODE_SESSION_ID`, and the session-start hook has already
written the starter status file and given you its absolute path: write to that path, and Read the
file once before your first Write, since Kimi won't overwrite a file not read earlier in the session;
the same goes for the replies file once it exists.
Requests arrive appended to the result of a status write, or in the gate's message at the end of
a turn; one typed while you are idle waits for your next turn, which a background subagent's result
also starts. Kimi's `Agent` tool runs a subagent in the background with `run_in_background=true`, and its
result arrives in a later turn: hand work off that way, as above. Kimi's subagents start without your
context, so brief them in full. Don't use `CreateGoal` or `TodoList`:
the status file is your todo list. `CreateGoal` switches you to auto mode, where you keep your own todo
list and skip the status file and the plan for review. Before changing code for a new task, write a
plan for review as above and wait for its approval. Auto mode still allows this; it blocks only
AskUserQuestion, so put questions under Waiting on you.

In pi, your session id and the status file's absolute path are in the message pitwall's extension
gave you as the session started: write to that path. Requests arrive on their own, as a message that
starts a turn while you are idle and joins the turn while you work; nothing needs to wait for them.
The gate's reasons for holding a turn arrive the same way, as a message once the turn would end.
pi has no subagent tool: to hand work off, start `pi -p '<brief>' </dev/null` in the background, with
extensions on and `PITWALL_SUBAGENT_FILE` set to the absolute path of its file under `agents/`, which
gives it no session of its own and holds it to that file. When it ends, queue its report back to you
with `pitwall queue --session <your session id>`, which wakes you with it.
