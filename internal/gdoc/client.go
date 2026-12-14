package gdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Endpoints are where the client finds Google; tests point them at a fake.
type Endpoints struct {
	Auth, Token, Docs, Drive string
}

var Google = Endpoints{
	Auth:  "https://accounts.google.com/o/oauth2/v2/auth",
	Token: "https://oauth2.googleapis.com/token",
	Docs:  "https://docs.googleapis.com",
	Drive: "https://www.googleapis.com",
}

// Scopes: editing a Doc, and Drive's file details and comments, which need the full drive scope to post.
var Scopes = []string{"https://www.googleapis.com/auth/documents", "https://www.googleapis.com/auth/drive"}

var (
	ErrNotSignedIn = errors.New("not signed in to Google: run pitwall gdoc login")
	// ErrRevisionChanged is a write refused because the Doc changed since the revision it was based on.
	ErrRevisionChanged = errors.New("the Doc changed since it was read")
)

type Client struct {
	HTTP        *http.Client
	Endpoints   Endpoints
	Credentials *Credentials
	// Save keeps a refreshed access token.
	Save func(*Credentials) error
	Now  func() time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) accessToken() (string, error) {
	creds := c.Credentials
	if creds == nil || creds.RefreshToken == "" {
		return "", ErrNotSignedIn
	}
	if creds.AccessToken != "" && c.now().Before(creds.Expiry.Add(-time.Minute)) {
		return creds.AccessToken, nil
	}
	token, err := requestToken(c.HTTP, c.Endpoints.Token, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {creds.RefreshToken},
		"client_id": {creds.ClientID}, "client_secret": {creds.ClientSecret},
	})
	if err != nil {
		return "", err
	}
	creds.AccessToken, creds.Expiry = token.AccessToken, c.now().Add(time.Duration(token.ExpiresIn)*time.Second)
	if c.Save != nil {
		c.Save(creds)
	}
	return creds.AccessToken, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func requestToken(client *http.Client, endpoint string, form url.Values) (tokenResponse, error) {
	response, err := client.PostForm(endpoint, form)
	if err != nil {
		return tokenResponse{}, err
	}
	defer response.Body.Close()
	var token tokenResponse
	if err := json.NewDecoder(response.Body).Decode(&token); err != nil {
		return token, fmt.Errorf("Google's token answer: %w", err)
	}
	if token.Error != "" || response.StatusCode != http.StatusOK {
		return token, fmt.Errorf("Google refused the sign-in: %s %s", token.Error, token.Description)
	}
	return token, nil
}

type apiError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (c *Client) call(method, address string, body, into any) error {
	token, err := c.accessToken()
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, address, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 {
		var failure apiError
		json.Unmarshal(data, &failure)
		message := strings.ToLower(failure.Error.Message)
		if response.StatusCode == http.StatusBadRequest && (failure.Error.Status == "FAILED_PRECONDITION" || strings.Contains(message, "revision")) {
			return ErrRevisionChanged
		}
		if failure.Error.Message != "" {
			return fmt.Errorf("Google: %s", failure.Error.Message)
		}
		return fmt.Errorf("Google answered %s", response.Status)
	}
	switch into := into.(type) {
	case nil:
	case *string:
		*into = string(data)
	default:
		if err := json.Unmarshal(data, into); err != nil {
			return fmt.Errorf("Google's answer: %w", err)
		}
	}
	return nil
}

type FileInfo struct {
	Name              string `json:"name"`
	OwnedByMe         bool   `json:"ownedByMe"`
	LastModifyingUser struct {
		DisplayName string `json:"displayName"`
	} `json:"lastModifyingUser"`
}

func (c *Client) FileInfo(id string) (FileInfo, error) {
	var info FileInfo
	err := c.call("GET", c.Endpoints.Drive+"/drive/v3/files/"+url.PathEscape(id)+"?fields=name,ownedByMe,lastModifyingUser(displayName)", nil, &info)
	return info, err
}

// Paragraph is a paragraph of a Doc tab's body: where it is, from Start to End in UTF-16 code units with
// End after its closing newline, its text without that newline, its style and its runs of text.
type Paragraph struct {
	Start, End int
	Text       string
	Heading    int
	Bullet     bool
	List       ListKind
	Nesting    int
	ListID     string
	Runs       []Run
}

