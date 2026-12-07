// Package oauthtest is a stand-in for the API and the dashboard's sign-in server, for tests.
package oauthtest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
)

type Server struct {
	*httptest.Server

	mu sync.Mutex
	// PendingPolls is how many times a code sign-in answers "not yet" before it gives tokens.
	PendingPolls int
	// DenyDevice makes the code sign-in end as turned down.
	DenyDevice bool
	// Polls counts requests for tokens by code.
	Polls int
	// Revoked holds the access tokens handed in at sign-out.
	Revoked []string
	// Dead makes every refresh token invalid, as after a revoke.
	Dead bool

	issued     int
	access     string
	refresh    string
	challenge  string
	redirected string
}

// New starts a server that offers sign-in. The API part takes the latest access token on GET /api/v2/jobs.
func New() *Server {
	s := &Server{}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"resource": s.URL, "authorization_servers": []string{s.URL}})
	})
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{
			"issuer":                        s.URL,
			"authorization_endpoint":        s.URL + "/oauth/authorize",
			"token_endpoint":                s.URL + "/oauth/token",
			"device_authorization_endpoint": s.URL + "/oauth/device/code",
			"revocation_endpoint":           s.URL + "/oauth/revoke",
		})
	})
	mux.HandleFunc("POST /oauth/device/code", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"device_code": "device-1", "user_code": "ABCDEFGH", "verification_uri": s.URL + "/oauth/device", "interval": 5, "expires_in": 600})
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = r.ParseForm()
		refuse := func(code string) { reply(w, 400, map[string]string{"error": code}) }
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "code-1" || base64.RawURLEncoding.EncodeToString(sum[:]) != s.challenge || r.Form.Get("redirect_uri") != s.redirected {
				refuse("invalid_grant")
				return
			}
		case "urn:ietf:params:oauth:grant-type:device_code":
			s.Polls++
			if s.DenyDevice {
				refuse("access_denied")
				return
			}
			if s.Polls <= s.PendingPolls {
				refuse("authorization_pending")
				return
			}
		case "refresh_token":
			if s.Dead || r.Form.Get("refresh_token") != s.refresh {
				refuse("invalid_grant")
				return
			}
		default:
			refuse("unsupported_grant_type")
			return
		}
		s.issued++
		s.access, s.refresh = fmt.Sprintf("access-%d", s.issued), fmt.Sprintf("refresh-%d", s.issued)
		reply(w, 200, map[string]any{"access_token": s.access, "refresh_token": s.refresh, "expires_in": 3600})
	})
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = r.ParseForm()
		s.Revoked = append(s.Revoked, r.Form.Get("token"))
		reply(w, 200, map[string]any{})
	})
	mux.HandleFunc("GET /api/v2/jobs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.access == "" || r.Header.Get("Authorization") != "Bearer "+s.access {
			reply(w, 401, map[string]string{"error": "Unauthorized - Invalid token"})
			return
		}
		reply(w, 200, []any{})
	})
	s.Server = httptest.NewServer(mux)
	return s
}

// ApproveInBrowser plays the user: it takes the sign-in link, approves, and follows the redirect back to
// the CLI, as a browser would. Use it as the CLI's browser opener. A request with another state goes first,
// as a stray page would send.
func (s *Server) ApproveInBrowser(link string) error {
	parsed, err := url.Parse(link)
	if err != nil {
		return err
	}
	query := parsed.Query()
	s.mu.Lock()
	s.challenge, s.redirected = query.Get("code_challenge"), query.Get("redirect_uri")
	s.mu.Unlock()
	go func() {
		for _, state := range []string{"someone-else", query.Get("state")} {
			back := query.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {state}, "iss": {s.URL}}.Encode()
			if response, err := http.Get(back); err == nil {
				_ = response.Body.Close()
			}
		}
	}()
	return nil
}

// Latest is the access and refresh token the server issued last.
func (s *Server) Latest() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access, s.refresh
}
