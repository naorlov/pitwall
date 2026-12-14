package gdoc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle is the part of Google the client uses, over one Doc whose tabs are each kept as its text,
// one paragraph a line, and each paragraph's style. Its text is ASCII, so a rune is a UTF-16 unit. The
// first tab's fields are the Doc's own; more are the tabs after it.
type fakeGoogle struct {
	mu sync.Mutex
	fakeTab
	more     []*fakeTab
	revision int
	owned    bool
	editor   string
	comments []Comment
	// underlinedWords are words the Doc underlines wherever they are.
	underlinedWords []string
	// beforeWrite runs at the start of each batchUpdate, as someone else editing in between.
	beforeWrite func(*fakeGoogle)
	refreshes   int
	writes      int
}

type fakeTab struct {
	id, title string
	depth     int
	text      string
	headings  []int
	bullets   []bool
}

func newFakeGoogle(paragraphs ...string) *fakeGoogle {
	g := &fakeGoogle{owned: true, editor: "Ann", fakeTab: newFakeTab("t.0", "Tab 1", 0, paragraphs...)}
	return g
}

// newFakeTab is a tab of paragraphs, # before one for each heading level and * for a bullet.
func newFakeTab(id, title string, depth int, paragraphs ...string) fakeTab {
	g := fakeTab{id: id, title: title, depth: depth}
	for _, paragraph := range paragraphs {
		heading := 0
		for strings.HasPrefix(paragraph, "#") {
			heading, paragraph = heading+1, paragraph[1:]
		}
		bullet := strings.HasPrefix(paragraph, "* ")
		g.text += strings.TrimPrefix(strings.TrimSpace(paragraph), "* ") + "\n"
		g.headings, g.bullets = append(g.headings, heading), append(g.bullets, bullet)
	}
	return g
}

func (g *fakeGoogle) tabs() []*fakeTab { return append([]*fakeTab{&g.fakeTab}, g.more...) }

func (g *fakeTab) paragraphs() []string {
	return strings.Split(strings.TrimSuffix(g.text, "\n"), "\n")
}

// markdown is the tab as TabMarkdown should give it.
func (g *fakeTab) markdown() string {
	var out strings.Builder
	for i, paragraph := range g.paragraphs() {
		if i > 0 {
			out.WriteString("\n")
			if !(g.bullets[i] && g.bullets[i-1]) {
				out.WriteString("\n")
			}
		}
		if g.headings[i] > 0 {
			out.WriteString(strings.Repeat("#", g.headings[i]) + " ")
		}
		if g.bullets[i] {
			out.WriteString("* ")
		}
		out.WriteString(paragraph)
	}
	return out.String() + "\n"
}

// paragraphAt is the paragraph holding the character at index, counted from 1 as the Docs API does.
func (g *fakeTab) paragraphAt(index int) int { return strings.Count(g.text[:index-1], "\n") }

func (g *fakeTab) apply(request map[string]any) error {
	number := func(v any) int { return int(v.(float64)) }
	rangeOf := func(r any) (int, int) {
		m := r.(map[string]any)
		return number(m["startIndex"]), number(m["endIndex"])
	}
	for kind, body := range request {
		b := body.(map[string]any)
		switch kind {
		case "insertText":
			at, text := number(b["location"].(map[string]any)["index"]), b["text"].(string)
			if at < 1 || at > len(g.text) {
				return fmt.Errorf("insert at %d out of range", at)
			}
			p := g.paragraphAt(at)
			for range strings.Count(text, "\n") {
				g.headings = append(g.headings[:p+1], g.headings[p:]...)
				g.bullets = append(g.bullets[:p+1], g.bullets[p:]...)
			}
			g.text = g.text[:at-1] + text + g.text[at-1:]
		case "deleteContentRange":
			start, end := rangeOf(b["range"])
			if start < 1 || end > len(g.text) || start >= end {
				return fmt.Errorf("delete %d..%d out of range of %d", start, end, len(g.text))
			}
			p, merged := g.paragraphAt(start), strings.Count(g.text[start-1:end-1], "\n")
			g.headings = append(g.headings[:p+1], g.headings[p+1+merged:]...)
			g.bullets = append(g.bullets[:p+1], g.bullets[p+1+merged:]...)
			g.text = g.text[:start-1] + g.text[end-1:]
		case "updateParagraphStyle", "createParagraphBullets", "deleteParagraphBullets":
			start, end := rangeOf(b["range"])
			for p := g.paragraphAt(start); p <= g.paragraphAt(max(start, end-1)) && p < len(g.headings); p++ {
				switch kind {
				case "updateParagraphStyle":
					g.headings[p] = headingLevel(b["paragraphStyle"].(map[string]any)["namedStyleType"].(string))
				case "createParagraphBullets":
					g.bullets[p] = true
				default:
					g.bullets[p] = false
				}
			}
		case "updateTextStyle":
		default:
			return fmt.Errorf("unknown request %s", kind)
		}
	}
	return nil
}

