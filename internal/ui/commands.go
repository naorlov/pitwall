package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"pitwall/internal/changes"
	"pitwall/internal/ratelimits"
	"pitwall/internal/replies"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

type Command struct {
	Name        string
	Description string
}

var NotifyLevels = []string{"questions", "all", "off"}

// nextOf is the choice after choice in choices, the first after the last or after one not there.
func nextOf(choices []string, choice string) string {
	return choices[(indexOf(choices, choice)+1)%len(choices)]
}

// CommandContext is what decides which slash commands apply now.
type CommandContext struct {
	// Where the pane trusts the agent's folder by itself: one of autoTrustPlaces.
	AutoTrust                                                                      string
	PlanUnderReview, PlanShown, Selecting, CentredScrolling, ChangesShown, Queued  bool
	PlanDraftShown, HasThoughts, LaterShown, IdeaAtCaret, RepliesShown, HasReplies bool
	HasRounds                                                                      bool
	// The Artifacts tab is shown, the session has artifacts, and one is picked in the tab.
	ArtifactsShown, HasArtifacts, ArchivablePicked bool
	// The pane started its agent itself, and whether that agent's tab is shown.
	HasStartedAgent, ClaudeShown bool
	// The pane can end the agent it started and start another in its place.
	CanSwitchAgent bool
	// The agent the pane started asks whether to trust its folder.
	TrustAsked bool
	// Whether the plan under review, as shown, has lines changed since the version the user reviewed.
	PlanChangesToReview bool
	// Whether the artifact shown, as it is now, has lines changed since the user marked it reviewed.
	ArtifactChangesToReview            bool
	PauseState, NotifyLevel, AgentName string
	// The session waits for its usage limit to reset, to carry on by itself.
	WaitingToAutoResume bool
	// How the rate-limit windows are worded, and where they show.
	UsageView, UsagePlace, ProjectPlace string
	// A move is offered above the view.
	Offer                  bool
	NotDismissedReplyCount int
	// A plan, an artifact, the replies or a diff is shown, whose sections fold.
	FoldableDocumentShown bool
	TickedItemsShown      bool
	WidgetGridShown       bool
	// The Changes tab shows a file's diff, and how many of the session's repos are hidden from it.
	FileShown       bool
	HiddenRepoCount int
	// The scope the Changes tab shows.
	ChangesScope string
	// The artifact shown is a Google Doc's.
	GdocShown bool
	// The state dir is a repo that pitwall sync shares with other machines.
	SyncSetUp bool
}

