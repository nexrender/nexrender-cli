package oauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nexrender/nexrender-cli/internal/oauth"
	"github.com/nexrender/nexrender-cli/internal/oauth/oauthtest"
)

func newClient(server *oauthtest.Server) *oauth.Client {
	return &oauth.Client{
		HTTP:        &http.Client{Timeout: 5 * time.Second},
		OpenBrowser: server.ApproveInBrowser,
		Sleep:       func(context.Context, time.Duration) error { return nil },
	}
}

func TestSignInThroughTheBrowser(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	// The code path never finishes here, so the tokens can only come from the browser's redirect.
	server.PendingPolls = 1 << 30
	client := newClient(server)
	client.Sleep = nil
	endpoints, err := client.Discover(context.Background(), server.URL+"/api/v2")
	if err != nil {
		t.Fatal(err)
	}

	var shown oauth.Prompt
	tokens, err := client.SignIn(context.Background(), endpoints, false, func(p oauth.Prompt) { shown = p })
	if err != nil {
		t.Fatal(err)
	}
	access, refresh := server.Latest()
	if tokens.AccessToken != access || tokens.RefreshToken != refresh || time.Until(tokens.ExpiresAt) < 59*time.Minute {
		t.Fatalf("tokens = %+v", tokens)
	}
	if shown.BrowserURL == "" || shown.UserCode != "ABCD-EFGH" {
		t.Fatalf("the user was not shown both ways to sign in: %+v", shown)
	}
}

func TestSignInByCodeWaitsUntilTheUserEntersIt(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.PendingPolls = 2
	client := newClient(server)
	endpoints, _ := client.Discover(context.Background(), server.URL)

	var shown oauth.Prompt
	tokens, err := client.SignIn(context.Background(), endpoints, true, func(p oauth.Prompt) { shown = p })
	if err != nil {
		t.Fatal(err)
	}
	if access, _ := server.Latest(); tokens.AccessToken != access || server.Polls != 3 {
		t.Fatalf("tokens = %+v after %d polls", tokens, server.Polls)
	}
	if shown.BrowserURL != "" || shown.VerificationURL != server.URL+"/oauth/device" {
		t.Fatalf("prompt = %+v", shown)
	}
}

func TestSignInByCodeEndsWhenTheUserTurnsItDown(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.DenyDevice = true
	client := newClient(server)
	endpoints, _ := client.Discover(context.Background(), server.URL)

	if _, err := client.SignIn(context.Background(), endpoints, true, func(oauth.Prompt) {}); err == nil {
		t.Fatal("expected the sign-in to fail")
	}
}

func TestRefreshReportsASignInThatIsOver(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.Dead = true

	_, err := newClient(server).Refresh(context.Background(), server.URL+"/oauth/token", "refresh-1")
	if !errors.Is(err, oauth.ErrSignInAgain) {
		t.Fatalf("err = %v", err)
	}
}

func TestDiscoverTellsAServerWithoutSignInApart(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	_, err := (&oauth.Client{HTTP: http.DefaultClient}).Discover(context.Background(), server.URL)
	if !errors.Is(err, oauth.ErrNotOffered) {
		t.Fatalf("err = %v", err)
	}
}

func TestDiscoverRefusesAnUnencryptedSignInServer(t *testing.T) {
	var address string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{"resource": address, "authorization_servers": []string{address}}
		if r.URL.Path == "/.well-known/oauth-authorization-server" {
			body = map[string]any{"issuer": address, "authorization_endpoint": address + "/oauth/authorize", "token_endpoint": "http://sign-in.example.test/oauth/token"}
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer server.Close()
	address = server.URL

	if _, err := (&oauth.Client{HTTP: http.DefaultClient}).Discover(context.Background(), server.URL); err == nil {
		t.Fatal("expected discovery to refuse a plain-HTTP token endpoint on another host")
	}
}