// Run is a stretch of a paragraph's text in one style.
type Run struct {
	Text                    string
	Bold, Italic, Underline bool
	Link                    string
}

// Tab is one of a Doc's tabs, those inside tabs following their parent, Depth deep.
type Tab struct {
	ID, Title  string
	Depth      int
	Paragraphs []Paragraph
}

type Document struct {
	Title      string
	RevisionID string
	Tabs       []Tab
}

// Tab is the Doc's tab with id, the first for the id of none.
func (d Document) Tab(id string) (Tab, bool) {
	for _, tab := range d.Tabs {
		if tab.ID == id || id == "" {
			return tab, true
		}
	}
	return Tab{}, false
}

type bodyJSON struct {
	Content []struct {
		StartIndex int `json:"startIndex"`
		EndIndex   int `json:"endIndex"`
		Paragraph  *struct {
			Elements []struct {
				TextRun *struct {
					Content   string `json:"content"`
					TextStyle struct {
						Bold      bool `json:"bold"`
						Italic    bool `json:"italic"`
						Underline bool `json:"underline"`
						Link      *struct {
							URL string `json:"url"`
						} `json:"link"`
					} `json:"textStyle"`
				} `json:"textRun"`
			} `json:"elements"`
			ParagraphStyle struct {
				NamedStyleType string `json:"namedStyleType"`
			} `json:"paragraphStyle"`
			Bullet *struct {
				ListID       string `json:"listId"`
				NestingLevel int    `json:"nestingLevel"`
			} `json:"bullet"`
		} `json:"paragraph"`
	} `json:"content"`
}

type listsJSON map[string]struct {
	ListProperties struct {
		NestingLevels []struct {
			GlyphType   string `json:"glyphType"`
			GlyphSymbol string `json:"glyphSymbol"`
		} `json:"nestingLevels"`
	} `json:"listProperties"`
}

type tabJSON struct {
	TabProperties struct {
		TabID string `json:"tabId"`
		Title string `json:"title"`
	} `json:"tabProperties"`
	DocumentTab struct {
		Body  bodyJSON  `json:"body"`
		Lists listsJSON `json:"lists"`
	} `json:"documentTab"`
	ChildTabs []tabJSON `json:"childTabs"`
}

type documentJSON struct {
	Title      string    `json:"title"`
	RevisionID string    `json:"revisionId"`
	Body       bodyJSON  `json:"body"`
	Lists      listsJSON `json:"lists"`
	Tabs       []tabJSON `json:"tabs"`
}

func (c *Client) Document(id string) (Document, error) {
	var raw documentJSON
	if err := c.call("GET", c.Endpoints.Docs+"/v1/documents/"+url.PathEscape(id)+"?includeTabsContent=true", nil, &raw); err != nil {
		return Document{}, err
	}
	doc := Document{Title: raw.Title, RevisionID: raw.RevisionID}
	if len(raw.Tabs) == 0 {
		doc.Tabs = []Tab{{Paragraphs: paragraphsOf(raw.Body, raw.Lists)}}
	}
	var add func(tabs []tabJSON, depth int)
	add = func(tabs []tabJSON, depth int) {
		for _, tab := range tabs {
			doc.Tabs = append(doc.Tabs, Tab{tab.TabProperties.TabID, tab.TabProperties.Title, depth, paragraphsOf(tab.DocumentTab.Body, tab.DocumentTab.Lists)})
			add(tab.ChildTabs, depth+1)
		}
	}
	add(raw.Tabs, 0)
	return doc, nil
}

var numberedGlyphs = []string{"DECIMAL", "ZERO_DECIMAL", "UPPER_ALPHA", "ALPHA", "UPPER_ROMAN", "ROMAN"}