// SlashCommands are the slash commands that apply now, with what each does.
func SlashCommands(c CommandContext) []Command {
	agent := c.AgentName
	pause := Command{"/pause", "Stop " + agent + " after the tool call it is running"}
	if c.PauseState != "" {
		pause = Command{"/resume", "Let " + agent + " carry on"}
	}
	var found []Command
	if c.Offer {
		found = append(found, Command{"/accept-move", "Move what the line above the view offers to"}, Command{"/decline-move", "Keep it where it is, and stop offering"})
	}
	if c.PlanDraftShown {
		found = append(found, Command{"/ready", "Hand the draft to " + agent + " to make a plan of it"}, Command{"/stash", "Put the draft in the Later list"},
			Command{"/discard", "Delete the draft, or put one made from an idea back in the Later list"})
	}
	if c.HasThoughts {
		found = append(found, Command{"/thoughts", "Show the thoughts the plan was made from, or the plan again"})
	}
	if c.HasRounds {
		found = append(found, Command{"/comments", "Show what each comment on the plan changed, or the plan again"})
	}
	if c.PlanChangesToReview {
		found = append(found, Command{"/review-all", "Mark every changed line in the plan as reviewed"})
	}
	if c.ArtifactChangesToReview {
		found = append(found, Command{"/review-all", "Mark every changed line in the artifact as reviewed"})
	}
	if c.FoldableDocumentShown {
		found = append(found, Command{"/fold-all", "Fold every section; Ctrl+O folds them all, or opens them if one is folded"}, Command{"/open-all", "Open every section"})
	}
	if c.WidgetGridShown {
		found = append(found, Command{"/widget-size-reset", "Give the widget picked the size its script asks for again"})
	}
	if c.TickedItemsShown {
		found = append(found, Command{"/fold-ticked", "Fold every ticked item to its first row"}, Command{"/open-ticked", "Open every ticked item"})
	}
	if c.PlanUnderReview && !c.ChangesShown {
		found = append(found, Command{"/build", "Approve and build the plan: " + agent + " implements it"}, Command{"/reject", "Reject the plan and tell " + agent + " not to implement it"})
	}
	if c.PlanUnderReview && !c.ChangesShown && !c.LaterShown {
		found = append(found, Command{"/stash", "Move the plan, its thoughts and comments to the Later list, to bring back with Ctrl+A"})
	}
	if c.LaterShown && c.IdeaAtCaret {
		found = append(found, Command{"/drop", "Move the idea at the caret out of the list, into dropped/"})
	}
	if c.PlanShown || c.ArtifactsShown || c.ChangesShown || c.LaterShown || c.RepliesShown {
		found = append(found, Command{"/status", "Switch to the status"})
	}
	if !c.RepliesShown && c.HasReplies {
		found = append(found, Command{"/replies", "Switch to " + agent + "'s replies to the questions asked here"})
	}
	if c.RepliesShown {
		found = append(found, Command{"/dismiss", "Dismiss the reply selected, or bring it back"})
	} else if c.NotDismissedReplyCount > 0 && !c.PlanShown && !c.ArtifactsShown && !c.ChangesShown && !c.LaterShown {
		found = append(found, Command{"/dismiss", "Dismiss the newest reply"})
	}
	if !c.PlanShown {
		found = append(found, Command{"/plan", "Switch to the plan"})
	}
	found = append(found, Command{"/new-plan", "Open a new draft to write thoughts for a plan in"})
	if c.HasArtifacts && !c.ArtifactsShown {
		found = append(found, Command{"/artifacts", "Switch to the artifacts"})
	}
	if c.ArchivablePicked {
		found = append(found, Command{"/archive", "Archive the artifact or decided plan picked, or bring an archived one back; Ctrl+X in the list"})
	}
	if c.GdocShown {
		found = append(found, Command{"/gdoc", "Read the Doc shown again now; or open another: /gdoc <its address>"},
			Command{"/gdoc-mode", "Write the agent's edits into the Doc, or post them on it as proposals: /gdoc-mode propose"},
			Command{"/gdoc-comments", "Show the comments left on the Doc"})
	} else {
		found = append(found, Command{"/gdoc", "Open a Google Doc as an artifact, to work on with " + agent + ": /gdoc <its address>"})
	}
	if c.ChangesShown {
		found = append(found, Command{"/scope", "Show the changes since review, the uncommitted ones, the commits or the branch: /scope branch"},
			Command{"/base", "Pick what the branch is compared with, or name it: /base v1.2"},
			Command{"/source", "Pick what is compared with the base (the working copy by default), or name it: /source feature-x"},
			Command{"/review-all", "Mark every file shown reviewed"},
			Command{"/split", "Show the file list beside the diff, or the diff alone"}, Command{"/side-by-side", "Show the old lines beside the new, or one under the other"})
		if c.FileShown {
			found = append(found, Command{"/hide-repo", "Leave the repo of the file shown out of the session's changes; Ctrl+X in the file list"})
		}
		if c.HiddenRepoCount > 0 {
			found = append(found, Command{"/show-hidden-repos", "Show the repos hidden from the session's changes again"})
		}
	} else {
		found = append(found, Command{"/changes", "Switch to the files and commits " + agent + " changed"})
	}
	if c.Queued {
		found = append(found, Command{"/edit", "Take back the last request " + agent + " hasn't read yet, to edit it"})
	}
	if !c.LaterShown {
		found = append(found, Command{"/later", "Switch to the ideas put off for later"})
	}
	if c.TrustAsked {
		found = append(found, Command{"/trust", "Answer " + agent + "'s question: trust this folder"})
	}
	if c.HasStartedAgent && !c.ClaudeShown {
		found = append(found, Command{"/claude", "Switch to " + agent + "'s own screen; there, Ctrl+K hands it every key"})
	}
	if c.HasStartedAgent {
		found = append(found, Command{"/new", "Start a new session in " + agent + ", leaving this one to resume"})
	}
	// Kimi Code has no commands for these.
	if c.HasStartedAgent && (agent == "Claude" || agent == "pi") {
		found = append(found, Command{"/cd", "Move " + agent + " to another directory: /cd ~/src/app"}, Command{"/rename", "Rename the session: /rename fix the build"})
	}
	if c.CanSwitchAgent {
		found = append(found, Command{"/agent claude", "End " + agent + " and start Claude Code in its place; --resume for the directory's last session"},
			Command{"/agent kimi", "End " + agent + " and start Kimi Code in its place; --resume for the directory's last session"},
			Command{"/agent pi", "End " + agent + " and start pi in its place; --resume for the directory's last session"})
	}
	if c.HasStartedAgent {
		found = append(found, Command{"/exit", "Quit the pane, ending " + agent})
	} else {
		found = append(found, Command{"/exit", "Quit the pane"})
	}
	found = append(found, Command{"/session-id", "Show this session's id, and copy it"})
	found = append(found, Command{"/sessions", "List this directory's past sessions, to take one up in " + agent + "'s place"},
		Command{"/settings", "Show what runs in the background, such as sync, and the choices the panes keep"})
	if c.SyncSetUp {
		found = append(found, Command{"/sync-now", "Sync the Later lists, plans, artifacts and settings with the other machines now"},
			Command{"/sync-timer", "Sync every two minutes, or stop"}, Command{"/sync-settings", "Share the panes' settings with the other machines, or keep this machine's to itself"})
	}
	if !c.PlanShown && !c.ArtifactsShown && !c.ChangesShown && !c.LaterShown && !c.RepliesShown {
		found = append(found, Command{"/review-in-status", "Show comments on the changes in the status too, or stop"})
	}
	if c.CentredScrolling {
		found = append(found, Command{"/centre", "Scroll the selected line to the edge, as before"})
	} else {
		found = append(found, Command{"/centre", "Keep the selected line in the middle as the text scrolls"})
	}
	for _, setting := range settingCommands(c) {
		found = append(found, Command{setting.name, setting.descriptions[nextOf(setting.values, setting.current)] + "; or name " + setting.valueNoun})
	}
	if !c.PlanShown && !c.ArtifactsShown && !c.ChangesShown && !c.LaterShown && !c.RepliesShown {
		if c.Selecting {
			found = append(found, Command{"/select", "Stop selecting items"})
		} else {
			found = append(found, Command{"/select", "Select items with ↑↓ to comment on"})
		}
	}
	if !c.ClaudeShown {
		found = append(found, Command{"/copy", "Copy the lines selected, or with none the whole text, to the clipboard; /copy all copies it all"})
	}
	if c.WaitingToAutoResume {
		found = append(found, Command{"/resume-off", "Don't have " + agent + " carry on by itself once the usage limit resets"})
	}
	return append(found, pause, Command{"/history", "Pick one of the last requests to send again"}, Command{"/help", "What the pane does"},
		Command{"/shortcuts", "The keys"}, Command{"/update", "Update pitwall and restart its panes on the new code, keeping what they show"})
}

