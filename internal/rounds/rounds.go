// Package rounds follows the comments on a plan under review, one round a comment: the pane hands
// them to the agent one at a time, in the order they were written, and keeps the plan's text when
// each was handed over and when the agent marked it answered, so every change belongs to one comment.
package rounds

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"pitwall/internal/plans"
	"pitwall/internal/state"
)

// Round is one comment on the plan and what the agent changed for it. A round not yet handed over
// has no PlanBefore; one handed over and not yet answered has no PlanAfter.
type Round struct {
	Number int `json:"number"`
	// Comment is the request as the agent gets it, its @N followed by the line's text, without the number.
	Comment string `json:"comment"`
	// Line is the text of the plan line the comment is about, as the user saw it.
	Line       string    `json:"line"`
	Written    time.Time `json:"written"`
	PlanBefore *string   `json:"planBefore,omitempty"`
	HandedOver time.Time `json:"handedOver,omitzero"`
	PlanAfter  *string   `json:"planAfter,omitempty"`
	Answered   time.Time `json:"answered,omitzero"`
}

func (r Round) Waiting() bool    { return r.PlanBefore == nil }
func (r Round) Answering() bool  { return r.PlanBefore != nil && r.PlanAfter == nil }
func (r Round) IsAnswered() bool { return r.PlanAfter != nil }

// PlanVersion is a text of the plan and when it was taken.
type PlanVersion struct {
	Text string    `json:"text"`
	Time time.Time `json:"time"`
}

// Rounds are a plan's rounds, oldest first, and the versions the Plan tab shows them against.
type Rounds struct {
	Rounds []Round `json:"rounds"`
	// Reviewed is the plan as the user has reviewed it: the plan shown marks the
	// lines changed since, and the user takes each change into it once reviewed. The first comment
	// sets it from the version shown; nil before.
	Reviewed *PlanVersion `json:"reviewed,omitempty"`
}

// File is where a plan's rounds are kept.
func File(planFile string) string { return plans.RoundsFile(planFile) }

// AnsweredFile is where the agent marks a plan comment answered, by adding its number on a line of its own.
func AnsweredFile(statusFile string) string { return state.SessionFile(statusFile, "plan.answered") }

type cachedRounds struct {
	size    int64
	modTime time.Time
	rounds  Rounds
}

// The rounds files last read, by path: the pane reads the plan's every frame, and a long review's
// file takes milliseconds to decode.
var (
	roundsCache   = map[string]cachedRounds{}
	roundsCacheMu sync.Mutex
)

// Read is the plan's rounds, none when it has no rounds file.
func Read(planFile string) Rounds { return ReadRoundsFile(File(planFile)) }

// ReadRoundsFile is the rounds kept in path, none when there is no such file.
func ReadRoundsFile(path string) Rounds {
	info, err := os.Stat(path)
	if err != nil {
		return Rounds{}
	}
	roundsCacheMu.Lock()
	cached, ok := roundsCache[path]
	roundsCacheMu.Unlock()
	if !ok || cached.size != info.Size() || !cached.modTime.Equal(info.ModTime()) {
		cached = cachedRounds{info.Size(), info.ModTime(), decode(path)}
		roundsCacheMu.Lock()
		roundsCache[path] = cached
		roundsCacheMu.Unlock()
	}
	// The caller's copy: Advance, Queue and the review of a change edit the rounds they are given.
	found := Rounds{Rounds: slices.Clone(cached.rounds.Rounds)}
	if reviewed := cached.rounds.Reviewed; reviewed != nil {
		found.Reviewed = &PlanVersion{reviewed.Text, reviewed.Time}
	}
	return found
}

func decode(path string) Rounds {
	var found Rounds
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &found)
		// Written before the reviewed version replaced the last read one.
		var older struct {
			LastRead *PlanVersion `json:"lastRead"`
		}
		if found.Reviewed == nil && json.Unmarshal(data, &older) == nil {
			found.Reviewed = older.LastRead
		}
	}
	return found
}

// Write keeps the rounds beside the plan.
func (r Rounds) Write(planFile string) error { return r.WriteRoundsFile(File(planFile)) }

// WriteRoundsFile keeps the rounds in file, replacing it whole so a reader never sees half of it.
func (r Rounds) WriteRoundsFile(file string) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".writing", data, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".writing", file)
}

// Update changes the plan's rounds as UpdateRoundsFile does.
func Update(planFile string, change func(*Rounds) bool) (Rounds, error) {
	return UpdateRoundsFile(File(planFile), change)
}

// UpdateRoundsFile gives change the rounds kept in file, read afresh, and keeps them when change says
// it changed them, all under a lock on file's directory that every writer of a rounds file takes, so
// that none writes over a change another made meanwhile. It gives the rounds as they are kept.
func UpdateRoundsFile(file string, change func(*Rounds) bool) (Rounds, error) {
	dir, err := os.Open(filepath.Dir(file))
	if err != nil {
		return Rounds{}, err
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return Rounds{}, err
	}
	defer syscall.Flock(int(dir.Fd()), syscall.LOCK_UN)
	r := decode(file)
	if !change(&r) {
		return r, nil
	}
	return r, r.WriteRoundsFile(file)
}

// RequeueAnswering makes the round being answered wait to be handed over again, as to a session taking the
// comments over from one that ended without answering it.
func (r *Rounds) RequeueAnswering() {
	for i := range r.Rounds {
		if r.Rounds[i].Answering() {
			r.Rounds[i].PlanBefore, r.Rounds[i].HandedOver = nil, time.Time{}
		}
	}
}

