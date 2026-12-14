package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"pitwall/internal/gdoc"
)

// gdocCommand runs pitwall gdoc login: the sign-in through the user's own Google Cloud OAuth client,
// asked for the first time and kept after.
func gdocCommand(args []string) (int, bool) {
	if len(args) != 1 || args[0] != "login" {
		return 0, false
	}
	file := gdoc.CredentialsFile()
	creds, err := gdoc.LoadCredentials(file)
	if errors.Is(err, gdoc.ErrNotSignedIn) {
		creds, err = &gdoc.Credentials{}, nil
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall gdoc login:", err)
		return 1, true
	}
	in := bufio.NewReader(os.Stdin)
	ask := func(prompt string) string {
		fmt.Print(prompt)
		line, _ := in.ReadString('\n')
		return strings.TrimSpace(line)
	}
	if creds.ClientID == "" || creds.ClientSecret == "" {
		fmt.Println("Pitwall signs in through an OAuth client of your own Google Cloud project; the README says how to make one.")
		creds.ClientID, creds.ClientSecret = ask("Client ID: "), ask("Client secret: ")
	}
	if err := gdoc.Login(gdoc.Google, &http.Client{Timeout: 30 * time.Second}, creds, in, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall gdoc login:", err)
		return 1, true
	}
	if err := gdoc.SaveCredentials(file, creds); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall gdoc login:", err)
		return 1, true
	}
	fmt.Println("Signed in; kept in", file)
	return 0, true
}
