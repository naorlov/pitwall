package ui

import (
	"slices"
	"strings"
	"testing"
)

func TestASettingsCommandListsItsValuesAfterASpaceAndSetsTheOneChosen(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Resize(140, testHeight)
	p.WaitFor(contains("Step 0"))
	// After the name and a space, the values, the one in effect marked; the one the command would step to is chosen.
	p.Type("/usage-place ")
	text := p.WaitFor(contains("Show the rate limits in the footer", "Hide the rate limits"))
	if !strings.Contains(text, "top     Show the rate limits on the tabs' line · current") || !strings.Contains(text, "❯ footer") {
		t.Fatalf("menu:\n%s", text)
	}
	p.Press("Enter")
	p.WaitFor(func(string) bool { return readSettings(p.model.settingsFile).UsagePlace == "footer" })

	// Typed, the values that start with it; Tab completes the one chosen, and Enter sets it.
	p.Type("/usage-place n")
	p.WaitFor(contains("❯ none"))
	p.Press("Tab")
	if p.model.line.Draft != "/usage-place none" {
		t.Fatalf("Tab completed %q", p.model.line.Draft)
	}
	p.Press("Enter")
	p.WaitFor(func(string) bool { return readSettings(p.model.settingsFile).UsagePlace == "none" })

	// Without a value the command steps on, as before; a value it doesn't know is stepped over too.
	p.Type("/usage-place")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return readSettings(p.model.settingsFile).UsagePlace == "top" })
	p.Type("/usage-place nowhere")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Hide the rate limits") })
	p.Press("Enter")
	p.WaitFor(func(string) bool { return readSettings(p.model.settingsFile).UsagePlace == "footer" })
}

func TestScopeListsTheScopesAfterASpace(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	p.Open()
	p.Resize(140, testHeight)
	p.Press("C-t", "C-t")
	p.WaitFor(contains("Since review"))
	p.Type("/scope ")
	p.WaitFor(contains("since_review", "The changes since each file was last reviewed · current", "❯ uncommitted", "branch exact", "branch default"))
	p.Type("com")
	p.Press("Enter")
	p.WaitFor(contains("Commits"))
	if p.model.changesScope != "commits" {
		t.Fatalf("scope %q", p.model.changesScope)
	}
}

func TestMatchingArgumentsPutsAnExactMatchFirstAndHidesFlagsUntilADash(t *testing.T) {
	names := func(found []Command) []string {
		var names []string
		for _, command := range found {
			names = append(names, command.Name)
		}
		return names
	}
	arguments := []Command{{"top-plan-artifacts-later", ""}, {"top", ""}, {"footer", ""}, {"--resume", ""}}
	for typed, want := range map[string][]string{
		"":     {"top-plan-artifacts-later", "top", "footer"},
		"TO":   {"top-plan-artifacts-later", "top"},
		"top":  {"top", "top-plan-artifacts-later"},
		"-":    {"--resume"},
		"nope": nil,
	} {
		if got := names(MatchingArguments(arguments, typed)); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", typed, got, want)
		}
	}
}

func TestCommandArgumentsMarkTheValueInEffectAndNameTheNext(t *testing.T) {
	arguments, next := CommandArguments(CommandContext{NotifyLevel: "all", AgentName: "Claude"}, "/notify")
	if next != "off" || len(arguments) != 3 || !strings.HasSuffix(arguments[1].Description, currentMark) || strings.HasSuffix(arguments[0].Description, currentMark) {
		t.Fatalf("next %q, arguments %+v", next, arguments)
	}
	if arguments, _ := CommandArguments(CommandContext{}, "/rename"); arguments != nil {
		t.Fatalf("/rename takes free text, not %+v", arguments)
	}
	if arguments, next := CommandArguments(CommandContext{}, "/agent kimi"); next != "" || len(arguments) != 1 || arguments[0].Name != "--resume" {
		t.Fatalf("/agent kimi: next %q, %+v", next, arguments)
	}
}
