package rounds

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommentsAreHandedOverOneAtATimeTheNextOnceTheLastIsMarkedAnswered(t *testing.T) {
	now := time.Date(2026, 12, 9, 1, 17, 0, 0, time.UTC)
	var r Rounds
	r.Queue(`@3 ("Step one") shorter`, "Step one", "v1", nil, now)
	r.Queue(`@4 ("Step two") drop it`, "Step two", "v2", nil, now.Add(time.Second))
	next, changed := r.Advance("v1", nil, now)
	if next == nil || next.Number != 1 || !changed || *next.PlanBefore != "v1" {
		t.Fatalf("the first comment is handed over: %+v", next)
	}
	if next, _ := r.Advance("v2", nil, now); next != nil {
		t.Fatalf("nothing more is handed over before the first is answered: %+v", next)
	}
	next, _ = r.Advance("v2", map[int]bool{1: true}, now)
	if *r.Rounds[0].PlanAfter != "v2" || next == nil || next.Number != 2 || *next.PlanBefore != "v2" {
		t.Fatalf("answered, the first round ends where the second starts: %+v", r.Rounds)
	}
	if got := Request("input-box", *next); got != `@plan-comment input-box 2: @4 ("Step two") drop it` {
		t.Fatalf("Request = %q", got)
	}
	for _, request := range []string{Request("input-box", *next), `@plan-comment 2: @4 ("Step two") drop it`} {
		if n, comment, ok := ParsePlanComment(request); !ok || n != 2 || comment != `@4 ("Step two") drop it` {
			t.Fatalf("ParsePlanComment(%q) = %d %q %v", request, n, comment, ok)
		}
	}
}

func TestReviewedVersionIsSetByFirstCommentAndKeptAfterwards(t *testing.T) {
	now := time.Date(2026, 12, 9, 1, 17, 0, 0, time.UTC)
	var r Rounds
	r.Queue("a", "A", "v1", nil, now)
	r.Queue("b", "B", "v2", nil, now)
	if r.Reviewed == nil || r.Reviewed.Text != "v1" {
		t.Fatalf("the first comment doesn't set the reviewed version from the one shown: %+v", r.Reviewed)
	}
	if got := len(r.RoundsSince(r.Reviewed.Time)); got != 2 {
		t.Fatalf("the header counts the comments since the reviewed version: %d", got)
	}
	r.Queue("c", "C", "v3", nil, now.Add(time.Minute))
	if r.Reviewed == nil || r.Reviewed.Text != "v1" {
		t.Fatalf("the next comment keeps the reviewed version: %+v", r.Reviewed)
	}
	if got := r.RoundsSince(now.Add(time.Minute)); len(got) != 1 || got[0].Comment != "c" {
		t.Fatalf("RoundsSince = %+v", got)
	}
}

func TestARoundsFileWithTheOldLastReadKeyReadsItAsReviewed(t *testing.T) {
	planFile := filepath.Join(t.TempDir(), "s.plan")
	os.WriteFile(File(planFile), []byte(`{"rounds": [], "lastRead": {"text": "v1", "time": "2026-12-09T01:17:00Z"}}`), 0o644)
	if got := Read(planFile); got.Reviewed == nil || got.Reviewed.Text != "v1" {
		t.Fatalf("Read = %+v", got)
	}
}

func TestARoundsFileWithAPinnedVersionReadsAndWritesWithoutIt(t *testing.T) {
	planFile := filepath.Join(t.TempDir(), "s.plan")
	os.WriteFile(File(planFile), []byte(`{"rounds": [{"number": 1, "comment": "a"}], "pinned": {"text": "v0", "time": "2026-12-09T01:17:00Z"}, "reviewed": {"text": "v1", "time": "2026-12-09T01:17:00Z"}}`), 0o644)
	r := Read(planFile)
	if len(r.Rounds) != 1 || r.Reviewed == nil || r.Reviewed.Text != "v1" {
		t.Fatalf("Read = %+v", r)
	}
	r.Write(planFile)
	if data, _ := os.ReadFile(File(planFile)); strings.Contains(string(data), "pinned") {
		t.Fatalf("the pinned version is written back: %s", data)
	}
}

func TestRoundsAndAnsweredMarksAreReadFromTheirFiles(t *testing.T) {
	dir := t.TempDir()
	statusFile := filepath.Join(dir, "s.md")
	planFile := filepath.Join(dir, "s.plan")
	var r Rounds
	r.Queue("a", "A", "v1", nil, time.Now())
	if err := r.Write(planFile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "s.plan.rounds.json")); err != nil {
		t.Fatal(err)
	}
	if got := Read(planFile); len(got.Rounds) != 1 || got.Rounds[0].Comment != "a" {
		t.Fatalf("Read = %+v", got)
	}
	if got := File(filepath.Join(dir, "s.plan.2.approved")); got != filepath.Join(dir, "s.plan.2.rounds.json") {
		t.Fatalf("a decided plan's rounds: %s", got)
	}
	os.WriteFile(AnsweredFile(statusFile), []byte("1\n#3\n\nnot a number\n"), 0o644)
	answered := AnsweredNumbersIn(AnsweredFile(statusFile))
	if !answered[1] || !answered[3] || len(answered) != 2 {
		t.Fatalf("AnsweredNumbersIn = %v", answered)
	}
	if round := (&Rounds{}).Queue("b", "B", "v1", answered, time.Now()); round.Number != 4 {
		t.Fatalf("a new plan's first comment is numbered %d, which a mark left for an earlier plan answers", round.Number)
	}
}

func TestRenumberUnansweredForReviewHandsCommentsOverAgainUnderNumbersNotUsed(t *testing.T) {
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	before, after := "# Plan\n", "# Plan\n\nMore\n"
	r := Rounds{
		Rounds: []Round{
			{Number: 1, Comment: "a", Written: at, PlanBefore: &before, HandedOver: at, PlanAfter: &after, Answered: at},
			{Number: 2, Comment: "b", Written: at, PlanBefore: &after, HandedOver: at},
			{Number: 3, Comment: "c", Written: at},
		},
	}
	r.RenumberUnansweredForReview(map[int]bool{2: true, 5: true})
	if got := r.Rounds; got[0].Number != 1 || !got[0].IsAnswered() || got[1].Number != 6 || !got[1].Waiting() || got[2].Number != 7 || !got[2].Waiting() {
		t.Errorf("rounds = %+v", got)
	}
}

func TestUpdateRereadsTheFileAndLosesNoConcurrentChange(t *testing.T) {
	plan := filepath.Join(t.TempDir(), "plan.md")
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	var r Rounds
	r.Queue("first", "A", "v1", nil, now)
	r.Write(plan)
	stale := Read(plan)
	var queued Rounds
	queued.Queue("first", "A", "v1", nil, now)
	queued.Queue("second", "B", "v1", nil, now)
	queued.Write(plan)
	stale.Rounds[0].Comment = "lost"
	kept, err := Update(plan, func(r *Rounds) bool { return len(r.Rounds) == 2 })
	if err != nil || len(kept.Rounds) != 2 || kept.Rounds[0].Comment != "first" {
		t.Fatalf("the update didn't start from the rounds as kept: %+v, %v", kept.Rounds, err)
	}
	done := make(chan error)
	for range 20 {
		go func() {
			_, err := Update(plan, func(r *Rounds) bool {
				r.Queue("more", "C", "v1", nil, now)
				return true
			})
			done <- err
		}()
	}
	for range 20 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := len(Read(plan).Rounds); got != 22 {
		t.Fatalf("%d rounds kept of 22 written", got)
	}
}
