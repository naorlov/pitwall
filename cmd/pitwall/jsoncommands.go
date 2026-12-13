package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/changes"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/replies"
	"pitwall/internal/rounds"
	"pitwall/internal/sessionlist"
	"pitwall/internal/state"
	"pitwall/internal/status"
	"pitwall/internal/ui"
)

// The JSON commands print what a tab of the pane shows, for a front end not written in Go to draw it.

type sessionJSON struct {
	ID            string    `json:"id"`
	Agent         string    `json:"agent"`
	Title         string    `json:"title"`
	Goal          string    `json:"goal"`
	LastActive    time.Time `json:"lastActive"`
	Live          bool      `json:"live"`
	Resumable     bool      `json:"resumable"`
	StepsDone     int       `json:"stepsDone"`
	StepCount     int       `json:"stepCount"`
	QuestionCount int       `json:"questionCount"`
}

type statusJSON struct {
	SessionID      string           `json:"sessionId"`
	StatusFile     string           `json:"statusFile"`
	Progress       string           `json:"progress"`
	Contradictions []string         `json:"contradictions"`
	Questions      []questionJSON   `json:"questions"`
	Lines          []statusLineJSON `json:"lines"`
	Queued         []string         `json:"queued"`
}

type questionJSON struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

type statusLineJSON struct {
	Kind                string     `json:"kind"`
	Text                string     `json:"text"`
	Number              int        `json:"number,omitempty"`
	State               string     `json:"state,omitempty"`
	Contradicted        bool       `json:"contradicted,omitempty"`
	FoldKey             string     `json:"foldKey,omitempty"`
	MarginNote          string     `json:"marginNote,omitempty"`
	Subagent            string     `json:"subagent,omitempty"`
	SubagentFileWritten *time.Time `json:"subagentFileWritten,omitempty"`
}

var statusLineKinds = map[status.LineKind]string{
	status.Blank: "blank", status.GoalLine: "goal", status.WaitingHeading: "waitingHeading", status.QuestionLine: "question",
	status.OptionLine: "option", status.PickedOptionLine: "option", status.StepLine: "step", status.FoldLine: "fold", status.SubagentLine: "subagent",
}

type replyJSON struct {
	Question  string `json:"question"`
	Text      string `json:"text"`
	Dismissed bool   `json:"dismissed"`
}

type documentJSON struct {
	Name             string            `json:"name"`
	File             string            `json:"file"`
	Title            string            `json:"title"`
	Text             string            `json:"text"`
	Owner            string            `json:"owner,omitempty"`
	CommentableLines []commentableJSON `json:"commentableLines"`
	Rounds           []roundJSON       `json:"rounds"`
	ReviewedText     *string           `json:"reviewedText,omitempty"`
	// Each by its line in Text, as the Plan and Artifacts tabs mark them.
	ChangesSinceReviewed []lineChangeJSON `json:"changesSinceReviewed"`
}

type commentableJSON struct {
	LineNumber     int    `json:"lineNumber"`
	LastLineNumber int    `json:"lastLineNumber"`
	Text           string `json:"text"`
	Number         int    `json:"number"`
}

type roundJSON struct {
	Number             int        `json:"number"`
	Comment            string     `json:"comment"`
	Line               string     `json:"line"`
	State              string     `json:"state"`
	Written            time.Time  `json:"written"`
	HandedOver         *time.Time `json:"handedOver,omitempty"`
	Answered           *time.Time `json:"answered,omitempty"`
	TextWhenHandedOver *string    `json:"textWhenHandedOver,omitempty"`
	TextWhenAnswered   *string    `json:"textWhenAnswered,omitempty"`
}

// lineChangeJSON is a line added, changed or removed since the review, at LineNumber of the text, or
// for a removed one after it, 0 for the top.
type lineChangeJSON struct {
	Kind       string `json:"kind"`
	Old        string `json:"old,omitempty"`
	New        string `json:"new,omitempty"`
	LineNumber int    `json:"lineNumber"`
}

type planJSON struct {
	documentJSON
	State         string `json:"state"`
	DecidedNumber int    `json:"decidedNumber,omitempty"`
	OpenQuestions int    `json:"openQuestions"`
	Thoughts      string `json:"thoughts,omitempty"`
}

type artifactJSON struct {
	documentJSON
	Archived bool          `json:"archived"`
	Versions []versionJSON `json:"versions"`
}

type versionJSON struct {
	Time time.Time `json:"time"`
	Text string    `json:"text,omitempty"`
}

type ideaJSON struct {
	File        string `json:"file"`
	Title       string `json:"title"`
	Text        string `json:"text"`
	StashedPlan string `json:"stashedPlan,omitempty"`
}

