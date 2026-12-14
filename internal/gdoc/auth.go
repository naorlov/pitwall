package gdoc

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Credentials are the OAuth client of the user's own Google Cloud project and the sign-in it gave.
type Credentials struct {
	ClientID     string    `json:"client_id"`
	ClientSecret string    `json:"client_secret"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitzero"`
}

// CredentialsFile is in the config dir, not the state dir, whose project folders pitwall sync shares.
func CredentialsFile() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "pitwall", "google.json")
}

func LoadCredentials(file string) (*Credentials, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotSignedIn
	}
	if err != nil {
		return nil, err
	}
	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return &creds, nil
}

func SaveCredentials(file string, creds *Credentials) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}
	temporary := file + ".new"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, file)
}

// NewClient is a client signed in with the saved credentials.
func NewClient() (*Client, error) {
	file := CredentialsFile()
	creds, err := LoadCredentials(file)
	if err != nil {
		return nil, err
	}
	return &Client{
		HTTP: &http.Client{Timeout: 30 * time.Second}, Endpoints: Google, Credentials: creds,
		Save: func(creds *Credentials) error { return SaveCredentials(file, creds) },
	}, nil
}

// LoginPort is where the sign-in page sends the browser back: fixed, so that over SSH one
// ssh -L forwards it.
const LoginPort = 47615

// Login signs in through the browser: it prints the sign-in address, then takes the code Google gives
// either from the browser coming back to a local port, or from the address of that page pasted on in.
func Login(endpoints Endpoints, client *http.Client, creds *Credentials, in io.Reader, out io.Writer) error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", LoginPort))
	if err != nil {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	defer listener.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/", listener.Addr().(*net.TCPAddr).Port)
	verifier, state := randomString(), randomString()
	challenge := sha256.Sum256([]byte(verifier))
	address := endpoints.Auth + "?" + url.Values{
		"client_id": {creds.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"scope": {strings.Join(Scopes, " ")}, "access_type": {"offline"}, "prompt": {"consent"},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}.Encode()
	fmt.Fprintf(out, "Open this address and sign in:\n\n%s\n\n", address)
	fmt.Fprintf(out, "Over SSH, first forward the port it comes back to: ssh -L %d:127.0.0.1:%d <this host>\n", listener.Addr().(*net.TCPAddr).Port, listener.Addr().(*net.TCPAddr).Port)
	fmt.Fprintln(out, "Or, when the browser ends on a page that won't load, paste that page's address here.")

	codes := make(chan url.Values, 2)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		codes <- r.URL.Query()
		fmt.Fprintln(w, "Signed in. You can close this page.")
	})}
	go server.Serve(listener)
	defer server.Close()
	go func() {
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			if pasted, err := url.Parse(strings.TrimSpace(scanner.Text())); err == nil && pasted.Query().Get("code") != "" {
				codes <- pasted.Query()
				return
			}
		}
	}()
	query := <-codes
	if query.Get("state") != state {
		return errors.New("the sign-in came back for another request; run pitwall gdoc login again")
	}
	if query.Get("error") != "" {
		return fmt.Errorf("Google refused the sign-in: %s", query.Get("error"))
	}
	token, err := requestToken(client, endpoints.Token, url.Values{
		"grant_type": {"authorization_code"}, "code": {query.Get("code")}, "redirect_uri": {redirect},
		"client_id": {creds.ClientID}, "client_secret": {creds.ClientSecret}, "code_verifier": {verifier},
	})
	if err != nil {
		return err
	}
	if token.RefreshToken == "" {
		return errors.New("Google gave no refresh token; remove pitwall's access at myaccount.google.com/permissions and sign in again")
	}
	creds.RefreshToken, creds.AccessToken = token.RefreshToken, token.AccessToken
	creds.Expiry = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return nil
}

func randomString() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return base64.RawURLEncoding.EncodeToString(bytes)
}