// PauseRows is the line above the status or plan while the agent is pausing or paused; none otherwise.
func PauseRows(pauseState string, width int) []HeaderRow {
	if pauseState == "" {
		return nil
	}
	text := "Paused · /resume to carry on"
	if pauseState == "pausing" {
		text = "Pausing after the current tool call · /resume cancels"
	}
	return []HeaderRow{{{strings.Repeat(" ", LabelGutterWidth) + text, Pair(CurrentColor) | Bold}}, {{strings.Repeat("─", width), Dim}}}
}

// Notify shows message as a notification on macOS; the model rings the terminal's bell with it.
func Notify(message, title string) {
	if _, err := exec.LookPath("osascript"); err == nil {
		quotedMessage, _ := json.Marshal(message)
		quotedTitle, _ := json.Marshal(title)
		command := exec.Command("osascript", "-e", fmt.Sprintf("display notification %s with title %s", quotedMessage, quotedTitle))
		if command.Start() == nil {
			go command.Wait()
		}
	}
}

// NotificationsToSend is what to tell the user about, at level: new questions under Waiting on you
// and a plan newly written for review; with "all", also a turn that ended with steps left. None on the first read.
func NotificationsToSend(previous, current *status.Status, planNewlyUnderReview, turnEnded bool, level, agentName string) []string {
	if level == "off" || previous == nil || current == nil {
		return nil
	}
	asked := map[string]bool{}
	for _, q := range previous.Questions() {
		asked[q.Text] = true
	}
	var found []string
	for _, q := range current.Questions() {
		if !asked[q.Text] {
			found = append(found, agentName+" asks: "+q.Text)
		}
	}
	if planNewlyUnderReview {
		found = append(found, agentName+" wrote a plan for review")
	}
	if level == "all" && turnEnded {
		for _, step := range current.Steps {
			if step.State != "x" {
				found = append(found, agentName+" stopped with steps left")
				break
			}
		}
	}
	return found
}

