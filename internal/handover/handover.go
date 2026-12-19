// Package handover hands the agent the comments on its plans under review and on the project's
// artifacts, one at a time, each once it has marked the last answered. Whatever delivers the user's
// requests runs it, the Stop hook and pitwall inbox-wait, and so does whatever queues a comment, so
// that no pane needs to be open.
package handover

import (
	"os"
	"slices"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// Comments hands the session whose status file this is the next comment on its plans under review,
// one at a time across them in the order they were written, and the next on each artifact it owns or
// that no running session owns, which it then takes over; each goes to its inbox. It first takes the
// agent's answered marks, giving the comment being answered the document's text as its result.
func Comments(statusFile string, now time.Time) {
	if !state.Exists(statusFile) {
		return
	}
	planComments(statusFile, plans.PlansUnderReview(statusFile), now)
	for _, file := range artifacts.Files(statusFile) {
		artifactComments(statusFile, file, now)
	}
}

// RecordAnswered gives each comment on the plans being answered, and on the artifacts, the
// document's text as its result once the agent has marked it, handing none over: what the pane does
// every frame, so an answer shows at once.
func RecordAnswered(planFiles, artifactFiles []string, now time.Time) {
	for _, file := range planFiles {
		recordAnswered(file, plans.RoundsFile(file), plans.AnsweredFile(file), now)
	}
	for _, file := range artifactFiles {
		recordAnswered(file, artifacts.RoundsFile(file), artifacts.AnsweredFile(file), now)
	}
}

func recordAnswered(file, roundsFile, answeredFile string, now time.Time) {
	r := rounds.ReadRoundsFile(roundsFile)
	text, err := os.ReadFile(file)
	if !r.IsAnswering() || err != nil {
		return
	}
	answered := rounds.AnsweredNumbersIn(answeredFile)
	// Read every frame, the rounds are changed only once they need to be.
	if r.RecordAnswered(string(text), answered, now) {
		rounds.UpdateRoundsFile(roundsFile, func(r *rounds.Rounds) bool { return r.RecordAnswered(string(text), answered, now) })
	}
}

func planComments(statusFile string, planFiles []string, now time.Time) {
	texts := map[string]string{}
	found := map[string]rounds.Rounds{}
	for _, file := range planFiles {
		r := rounds.Read(file)
		text, err := os.ReadFile(file)
		if len(r.Rounds) == 0 || err != nil {
			continue
		}
		texts[file], found[file] = string(text), r
		answered := rounds.AnsweredNumbersIn(plans.AnsweredFile(file))
		if r.RecordAnswered(string(text), answered, now) {
			found[file], _ = rounds.Update(file, func(r *rounds.Rounds) bool { return r.RecordAnswered(string(text), answered, now) })
		}
	}
	next := ""
	for file, r := range found {
		if r.IsAnswering() {
			return
		}
		if waiting := r.NextWaiting(); waiting != nil && (next == "" || waiting.Written.Before(found[next].NextWaiting().Written)) {
			next = file
		}
	}
	if next == "" {
		return
	}
	var round *rounds.Round
	rounds.Update(next, func(r *rounds.Rounds) bool {
		// Checked again under the lock every writer of the plans' rounds takes, so that of two
		// processes handing over at once, a pane from a build that still hands over comments itself
		// among them, only one does.
		if !r.IsAnswering() && !slices.ContainsFunc(planFiles, func(other string) bool { return other != next && rounds.Read(other).IsAnswering() }) {
			round = r.HandOverNext(texts[next], now)
		}
		return round != nil
	})
	if round == nil {
		return
	}
	// The session given a comment on a plan no running session owns, such as one written on another
	// machine, owns it from then on, so the rest go to the same agent.
	if owner := state.Owner(plans.OwnerFile(next)); state.InSessionFolder(statusFile) && owner != state.SessionIDOf(statusFile) {
		state.SetOwner(plans.OwnerFile(next), state.SessionIDOf(statusFile))
	}
	state.AppendRequest(state.SessionFile(statusFile, "inbox"), rounds.Request(plans.Name(next), *round))
}

func artifactComments(statusFile, file string, now time.Time) {
	roundsFile := artifacts.RoundsFile(file)
	if !slices.ContainsFunc(rounds.ReadRoundsFile(roundsFile).Rounds, func(round rounds.Round) bool { return !round.IsAnswered() }) {
		return
	}
	owns, tookOver := ClaimIfOwnerNotRunning(statusFile, artifacts.OwnerFile(file), agents.SessionRunning)
	text, err := os.ReadFile(file)
	if !owns || err != nil {
		return
	}
	answered := rounds.AnsweredNumbersIn(artifacts.AnsweredFile(file))
	var next *rounds.Round
	rounds.UpdateRoundsFile(roundsFile, func(r *rounds.Rounds) (changed bool) {
		if tookOver {
			r.RequeueAnswering()
		}
		next, changed = r.Advance(string(text), answered, now)
		return changed
	})
	if next != nil {
		state.AppendRequest(state.SessionFile(statusFile, "inbox"), artifacts.Request(artifacts.Name(file), next.Number, next.Comment))
	}
}

// WaitingPlanComments hands the agent, at once, the comments on a plan under review it hasn't had
// yet: it is being decided, after which none is handed over.
func WaitingPlanComments(statusFile, planFile string, now time.Time) {
	text, err := os.ReadFile(planFile)
	if len(rounds.Read(planFile).Waiting()) == 0 || err != nil {
		return
	}
	var handedOver []rounds.Round
	rounds.Update(planFile, func(r *rounds.Rounds) bool {
		for i := range r.Rounds {
			if round := &r.Rounds[i]; round.Waiting() {
				planBefore := string(text)
				round.PlanBefore, round.HandedOver = &planBefore, now
				handedOver = append(handedOver, *round)
			}
		}
		return len(handedOver) > 0
	})
	for _, round := range handedOver {
		state.AppendRequest(state.SessionFile(statusFile, "inbox"), rounds.Request(plans.Name(planFile), round))
	}
}

// ClaimIfOwnerNotRunning is whether the session whose status file this is hands over the comments on
// the plan or artifact whose owner file this is: when the session owns it, or when no session that
// still runs owns it, which the session then claims. tookOver is whether it took them over just now, when an
// answer its last owner never gave is to be asked of it (Rounds.RequeueAnswering). Before session
// folders, every session's are its own.
func ClaimIfOwnerNotRunning(statusFile, ownerFile string, isRunning func(string) bool) (owns, tookOver bool) {
	if !state.InSessionFolder(statusFile) {
		return true, false
	}
	sessionID := state.SessionIDOf(statusFile)
	owner := state.Owner(ownerFile)
	if owner == sessionID {
		return true, false
	}
	if owner != "" && isRunning(owner) || state.SetOwner(ownerFile, sessionID) != nil {
		return false, false
	}
	return true, true
}