// AnsweredNumbersIn are the numbers the agent has marked answered in file, one on a line.
func AnsweredNumbersIn(file string) map[int]bool {
	found := map[int]bool{}
	data, _ := os.ReadFile(file)
	for _, line := range strings.Split(string(data), "\n") {
		if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))); err == nil {
			found[n] = true
		}
	}
	return found
}

// A comment on an artifact is drawn and taken back like one on a plan; a comment on the older
// single-plan file `<session id>.plan` may name no plan.
var requestPattern = regexp.MustCompile(`^@(?:plan-comment(?: \S+)?|artifact-comment \S+) (\d+): ?`)

// Request is the line the agent gets for a round on the plan named planName: the plan's name and the
// round's number, then the comment.
func Request(planName string, round Round) string {
	return "@plan-comment " + planName + " " + strconv.Itoa(round.Number) + ": " + round.Comment
}

// ParsePlanComment is the round number a plan comment's request starts with, and the comment after
// it; false for a request that isn't a plan comment.
func ParsePlanComment(request string) (int, string, bool) {
	match := requestPattern.FindStringSubmatchIndex(request)
	if match == nil {
		return 0, request, false
	}
	n, _ := strconv.Atoi(request[match[2]:match[3]])
	return n, request[match[1]:], true
}

// Queue adds a comment on the plan as the last round, to be handed over in its turn. The first
// sets the reviewed version: shown is the plan's text the user read and commented on. Its number
// is one no round has had in the session, earlier plans' included, so a mark left in the answered
// file never answers it.
func (r *Rounds) Queue(comment, line, shown string, answered map[int]bool, now time.Time) Round {
	number := 1
	for _, round := range r.Rounds {
		number = max(number, round.Number+1)
	}
	for n := range answered {
		number = max(number, n+1)
	}
	if r.Reviewed == nil {
		r.Reviewed = &PlanVersion{shown, now}
	}
	round := Round{Number: number, Comment: comment, Line: line, Written: now}
	r.Rounds = append(r.Rounds, round)
	return round
}

// Advance takes the agent's answered marks: the round being answered gets the plan's text as its
// result once marked. Then, with no round being answered, the next one waiting starts from the
// plan's text and is returned, for the caller to hand over. changed says whether to write them.
func (r *Rounds) Advance(planText string, answered map[int]bool, now time.Time) (next *Round, changed bool) {
	changed = r.RecordAnswered(planText, answered, now)
	if r.IsAnswering() {
		return nil, changed
	}
	if next = r.HandOverNext(planText, now); next != nil {
		changed = true
	}
	return next, changed
}

// RecordAnswered gives the round being answered the plan's text as its result once marked, and says
// whether it did.
func (r *Rounds) RecordAnswered(planText string, answered map[int]bool, now time.Time) (changed bool) {
	for i := range r.Rounds {
		round := &r.Rounds[i]
		if round.Answering() && answered[round.Number] {
			text := planText
			round.PlanAfter, round.Answered, changed = &text, now, true
		}
	}
	return changed
}

// IsAnswering is whether a round has been handed over and not yet answered.
func (r Rounds) IsAnswering() bool { return slices.ContainsFunc(r.Rounds, Round.Answering) }

// NextWaiting is the first round not yet handed over, nil with none.
func (r Rounds) NextWaiting() *Round {
	if i := slices.IndexFunc(r.Rounds, Round.Waiting); i >= 0 {
		return &r.Rounds[i]
	}
	return nil
}

// HandOverNext starts the first round waiting from the plan's text and returns it, nil with none.
func (r *Rounds) HandOverNext(planText string, now time.Time) *Round {
	round := r.NextWaiting()
	if round != nil {
		text := planText
		round.PlanBefore, round.HandedOver = &text, now
	}
	return round
}

// Waiting are the rounds not yet handed over.
func (r Rounds) Waiting() []Round {
	var found []Round
	for _, round := range r.Rounds {
		if round.Waiting() {
			found = append(found, round)
		}
	}
	return found
}

// RoundsSince are the rounds written from a version's time on: those the Plan tab's header counts.
func (r Rounds) RoundsSince(since time.Time) []Round {
	var found []Round
	for _, round := range r.Rounds {
		if !round.Written.Before(since) {
			found = append(found, round)
		}
	}
	return found
}

// AllAnswered is whether every comment on the plan is answered, and there is at least one.
func (r Rounds) AllAnswered() bool {
	return len(r.Rounds) > 0 && !slices.ContainsFunc(r.Rounds, func(round Round) bool { return !round.IsAnswered() })
}

// RenumberUnansweredForReview readies a stashed plan's rounds to come back under review, maybe in another
// session: the comments not answered waiting to be handed over again, under
// numbers neither the rounds nor that session's answered marks have used, so no mark answers them.
func (r *Rounds) RenumberUnansweredForReview(answered map[int]bool) {
	next := 1
	for _, round := range r.Rounds {
		next = max(next, round.Number+1)
	}
	for n := range answered {
		next = max(next, n+1)
	}
	for i := range r.Rounds {
		if round := &r.Rounds[i]; !round.IsAnswered() {
			round.Number, round.PlanBefore, round.HandedOver = next, nil, time.Time{}
			next++
		}
	}
}