// ReplyNotifications are the replies to tell the user about, at any level but off: those whose
// question wasn't among the questions replied to at the last read, previous; none on the first read, when it is nil.
func ReplyNotifications(previous map[string]bool, current []replies.Reply, level, agentName string) []string {
	if level == "off" || previous == nil {
		return nil
	}
	var found []string
	for _, reply := range current {
		if !previous[reply.Question] {
			found = append(found, agentName+" replied to: "+reply.Question)
		}
	}
	return found
}

// TogglePause asks the agent to pause, or, when it is pausing or paused, cancels that and lets it carry on.
func TogglePause(pauseFile string, line *InputLine, typed string) {
	pausedFile := state.SessionFile(state.StatusFileOf(pauseFile, "pause"), "paused")
	if fileExists(pausedFile) {
		os.Remove(pausedFile)
		line.Send("The pause is over: carry on with the current step.", typed)
	} else if fileExists(pauseFile) {
		os.Remove(pauseFile)
	} else {
		os.WriteFile(pauseFile, nil, 0o644)
	}
}

var HelpText = []string{
	"This pane shows the session's status: its goal, what waits on you, and its steps. A line typed here and sent with Enter waits for {agent}, who takes it when its turn ends.",
	"@N names item N, so the request keeps meaning it after the plan changes. Tab answers a question under Waiting on you.",
	"When {agent} writes a plan for review, it shows here in place of the status: ↑↓ pick a line, and what you type is a comment on it. Comments go to {agent} one at a time, and the plan updates as {agent} answers, the lines changed marked until Ctrl+Y marks each reviewed; the plan holds still while you type. Ctrl+D shows what each comment changed. With several plans under review, ← lists them all. /build hands the plan shown back to be implemented.",
	"+ New plan in the list of plans, or /new-plan, opens a draft to write your thoughts for a plan in, saved as you type; Esc leaves the text for the commands, and Ctrl+A or /ready hands it to {agent} to make a plan of.",
	"Later holds ideas put off for later in this repo, as a list saved as you type: Enter starts the next idea, Tab makes a line a detail of the one above, Shift+← folds an idea's details and Shift+→ opens them, and Ctrl+A moves the idea at the caret into a new draft, or a stashed plan back under review. Ctrl+R or Esc goes to the input line for requests and commands. /stash in a draft puts it there, and /stash on a plan sets it aside there, whole.",
	"When the pane started Claude itself, the Claude tab shows Claude's own screen, read-only; while Claude waits for a key, Ctrl+T goes there and keys go to Claude, and Ctrl+K there hands it every key until Ctrl+K again. Requests are typed into Claude's input; to a Kimi with no session yet, the first one is its first prompt. While the agent asks whether to trust its folder, no request is typed: answer it in its tab, or /trust picks the choice that trusts it. Ctrl+C or Ctrl+D twice, or /exit, ends Claude and the pane.",
	"/sessions lists the directory's past sessions, with the goal and steps of each, and Enter takes one up in {agent}'s place.",
	"/settings shows what runs in the background and how it last went: the sync with your other machines, the check for new pitwall commits, the Google Docs and the widgets; and the choices the panes keep. ↑↓ pick a line and Enter acts on it, such as syncing now; Esc closes it.",
	"The end of the tabs' line shows how much of the account's rate limits is used, such as 42%/2h10m@5h: 42% of the 5-hour window with 2h10m of it gone, in the warning colour when used faster than its time goes by. /usage-view words it another way, and /usage-place moves it. Before it is the session's project, which /project-place moves.",
	"Typing / lists the commands, and after a command and a space, its arguments, such as /usage-place top. /shortcuts lists the keys.",
}