func paragraphsOf(body bodyJSON, lists listsJSON) []Paragraph {
	var paragraphs []Paragraph
	for _, element := range body.Content {
		if element.Paragraph == nil {
			continue
		}
		paragraph := Paragraph{Start: element.StartIndex, End: element.EndIndex, Heading: headingLevel(element.Paragraph.ParagraphStyle.NamedStyleType)}
		var text strings.Builder
		for _, element := range element.Paragraph.Elements {
			if element.TextRun == nil {
				continue
			}
			style := element.TextRun.TextStyle
			run := Run{Text: strings.ReplaceAll(strings.TrimSuffix(element.TextRun.Content, "\n"), "\v", " "), Bold: style.Bold, Italic: style.Italic}
			if style.Link != nil {
				run.Link = style.Link.URL
			} else {
				run.Underline = style.Underline
			}
			text.WriteString(run.Text)
			paragraph.Runs = append(paragraph.Runs, run)
		}
		paragraph.Text = text.String()
		if bullet := element.Paragraph.Bullet; bullet != nil {
			paragraph.Bullet, paragraph.ListID, paragraph.Nesting, paragraph.List = true, bullet.ListID, bullet.NestingLevel, Bulleted
			if levels := lists[bullet.ListID].ListProperties.NestingLevels; bullet.NestingLevel < len(levels) {
				level := levels[bullet.NestingLevel]
				switch {
				case slices.Contains(numberedGlyphs, level.GlyphType):
					paragraph.List = Numbered
				case level.GlyphSymbol == "":
					// A checklist's items have neither a number nor a bullet glyph.
					paragraph.List = Checkbox
				}
			}
		}
		paragraphs = append(paragraphs, paragraph)
	}
	return paragraphs
}

// RevisionID is the Doc's revision alone, the small request the pane makes every few seconds.
func (c *Client) RevisionID(id string) (string, error) {
	var raw struct {
		RevisionID string `json:"revisionId"`
	}
	err := c.call("GET", c.Endpoints.Docs+"/v1/documents/"+url.PathEscape(id)+"?fields=revisionId", nil, &raw)
	return raw.RevisionID, err
}

// BatchUpdate makes requests on the Doc as one change, refused with ErrRevisionChanged unless the Doc is
// still at revision.
func (c *Client) BatchUpdate(id, revision string, requests []map[string]any) error {
	body := map[string]any{"requests": requests, "writeControl": map[string]string{"requiredRevisionId": revision}}
	return c.call("POST", c.Endpoints.Docs+"/v1/documents/"+url.PathEscape(id)+":batchUpdate", body, nil)
}

type Comment struct {
	ID       string `json:"id"`
	Content  string `json:"content"`
	Resolved bool   `json:"resolved"`
	Deleted  bool   `json:"deleted"`
	Author   struct {
		DisplayName string `json:"displayName"`
	} `json:"author"`
	Quoted struct {
		Value string `json:"value"`
	} `json:"quotedFileContent"`
}

func (c *Client) Comments(id string) ([]Comment, error) {
	var list struct {
		Comments []Comment `json:"comments"`
	}
	err := c.call("GET", c.Endpoints.Drive+"/drive/v3/files/"+url.PathEscape(id)+
		"/comments?pageSize=100&fields=comments(id,content,resolved,deleted,author(displayName),quotedFileContent(value))", nil, &list)
	return list.Comments, err
}

func (c *Client) CreateComment(id, content, quoted string) (string, error) {
	var created struct {
		ID string `json:"id"`
	}
	body := map[string]any{"content": content, "quotedFileContent": map[string]string{"mimeType": "text/plain", "value": quoted}}
	err := c.call("POST", c.Endpoints.Drive+"/drive/v3/files/"+url.PathEscape(id)+"/comments?fields=id", body, &created)
	return created.ID, err
}

func (c *Client) ResolveComment(id, commentID, content string) error {
	body := map[string]string{"action": "resolve", "content": content}
	return c.call("POST", c.Endpoints.Drive+"/drive/v3/files/"+url.PathEscape(id)+"/comments/"+url.PathEscape(commentID)+"/replies?fields=id", body, nil)
}

func headingLevel(namedStyle string) int {
	if level, ok := strings.CutPrefix(namedStyle, "HEADING_"); ok && len(level) == 1 && level[0] >= '1' && level[0] <= '6' {
		return int(level[0] - '0')
	}
	// A title is read as # and a subtitle as ##, so a line left at that level keeps its style rather than
	// becoming a heading.
	switch namedStyle {
	case "TITLE":
		return 1
	case "SUBTITLE":
		return 2
	}
	return 0
}

func namedStyle(heading int) string {
	if heading == 0 {
		return "NORMAL_TEXT"
	}
	return fmt.Sprintf("HEADING_%d", heading)
}