type changesJSON struct {
	Scope                   string     `json:"scope"`
	Repos                   []repoJSON `json:"repos"`
	HiddenRepos             []string   `json:"hiddenRepos"`
	SessionWorkingDirectory string     `json:"sessionWorkingDirectory"`
}

type repoJSON struct {
	Root        string            `json:"root"`
	StartCommit string            `json:"startCommit,omitempty"`
	BranchRange *branchRangeJSON  `json:"branchRange,omitempty"`
	Files       []changedFileJSON `json:"files"`
	Commits     []commitJSON      `json:"commits"`
}

type branchRangeJSON struct {
	BaseRef         string `json:"baseRef"`
	BaseCommit      string `json:"baseCommit"`
	MissingRevision string `json:"missingRevision,omitempty"`
	Source          string `json:"source,omitempty"`
	SourceCommit    string `json:"sourceCommit,omitempty"`
	Exact           bool   `json:"exact"`
	// Whether the range differs from the defaults.
	Chosen bool `json:"chosen"`
}

type revisionJSON struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type changedFileJSON struct {
	Path     string `json:"path"`
	Counts   string `json:"counts"`
	Base     string `json:"base,omitempty"`
	Source   string `json:"source,omitempty"`
	Reviewed bool   `json:"reviewed"`
	Diff     string `json:"diff,omitempty"`
}

type commitJSON struct {
	Hash    string            `json:"hash"`
	Subject string            `json:"subject"`
	Files   []changedFileJSON `json:"files"`
	Diff    string            `json:"diff,omitempty"`
}

// readCommand prints what is asked for as JSON: one of status, replies, plans, artifacts, later or
// changes, given --json; ok is false for arguments it doesn't take.
func readCommand(what string, args []string) (code int, ok bool) {
	flags := flag.NewFlagSet(what, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "")
	sessionID := flags.String("session", "", "")
	var opened repeated
	flags.Var(&opened, "open", "")
	scope := flags.String("scope", string(changes.ScopeSinceReview), "")
	withVersions := flags.Bool("versions", false, "")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !*asJSON {
		return 0, false
	}
	fail := func(err error) (int, bool) {
		fmt.Fprintf(os.Stderr, "pitwall %s: %v\n", what, err)
		return 1, true
	}
	if what == "later" {
		cwd, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		return printJSON(laterJSON(later.IdeasDir(state.Dir(), cwd))), true
	}
	statusFile, err := sessionStatusFile(*sessionID)
	if err != nil {
		return fail(err)
	}
	switch what {
	case "status":
		return printJSON(readStatus(statusFile, opened)), true
	case "replies":
		return printJSON(readReplies(statusFile)), true
	case "plans":
		return printJSON(readPlans(statusFile)), true
	case "artifacts":
		return printJSON(readArtifacts(statusFile, *withVersions)), true
	case "changes":
		if !slices.Contains(changes.Scopes, changes.Scope(*scope)) {
			return fail(fmt.Errorf("no scope %q", *scope))
		}
		return printJSON(readChanges(statusFile, changes.Scope(*scope), time.Now())), true
	}
	return 0, false
}

// revisionsCommand prints as JSON what the /base or /source menu offers in the repo; ok is false for
// arguments it doesn't take.
func revisionsCommand(args []string) (code int, ok bool) {
	flags := flag.NewFlagSet("revisions", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "")
	side := flags.String("side", "base", "")
	if flags.Parse(args) != nil || flags.NArg() != 1 || !*asJSON || *side != "base" && *side != "source" {
		return 0, false
	}
	if info, err := os.Stat(flags.Arg(0)); err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "pitwall revisions: no directory %s\n", flags.Arg(0))
		return 1, true
	}
	offered := []revisionJSON{}
	for _, revision := range changes.OfferedRevisions(flags.Arg(0), *side) {
		offered = append(offered, revisionJSON{revision.Name, revision.Label})
	}
	return printJSON(offered), true
}

// repeated is a flag given any number of times.
type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ",") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

// sessionStatusFile is the status file of the session given, or else of the session the command
// runs in.
func sessionStatusFile(sessionID string) (string, error) {
	id := cmp.Or(sessionID, os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("KIMI_CODE_SESSION_ID"))
	if id == "" {
		return "", errors.New("no session given with --session, and none in $CLAUDE_CODE_SESSION_ID or $KIMI_CODE_SESSION_ID")
	}
	statusFile := state.StatusFile(id)
	if !state.Exists(statusFile) {
		return "", fmt.Errorf("session %s has no status file", id)
	}
	return statusFile, nil
}

func printJSON(value any) int {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall:", err)
		return 1
	}
	return 0
}

func sessionsJSON(sessions []sessionlist.Session) []sessionJSON {
	found := []sessionJSON{}
	for _, s := range sessions {
		found = append(found, sessionJSON{s.ID, s.Agent, s.Title, s.Goal, s.LastActive, s.Live, s.Resumable, s.StepsDone, s.StepCount, s.QuestionCount})
	}
	return found
}