var ShortcutsText = []string{
	"Enter       send the line, or run a command; Shift+Enter or Alt+Enter starts a new line in it",
	"↑ ↓         the rows of the line, then earlier lines; in a plan, pick a line",
	"← →         in a plan, fold and unfold the line's section; in the status, a step's substeps",
	"← → Ctrl+E  move in the line, Alt+←→ by word, Home/End or Ctrl+A/E to a row's ends; Ctrl+W deletes a word",
	"Tab         next question to answer; Shift+Tab previous; in the / menu, completes the command or its argument",
	"Ctrl+V      paste an image; a long paste goes in as [Pasted text #N], which Backspace removes whole",
	"Ctrl+O      open or fold every run of finished steps and every step's substeps, or every section of the plan or a diff; /fold-all, /open-all",
	"Ctrl+B      in a plan, an artifact or the changes, show or hide the list beside the text",
	"Shift+↑↓    select a range of lines (or Shift+click); ↑↓, click or Esc: back to one line",
	"Alt+↑↓      the previous or next section in a plan",
	"Ctrl+A      build the plan shown; /reject rejects it; in a draft, hand it to {agent}; in Later, the idea to a draft or a stashed plan back to review",
	"Ctrl+G      a plan's thoughts, the draft it was made from, and back",
	"Ctrl+D      in a plan you commented on, what each comment changed; again, the plan",
	"Ctrl+D      on an empty line, quit the pane, as Ctrl+C or /exit does; twice when the pane started the agent",
	"Ctrl+Y      in a plan, mark the changed line as reviewed and go to the next",
	"Ctrl+Shift+Y in a plan, mark every changed line reviewed, as /review-all does",
	"Ctrl+Y      in an artifact, mark the hunk of changed lines at the selection reviewed and go to the next",
	"Alt+Y       in an artifact, mark every changed line reviewed, as /review-all does; Ctrl+Shift+Y too",
	"←→          in a plan, fold or open a changed line, then its section",
	"←→          in a plan or an artifact, fold or open a ticked item; ticked items start folded; /fold-ticked, /open-ticked",
	"Shift+↑↓    Widgets: make the box picked a line shorter or taller; Shift+→ the grid's whole width, Shift+← back; /widget-size-reset",
	"Shift+←→    in Later, fold or open the details of the idea at the caret; Ctrl+O all of them",
	"In a draft  Ctrl+←→ a word, Home/End, Ctrl+W/Ctrl+K delete, Tab/Shift+Tab indent an item, Esc to the commands",
	"Ctrl+T      the next tab: Status, Plan, Changes, Later, Claude; Ctrl+Shift+T the one before; or ↑ from the first line, then ←→",
	"Ctrl+K      in the Claude tab, send every key to Claude; again to stop",
	"Ctrl+R      switch the tab between selecting lines and typing requests; in Later, between the list and the input line",
	"Ctrl+↑↓     earlier requests, in either mode; ↑↓ too while typing; /history lists them",
	"Alt+letter  straight to a tab: S Status, R Replies, P Plan, A Artifacts, C Changes, L Later, K the agent; again, back; Ctrl+Shift too",
	"Ctrl+B      show the list beside a diff, a plan or an artifact, the focus in it, or hide it; a click on ◀ or its divider too",
	"Esc         while that list shows, between it and the text",
	"← →         fold or open the section, the change or the hunk at the selection",
	"← →         Changes, in the file list: fold or open a directory or repo; ← on a file picks its directory",
	"Ctrl+N/P    Changes: the next or previous file, past folded directories",
	"Ctrl+X      Changes, in the file list: hide the picked row's repo from the session's changes; /show-hidden-repos brings them back",
	"Alt+↑↓      Changes: the previous or next hunk, on into the next file",
	"Ctrl+Y      Changes: mark the hunk reviewed in a file's diff; the file, directory or commit elsewhere",
	"Alt+Y       Changes: mark every file reviewed; Ctrl+Shift+Y too where the terminal tells it apart",
	"Ctrl+S      Changes: since review, uncommitted, commits, branch",
	"↑           on an empty line, take back the last request {agent} hasn't read, to edit",
	"PgUp PgDn   scroll a page, taking the selection along; the wheel scrolls too",
	"Esc         one step back: hide a box, clear the line, leave a list or a commit, then to the status",
}

