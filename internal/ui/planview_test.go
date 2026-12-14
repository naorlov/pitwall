package ui

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

type caseAttr struct {
	Bold, Dim, Underline, Reverse bool
	Pair                          int
}

func (a caseAttr) attr() Attr {
	attr := Pair(a.Pair)
	for flag, on := range map[Attr]bool{Bold: a.Bold, Dim: a.Dim, Underline: a.Underline, Reverse: a.Reverse} {
		if on {
			attr |= flag
		}
	}
	return attr
}

// The cases are render_plan's own results in the Python viewer, on generated plans, diffs and options.
func TestRenderPlanDrawsAsThePythonViewerDid(t *testing.T) {
	data, err := os.ReadFile("testdata/render_plan.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text     string
		First    []string
		Requests map[string][][3]json.RawMessage
		Options  struct {
			Numbered         bool
			Selected         int
			Mentioned        []int
			Folded           []string
			PlainSubheadings bool `json:"plain_subheadings"`
			DiffColours      bool `json:"diff_colours"`
		}
		Rows []struct {
			Text       string
			Attr       caseAttr
			Label      string
			MarginNote string `json:"margin_note"`
			Hanging    *string
		}
		NumberedItems []string `json:"numbered_items"`
		Items         []string
		HeadingOf     []int `json:"heading_of"`
		Selected      int
		ItemRows      []int `json:"item_rows"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for n, c := range cases {
		requests := map[string][]RequestLine{}
		for item, lines := range c.Requests {
			for _, line := range lines {
				var request RequestLine
				var a caseAttr
				json.Unmarshal(line[0], &request.Text)
				json.Unmarshal(line[1], &a)
				json.Unmarshal(line[2], &request.MarginNote)
				request.Attr = a.attr()
				requests[item] = append(requests[item], request)
			}
		}
		folded := map[string]bool{}
		for _, heading := range c.Options.Folded {
			folded[heading] = true
		}
		got := RenderPlan(c.Text, slices.Clone(c.First), PlanRenderOptions{
			Numbered: c.Options.Numbered, RequestLinesByItem: requests, Selected: c.Options.Selected, Mentioned: c.Options.Mentioned,
			FoldedSections: folded, PlainSubheadings: c.Options.PlainSubheadings, IsDiff: c.Options.DiffColours,
		})
		if len(got.Rows) != len(c.Rows) {
			t.Errorf("case %d: %d rows, want %d\n%q", n, len(got.Rows), len(c.Rows), c.Text)
			continue
		}
		for i, want := range c.Rows {
			row := got.Rows[i]
			hanging := ""
			if row.HangingIndent != nil {
				hanging = *row.HangingIndent
			}
			wantHanging := ""
			if want.Hanging != nil {
				wantHanging = *want.Hanging
			}
			if row.Text != want.Text || row.Attr != want.Attr.attr() || row.Label != want.Label || row.MarginNote != want.MarginNote || hanging != wantHanging {
				t.Errorf("case %d row %d: %q %v %q %q %q, want %q %v %q %q %q", n, i, row.Text, row.Attr, row.Label, row.MarginNote, hanging, want.Text, want.Attr.attr(), want.Label, want.MarginNote, wantHanging)
			}
		}
		if !slices.Equal(got.NumberedItems, c.NumberedItems) || !slices.Equal(got.SelectableLines, c.Items) || !slices.Equal(got.HeadingOf, c.HeadingOf) || got.Selected != c.Selected || !slices.Equal(got.SelectableLineRows, c.ItemRows) {
			t.Errorf("case %d: items %q headings %v selected %d rows %v, want %q %v %d %v", n, got.SelectableLines, got.HeadingOf, got.Selected, got.SelectableLineRows, c.Items, c.HeadingOf, c.Selected, c.ItemRows)
		}
	}
}

func TestHeadingsWithoutUnderlineAreDrawnWithoutUnderline(t *testing.T) {
	got := RenderPlan("## Not yet dismissed\n\nAnswer.\n\n## Dismissed\n\nAnswer.\n", nil, PlanRenderOptions{
		Selected: -1, HeadingsWithoutUnderline: map[string]bool{"## Dismissed": true},
	})
	underlined := map[string]bool{}
	for _, row := range got.Rows {
		if strings.Contains(row.Text, "dismissed") || strings.Contains(row.Text, "Dismissed") {
			underlined[strings.TrimSpace(row.Text)] = row.Attr&Underline != 0
		}
	}
	if !underlined["Not yet dismissed"] || underlined["Dismissed"] || len(underlined) != 2 {
		t.Errorf("underlined headings: %v", underlined)
	}
}