// statusLayout is the status as the Status tab lays it out with the folds given opened, and what each
// @N names in it, which a request typed against it is expanded by.
func statusLayout(statusFile string, opened []string) (status.Status, []status.Line, []string) {
	text, _ := os.ReadFile(statusFile)
	s := status.Parse(string(text))
	s.ReadSubagentFiles(statusFile)
	openedFolds := map[string]bool{}
	for _, key := range opened {
		openedFolds[key] = true
	}
	lines := status.Layout(s, status.LayoutOptions{Width: math.MaxInt32, OpenedFolds: openedFolds})
	var numbered []string
	for _, line := range lines {
		if line.IsItem() {
			numbered = append(numbered, line.Item)
		}
	}
	return s, lines, numbered
}

func readStatus(statusFile string, opened []string) statusJSON {
	s, lines, _ := statusLayout(statusFile, opened)
	read := statusJSON{SessionID: state.SessionIDOf(statusFile), StatusFile: statusFile, Progress: s.Progress(),
		Contradictions: nonNil(s.Contradictions()), Questions: []questionJSON{}, Lines: []statusLineJSON{}, Queued: queuedRequests(statusFile)}
	for _, question := range s.Questions() {
		read.Questions = append(read.Questions, questionJSON{question.Text, nonNil(question.Options)})
	}
	number := 0
	for _, line := range lines {
		shown := statusLineJSON{Kind: statusLineKinds[line.Kind], Text: line.Text, State: line.State, Contradicted: line.Contradicted,
			FoldKey: line.FoldKey, MarginNote: line.MarginNote, Subagent: line.Subagent}
		if line.IsItem() {
			number++
			shown.Number = number
		}
		if !line.SubagentFileMtime.IsZero() {
			shown.SubagentFileWritten = &line.SubagentFileMtime
		}
		read.Lines = append(read.Lines, shown)
	}
	return read
}

// nonNil is the slice, or an empty one for nil, so that JSON has [] rather than null for none.
func nonNil[T any](found []T) []T {
	if found == nil {
		return []T{}
	}
	return found
}

// queuedRequests are the requests in the session's inbox, which its agent hasn't been given yet.
func queuedRequests(statusFile string) []string {
	text, _ := os.ReadFile(state.SessionFile(statusFile, "inbox"))
	queued := []string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(text), "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, state.RequestLineIndent); ok && len(queued) > 0 {
			queued[len(queued)-1] += "\n" + rest
		} else if line != "" {
			queued = append(queued, line)
		}
	}
	return queued
}

func readReplies(statusFile string) []replyJSON {
	dismissed := replies.DismissedQuestions(statusFile)
	found := []replyJSON{}
	for _, reply := range replies.Read(statusFile) {
		found = append(found, replyJSON{reply.Question, reply.Text, dismissed[reply.Question]})
	}
	return found
}

// document is a plan or an artifact as it is read, with the lines that take a comment numbered on from
// the session's goal and questions when it takes comments.
func document(statusFile, file, name, title, roundsFile, ownerFile string, takesComments bool, reviewedText *string) documentJSON {
	text, _ := os.ReadFile(file)
	read := documentJSON{Name: name, File: file, Title: title, Text: string(text), Owner: state.Owner(ownerFile),
		CommentableLines: []commentableJSON{}, Rounds: []roundJSON{}, ReviewedText: reviewedText, ChangesSinceReviewed: []lineChangeJSON{}}
	lines := ui.CommentableLines(string(text))
	if takesComments {
		before := len(ui.GoalAndWaitingOnYouItems(statusFile))
		for i, line := range lines {
			read.CommentableLines = append(read.CommentableLines, commentableJSON{line.LineNumber, line.LastLineNumber, line.Text, before + i + 1})
		}
	}
	for _, round := range rounds.ReadRoundsFile(roundsFile).Rounds {
		shown := roundJSON{Number: round.Number, Comment: round.Comment, Line: round.Line, State: "waiting", Written: round.Written,
			TextWhenHandedOver: round.PlanBefore, TextWhenAnswered: round.PlanAfter}
		switch {
		case round.IsAnswered():
			shown.State = "answered"
		case round.Answering():
			shown.State = "answering"
		}
		if !round.HandedOver.IsZero() {
			shown.HandedOver = &round.HandedOver
		}
		if !round.Answered.IsZero() {
			shown.Answered = &round.Answered
		}
		read.Rounds = append(read.Rounds, shown)
	}
	if reviewedText != nil {
		for _, change := range rounds.CompareLines(lineTexts(ui.CommentableLines(*reviewedText)), lineTexts(lines)).Changes {
			lineNumber := 0
			if change.NewIndex >= 0 {
				lineNumber = lines[change.NewIndex].LineNumber
			}
			read.ChangesSinceReviewed = append(read.ChangesSinceReviewed, lineChangeJSON{string(change.Kind), change.Old, change.New, lineNumber})
		}
	}
	return read
}