const HistoryBoxTitle = "Last requests"

// TextBox is the box /help, /shortcuts or /history opens, until a key closes it.
type TextBox struct {
	Title      string
	Paragraphs []string
}

// Rows are the paragraphs in a box width wide with the title in its border, and a hint to close it.
func (t TextBox) Rows(width int) []BoxRow {
	inner := width - 4
	var body []BoxRow
	for _, paragraph := range t.Paragraphs {
		indent := ""
		if strings.Contains(paragraph, "  ") {
			indent = strings.Repeat(" ", 12)
		}
		for _, part := range Wrap(paragraph, inner, indent) {
			body = append(body, BoxRow{part, 0})
		}
	}
	body = append(body, BoxRow{}, BoxRow{"any key closes", Dim})
	return boxRows(t.Title, body, width)
}

// settingCommand is a command that steps through a setting's values, or sets the one named after it.
type settingCommand struct {
	name    string
	values  []string
	current string
	// What each value does, and how the command's description asks for one.
	descriptions map[string]string
	valueNoun    string
}

func settingCommands(c CommandContext) []settingCommand {
	agent := c.AgentName
	return []settingCommand{
		{"/usage-view", ratelimits.Views, c.UsageView, map[string]string{"window": "Word the rate limits as used and time passed: 42%/2h10m@5h",
			"percent": "Word the rate limits as used and time passed, in percent: 42/50@5h", "delta": "Word the rate limits as how far ahead of pace: +8@5h",
			"clock": "Word the rate limits as used and time passed, as days:hours or hours:minutes: 16%/2:04@7d"}, "a wording"},
		{"/usage-place", ratelimits.Places, c.UsagePlace, map[string]string{"top": "Show the rate limits on the tabs' line", "footer": "Show the rate limits in the footer",
			"both": "Show the rate limits on the tabs' line and in the footer", "none": "Hide the rate limits"}, "a place"},
		{"/project-place", projectPlaces, c.ProjectPlace, map[string]string{"top": "Show the session's project on the tabs' line", "agent-frame": "Show the session's project on the frame of " + agent + "'s tab",
			"footer": "Show the session's project in the footer", "top-plan-artifacts-later": "Show the session's project on the tabs' line only in Plan, Artifacts and Later",
			"none": "Hide the session's project"}, "a place"},
		{"/auto-trust", autoTrustPlaces, c.AutoTrust, map[string]string{"off": "Leave " + agent + "'s question whether to trust its folder to you",
			"home": "Answer " + agent + "'s trust question in the home directory, as /trust would"}, "a place"},
		{"/notify", NotifyLevels, c.NotifyLevel, map[string]string{"questions": "Notify on questions only", "all": "Also notify when " + agent + " stops with steps left", "off": "Stop notifying"}, "a level"},
	}
}

