package handover

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pitwall/internal/artifacts"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

func session(t *testing.T, id string) string {
	t.Helper()
	statusFile, err := state.CreateSessionFolder(id, t.TempDir(), "# Goal\nTest\n")
	if err != nil {
		t.Fatal(err)
	}
	return statusFile
}

func newStateDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func queue(t *testing.T, planFile, comment string, at time.Time) {
	t.Helper()
	if _, err := rounds.Update(planFile, func(r *rounds.Rounds) bool {
		r.Queue(comment, "line", "", nil, at)
		return true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCommentsOnTwoPlansAreHandedOverOneAtATimeInTheOrderTheyWereWritten(t *testing.T) {
	newStateDir(t)
	statusFile := session(t, "zz-test-plans")
	cache, input := filepath.Join(plans.PlansDir(statusFile), "cache.md"), filepath.Join(plans.PlansDir(statusFile), "input.md")
	writeFile(t, cache, "# Cache\n")
	writeFile(t, input, "# Input\n")
	start := time.Now()
	queue(t, input, "first", start)
	queue(t, cache, "second", start.Add(time.Second))
	queue(t, input, "third", start.Add(2*time.Second))

	Comments(statusFile, start)
	Comments(statusFile, start)
	if got := state.TakeInbox(statusFile); got != "@plan-comment input 1: first" {
		t.Fatalf("first hand-over: %q", got)
	}
	Comments(statusFile, start)
	if got := state.TakeInbox(statusFile); got != "" {
		t.Fatalf("handed over while one is being answered: %q", got)
	}
	writeFile(t, plans.AnsweredFile(input), "1\n")
	Comments(statusFile, start)
	if got := state.TakeInbox(statusFile); got != "@plan-comment cache 1: second" {
		t.Fatalf("second hand-over: %q", got)
	}
	writeFile(t, plans.AnsweredFile(cache), "1\n")
	Comments(statusFile, start)
	if got := state.TakeInbox(statusFile); got != "@plan-comment input 2: third" {
		t.Fatalf("third hand-over: %q", got)
	}
	if owner := state.Owner(plans.OwnerFile(input)); owner != "zz-test-plans" {
		t.Fatalf("the plan no session owned is owned by %q", owner)
	}
}

func TestCommentsOnAnotherSessionsPlanAreTakenOverOnceItEnds(t *testing.T) {
	newStateDir(t)
	statusFile := session(t, "zz-test-mine")
	plan := filepath.Join(plans.PlansDir(statusFile), "theirs.md")
	writeFile(t, plan, "# Theirs\n")
	state.SetOwner(plans.OwnerFile(plan), "zz-test-theirs")
	queue(t, plan, "why?", time.Now())
	record := filepath.Join(os.Getenv("HOME"), ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid()))
	writeFile(t, record, `{"sessionId":"zz-test-theirs"}`)
	Comments(statusFile, time.Now())
	if got := state.TakeInbox(statusFile); got != "" {
		t.Fatalf("the plan of a session that runs was handed over: %q", got)
	}
	os.Remove(record)
	Comments(statusFile, time.Now())
	if got := state.TakeInbox(statusFile); got != "@plan-comment theirs 1: why?" {
		t.Fatalf("hand-over once its session ended: %q", got)
	}
	if owner := state.Owner(plans.OwnerFile(plan)); owner != "zz-test-mine" {
		t.Fatalf("the plan is owned by %q", owner)
	}
}

func TestArtifactCommentsGoToTheOwningSessionAndAreTakenOverOnceItEnds(t *testing.T) {
	newStateDir(t)
	statusFile := session(t, "zz-test-reader")
	artifact := filepath.Join(artifacts.Dir(statusFile), "merge.md")
	writeFile(t, artifact, "# Merge\n\n- [ ] ai-01\n")
	state.SetOwner(artifacts.OwnerFile(artifact), "zz-test-writer")
	if _, err := rounds.UpdateRoundsFile(artifacts.RoundsFile(artifact), func(r *rounds.Rounds) bool {
		r.Queue("why first?", "- [ ] ai-01", "", nil, time.Now())
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if owns, _ := ClaimIfOwnerNotRunning(statusFile, artifacts.OwnerFile(artifact), func(string) bool { return true }); owns {
		t.Fatal("took over an artifact whose session runs")
	}
	// zz-test-writer runs nowhere, so this session takes the artifact over.
	Comments(statusFile, time.Now())
	if got := state.TakeInbox(statusFile); got != "@artifact-comment merge 1: why first?" {
		t.Fatalf("hand-over: %q", got)
	}
	if owner := state.Owner(artifacts.OwnerFile(artifact)); owner != "zz-test-reader" {
		t.Fatalf("the artifact is owned by %q", owner)
	}
}

// A pane from a build that still hands over comments itself does it each frame, as below, while the
// Stop hook and pitwall inbox-wait do too: each comment must still reach the agent once, one at a time.
func TestAnOlderPaneAndTheStopHookNeverHandOverTheSameCommentTwice(t *testing.T) {
	newStateDir(t)
	statusFile := session(t, "zz-test-race")
	plan := filepath.Join(plans.PlansDir(statusFile), "plan.md")
	artifact := filepath.Join(artifacts.Dir(statusFile), "merge.md")
	writeFile(t, plan, "# Plan\n")
	writeFile(t, artifact, "# Merge\n")
	state.SetOwner(plans.OwnerFile(plan), "zz-test-race")
	state.SetOwner(artifacts.OwnerFile(artifact), "zz-test-race")
	const comments = 5
	start := time.Now()
	for i := range comments {
		queue(t, plan, "plan comment", start.Add(time.Duration(i)*time.Second))
		rounds.UpdateRoundsFile(artifacts.RoundsFile(artifact), func(r *rounds.Rounds) bool {
			r.Queue("artifact comment", "line", "", nil, start)
			return true
		})
	}
	inbox := state.SessionFile(statusFile, "inbox")
	paneThatHandsOver := func() {
		text, _ := os.ReadFile(plan)
		var round *rounds.Round
		if !rounds.Read(plan).IsAnswering() {
			rounds.Update(plan, func(r *rounds.Rounds) bool {
				if !r.IsAnswering() {
					round = r.HandOverNext(string(text), time.Now())
				}
				return round != nil
			})
		}
		if round != nil {
			state.AppendRequest(inbox, rounds.Request(plans.Name(plan), *round))
		}
		var next *rounds.Round
		rounds.UpdateRoundsFile(artifacts.RoundsFile(artifact), func(r *rounds.Rounds) (changed bool) {
			next, changed = r.Advance("# Merge\n", rounds.AnsweredNumbersIn(artifacts.AnsweredFile(artifact)), time.Now())
			return changed
		})
		if next != nil {
			state.AppendRequest(inbox, artifacts.Request(artifacts.Name(artifact), next.Number, next.Comment))
		}
	}
	var handedOver []string
	for answered := 1; answered <= comments; answered++ {
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if i%2 == 0 {
					paneThatHandsOver()
				} else {
					Comments(statusFile, time.Now())
				}
			})
		}
		wg.Wait()
		requests := strings.Split(state.TakeInbox(statusFile), "\n")
		if len(requests) != 2 {
			t.Fatalf("not one comment on each at a time: %q", requests)
		}
		handedOver = append(handedOver, requests...)
		var marks strings.Builder
		for n := 1; n <= answered; n++ {
			marks.WriteString(strconv.Itoa(n) + "\n")
		}
		writeFile(t, plans.AnsweredFile(plan), marks.String())
		writeFile(t, artifacts.AnsweredFile(artifact), marks.String())
	}
	seen := map[string]bool{}
	for _, request := range handedOver {
		if seen[request] {
			t.Fatalf("%q was handed over twice; all: %q", request, handedOver)
		}
		seen[request] = true
	}
	if len(seen) != 2*comments {
		t.Fatalf("handed over %d comments, not %d: %q", len(seen), 2*comments, handedOver)
	}
}