func lineTexts(lines []ui.CommentableLine) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = line.Text
	}
	return texts
}

func readPlans(statusFile string) []planJSON {
	found := []planJSON{}
	for _, file := range plans.SessionPlanFiles(statusFile) {
		planState, _ := plans.StateOf(file)
		underReview := planState == plans.States[".md"]
		var reviewedText *string
		if r := rounds.Read(file).Reviewed; r != nil {
			reviewedText = &r.Text
		}
		plan := planJSON{documentJSON: document(statusFile, file, plans.Name(file), plans.Title(file), plans.RoundsFile(file), plans.OwnerFile(file), underReview, reviewedText),
			State: strings.ToLower(strings.ReplaceAll(planState.Label, " ", "-")), DecidedNumber: plans.DecidedNumber(file)}
		plan.OpenQuestions = plans.OpenQuestionCount(plan.Text)
		if thoughts, err := os.ReadFile(plans.ThoughtsFile(file)); err == nil {
			plan.Thoughts = string(thoughts)
		}
		found = append(found, plan)
	}
	return found
}

func readArtifacts(statusFile string, withVersions bool) []artifactJSON {
	found := []artifactJSON{}
	for _, file := range slices.Concat(artifacts.Files(statusFile), artifacts.ArchivedFiles(statusFile)) {
		var reviewedText *string
		if text, ok := artifacts.Reviewed(file); ok {
			reviewedText = &text
		}
		archived := artifacts.IsArchived(file)
		artifact := artifactJSON{documentJSON: document(statusFile, file, artifacts.Name(file), artifacts.Title(file), artifacts.RoundsFile(file), artifacts.OwnerFile(file), !archived, reviewedText),
			Archived: archived, Versions: []versionJSON{}}
		for _, version := range artifacts.Versions(file) {
			shown := versionJSON{Time: version.Time}
			if withVersions {
				shown.Text = version.Text
			}
			artifact.Versions = append(artifact.Versions, shown)
		}
		found = append(found, artifact)
	}
	return found
}

func laterJSON(ideasDir string) []ideaJSON {
	found := []ideaJSON{}
	if ideasDir == "" {
		return found
	}
	for _, file := range later.IdeaFiles(ideasDir) {
		text, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		title, _, _ := strings.Cut(string(text), "\n")
		idea := ideaJSON{File: file, Title: title, Text: string(text)}
		if stashed := filepath.Join(later.StashedPlanDir(file), later.StashedPlanFile); state.Exists(stashed) {
			idea.StashedPlan = stashed
		}
		found = append(found, idea)
	}
	return found
}

func readChanges(statusFile string, scope changes.Scope, now time.Time) changesJSON {
	id := state.SessionIDOf(statusFile)
	session := changes.NewSession(id, agents.IsKimiSession(id), changes.DefaultDirs())
	repos := session.Read(statusFile, now)
	snapshot := session.Snapshot()
	read := changesJSON{Scope: string(scope), Repos: []repoJSON{}, HiddenRepos: nonNil(snapshot.HiddenRepos), SessionWorkingDirectory: snapshot.LatestCwd}
	for _, repo := range repos {
		shown := repoJSON{Root: repo.Root, StartCommit: snapshot.StartCommits[repo.Root], Files: []changedFileJSON{}, Commits: []commitJSON{}}
		if r, ok := snapshot.BranchRanges[repo.Root]; ok {
			shown.BranchRange = &branchRangeJSON{r.BaseRef, r.BaseCommit, r.MissingRevision, r.Source, r.SourceCommit, r.Exact, r.Chosen}
		}
		for _, file := range changes.FilesInScope([]changes.RepoChanges{repo}, scope) {
			shown.Files = append(shown.Files, changedFileJSON{file.Path, file.Counts(), file.Base, file.Source, file.Reviewed, changes.FileDiff(file, scope)})
		}
		for _, commit := range repo.Commits {
			listed := commitJSON{Hash: commit.Hash, Subject: commit.Subject, Files: []changedFileJSON{}}
			for _, file := range commit.Files {
				listed.Files = append(listed.Files, changedFileJSON{Path: file.Path, Counts: file.Counts()})
			}
			if scope == changes.ScopeCommits {
				listed.Diff = changes.Git(repo.Root, "show", "--format=", "--no-renames", commit.Hash)
			}
			shown.Commits = append(shown.Commits, listed)
		}
		read.Repos = append(read.Repos, shown)
	}
	return read
}