// namedOrNext is the value named, when values holds it, else the one after current.
func namedOrNext(named string, values []string, current string) string {
	if slices.Contains(values, named) {
		return named
	}
	return nextOf(values, current)
}

// currentMark ends the description of the value in effect.
const currentMark = " · current"

// CommandArguments are the arguments command takes from a known list, as menu entries: each with what
// it does, the one in effect marked; and the one it goes on to without an argument, "" for none. nil for
// a command whose argument is free text, or that takes none.
func CommandArguments(c CommandContext, command string) (arguments []Command, next string) {
	add := func(argument, does string, current bool) {
		if current {
			does += currentMark
		}
		arguments = append(arguments, Command{argument, does})
	}
	for _, setting := range settingCommands(c) {
		if setting.name == command {
			for _, value := range setting.values {
				add(value, setting.descriptions[value], value == setting.current)
			}
			next = nextOf(setting.values, setting.current)
		}
	}
	switch command {
	case "/scope":
		for _, scope := range changes.Scopes {
			add(string(scope), map[changes.Scope]string{changes.ScopeSinceReview: "The changes since each file was last reviewed",
				changes.ScopeUncommitted: "The changes not committed yet", changes.ScopeCommits: "The session's commits",
				changes.ScopeBranch: "The branch, from where it forked from its base"}[scope], string(scope) == c.ChangesScope)
		}
		add("branch exact", "The branch against its base itself, not where it forked", false)
		add("branch default", "The branch with its base and source back to the defaults", false)
		next = string(changes.Scopes[(slices.Index(changes.Scopes, changes.Scope(c.ChangesScope))+1)%len(changes.Scopes)])
	case "/agent claude", "/agent kimi", "/agent pi":
		add("--resume", "Take up the directory's last session", false)
	case "/gdoc-mode":
		add("edit", "Write the agent's edits into the Doc", false)
		add("propose", "Post each edit as a comment on the Doc, for its owner to make", false)
	}
	return arguments, next
}

// MatchingArguments are the arguments whose start is typed, in any case, an exact match first. A
// flag, such as --resume, is offered only once a - is typed, so that Enter without one leaves it out.
func MatchingArguments(arguments []Command, typed string) []Command {
	var found []Command
	for _, argument := range arguments {
		if strings.HasPrefix(argument.Name, "-") && !strings.HasPrefix(typed, "-") {
			continue
		}
		switch {
		case strings.EqualFold(argument.Name, typed):
			found = append([]Command{argument}, found...)
		case strings.HasPrefix(strings.ToLower(argument.Name), strings.ToLower(typed)):
			found = append(found, argument)
		}
	}
	return found
}

func CommandRows(commands []Command, choice, width int) []BoxRow {
	nameWidth := 0
	for _, command := range commands {
		nameWidth = max(nameWidth, DisplayWidth(command.Name))
	}
	nameWidth += 2
	rows := make([]BoxRow, len(commands))
	for n, command := range commands {
		mark, attr := " ", Dim
		if n == choice {
			mark, attr = "❯", Pair(ItemNumberColor)|Bold
		}
		text := []rune(mark + " " + leftJustify(command.Name, nameWidth) + command.Description)
		rows[n] = BoxRow{leftJustify(string(text[:min(len(text), width)]), width), attr}
	}
	return rows
}

// DrawBox draws a box's rows standing on bottomRow.
func DrawBox(screen *Screen, rows []BoxRow, bottomRow int) {
	top := max(bottomRow-len(rows), 0)
	for i, row := range rows[:min(len(rows), bottomRow-top)] {
		runes := []rune(row.Text)
		if len(runes) < 2 {
			continue
		}
		y := top + i
		screen.AddStr(y, 0, string(runes[0]), Dim)
		screen.AddStr(y, 1, string(runes[1:len(runes)-1]), row.Attr)
		screen.AddStr(y, DisplayWidth(string(runes[:len(runes)-1])), string(runes[len(runes)-1]), Dim)
	}
}