func (g *fakeGoogle) document() map[string]any {
	var tabs []map[string]any
	var parents []map[string]any
	for _, tab := range g.tabs() {
		var content []map[string]any
		at := 1
		for i, paragraph := range tab.paragraphs() {
			element := map[string]any{"startIndex": at, "endIndex": at + len(paragraph) + 1, "paragraph": map[string]any{
				"elements":       g.runs(paragraph + "\n"),
				"paragraphStyle": map[string]any{"namedStyleType": namedStyle(tab.headings[i])},
			}}
			if tab.bullets[i] {
				element["paragraph"].(map[string]any)["bullet"] = map[string]any{"listId": "l"}
			}
			content = append(content, element)
			at += len(paragraph) + 1
		}
		docTab := map[string]any{
			"tabProperties": map[string]any{"tabId": tab.id, "title": tab.title},
			"documentTab":   map[string]any{"body": map[string]any{"content": content}, "lists": map[string]any{"l": map[string]any{"listProperties": map[string]any{"nestingLevels": []map[string]any{{"glyphSymbol": "●"}}}}}},
		}
		parents = append(parents[:tab.depth], docTab)
		if tab.depth == 0 {
			tabs = append(tabs, docTab)
		} else {
			parent := parents[tab.depth-1]
			children, _ := parent["childTabs"].([]map[string]any)
			parent["childTabs"] = append(children, docTab)
		}
	}
	return map[string]any{"title": "Notes", "revisionId": g.revisionID(), "tabs": tabs}
}

func (g *fakeGoogle) runs(text string) []map[string]any {
	var runs []map[string]any
	for text != "" {
		at, word := len(text), ""
		for _, w := range g.underlinedWords {
			if i := strings.Index(text, w); i >= 0 && i < at {
				at, word = i, w
			}
		}
		if at > 0 {
			runs = append(runs, map[string]any{"textRun": map[string]any{"content": text[:at]}})
		}
		if word != "" {
			runs = append(runs, map[string]any{"textRun": map[string]any{"content": word, "textStyle": map[string]any{"underline": true}}})
		}
		text = text[at+len(word):]
	}
	return runs
}

// tabOf is the tab a request names, as the Docs API does: the first when it names none.
func (g *fakeGoogle) tabOf(request map[string]any) (*fakeTab, error) {
	id := ""
	for _, body := range request {
		for _, key := range []string{"range", "location"} {
			if at, ok := body.(map[string]any)[key].(map[string]any); ok && at["tabId"] != nil {
				id = at["tabId"].(string)
			}
		}
	}
	for _, tab := range g.tabs() {
		if tab.id == id || id == "" {
			return tab, nil
		}
	}
	return nil, fmt.Errorf("no tab %q", id)
}

func (g *fakeGoogle) revisionID() string { return fmt.Sprintf("rev%d", g.revision) }

func (g *fakeGoogle) edit(change func(*fakeGoogle)) {
	g.mu.Lock()
	change(g)
	g.revision++
	g.mu.Unlock()
}

func (g *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reply := func(value any) { json.NewEncoder(w).Encode(value) }
	fail := func(code int, status, message string) {
		w.WriteHeader(code)
		reply(map[string]any{"error": map[string]any{"code": code, "status": status, "message": message}})
	}
	if r.URL.Path == "/token" {
		g.refreshes++
		reply(map[string]any{"access_token": fmt.Sprintf("access%d", g.refreshes), "expires_in": 3600})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer access") {
		fail(401, "UNAUTHENTICATED", "no token")
		return
	}
	path := r.URL.Path
	switch {
	case path == "/drive/v3/files/doc1" && r.Method == "GET":
		reply(map[string]any{"name": "Team Notes", "ownedByMe": g.owned, "lastModifyingUser": map[string]any{"displayName": g.editor}})
	case path == "/v1/documents/doc1":
		reply(g.document())
	case path == "/v1/documents/doc1:batchUpdate":
		var body struct {
			Requests     []map[string]any  `json:"requests"`
			WriteControl map[string]string `json:"writeControl"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if g.beforeWrite != nil {
			g.beforeWrite(g)
			g.beforeWrite = nil
		}
		if body.WriteControl["requiredRevisionId"] != g.revisionID() {
			fail(400, "FAILED_PRECONDITION", "The required revision ID does not match the document's latest revision.")
			return
		}
		var saved []fakeTab
		for _, tab := range g.tabs() {
			saved = append(saved, fakeTab{tab.id, tab.title, tab.depth, tab.text, slices.Clone(tab.headings), slices.Clone(tab.bullets)})
		}
		for _, request := range body.Requests {
			tab, err := g.tabOf(request)
			if err == nil {
				err = tab.apply(request)
			}
			if err != nil {
				for i, tab := range g.tabs() {
					*tab = saved[i]
				}
				fail(400, "INVALID_ARGUMENT", err.Error())
				return
			}
		}
		g.revision++
		g.writes++
		reply(map[string]any{})
	case path == "/drive/v3/files/doc1/comments" && r.Method == "GET":
		reply(map[string]any{"comments": g.comments})
	case path == "/drive/v3/files/doc1/comments" && r.Method == "POST":
		var comment Comment
		var body struct {
			Content string `json:"content"`
			Quoted  struct {
				Value string `json:"value"`
			} `json:"quotedFileContent"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		comment.ID, comment.Content, comment.Quoted.Value = fmt.Sprintf("c%d", len(g.comments)+1), body.Content, body.Quoted.Value
		comment.Author.DisplayName = "pitwall"
		g.comments = append(g.comments, comment)
		reply(map[string]any{"id": comment.ID})
	case strings.HasPrefix(path, "/drive/v3/files/doc1/comments/") && strings.HasSuffix(path, "/replies"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/drive/v3/files/doc1/comments/"), "/replies")
		for i := range g.comments {
			if g.comments[i].ID == id {
				g.comments[i].Resolved = true
			}
		}
		reply(map[string]any{"id": "r1"})
	default:
		fail(404, "NOT_FOUND", path)
	}
}

func fakeClient(t *testing.T, g *fakeGoogle) *Client {
	t.Helper()
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	return &Client{
		HTTP:        server.Client(),
		Endpoints:   Endpoints{Token: server.URL + "/token", Docs: server.URL, Drive: server.URL},
		Credentials: &Credentials{ClientID: "id", ClientSecret: "secret", RefreshToken: "refresh"},
	}
}

var testNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
