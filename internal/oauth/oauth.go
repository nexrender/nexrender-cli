// Package oauth signs the CLI in through the Nexrender dashboard: in the browser on this machine, or by a
// code entered on another device when this one has no browser. Either way the CLI ends up with an access
// token for the API and a refresh token to renew it.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// ClientID is the CLI's client at the dashboard. The dashboard carries the same value.
	ClientID = "be2038ba-d456-49f3-b685-9c1da849bb2d"
	scope    = "api:use"

	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
)

// ErrNotOffered means the server has no OAuth sign-in (an on-prem install, for example); API tokens still work.
var ErrNotOffered = errors.New("this server does not offer sign-in through the browser")

// ErrSignInAgain means the stored sign-in no longer works: revoked, run out, or the member left the team.
var ErrSignInAgain = errors.New("the saved sign-in is no longer valid")

// Endpoints is what the CLI needs to know about a server to sign in to it.
type Endpoints struct {
	Resource      string
	Issuer        string
	Authorization string
	Token         string
	Device        string
	Revocation    string
}

// Tokens is the outcome of a sign-in or a renewal.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

// Prompt tells the user how to finish signing in. UserCode is empty when the server gave no code.
type Prompt struct {
	BrowserURL      string
	VerificationURL string
	UserCode        string
}

type Client struct {
	HTTP *http.Client
	// OpenBrowser opens a URL on this machine. Nil leaves it to the user.
	OpenBrowser func(string) error
	// Now and Sleep are replaced in tests.
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Discover asks the API server who signs its users in (RFC 9728), then asks that server for its endpoints
// (RFC 8414). Nothing about the dashboard is built into the CLI, so staging and local stacks work the same.
func (c *Client) Discover(ctx context.Context, server string) (Endpoints, error) {
	parsed, err := url.Parse(server)
	if err != nil || parsed.Host == "" {
		return Endpoints{}, fmt.Errorf("invalid API server URL %q", server)
	}
	origin := parsed.Scheme + "://" + parsed.Host

	var resource struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := c.getJSON(ctx, origin+"/.well-known/oauth-protected-resource", &resource); err != nil {
		return Endpoints{}, err
	}
	if resource.Resource == "" || len(resource.AuthorizationServers) == 0 {
		return Endpoints{}, ErrNotOffered
	}

	issuer := strings.TrimRight(resource.AuthorizationServers[0], "/")
	var metadata struct {
		Issuer        string `json:"issuer"`
		Authorization string `json:"authorization_endpoint"`
		Token         string `json:"token_endpoint"`
		Device        string `json:"device_authorization_endpoint"`
		Revocation    string `json:"revocation_endpoint"`
	}
	if err := c.getJSON(ctx, issuer+"/.well-known/oauth-authorization-server", &metadata); err != nil {
		return Endpoints{}, err
	}
	if strings.TrimRight(metadata.Issuer, "/") != issuer || metadata.Token == "" {
		return Endpoints{}, fmt.Errorf("the sign-in server at %s describes itself inconsistently", issuer)
	}

	endpoints := Endpoints{
		Resource:      resource.Resource,
		Issuer:        issuer,
		Authorization: metadata.Authorization,
		Token:         metadata.Token,
		Device:        metadata.Device,
		Revocation:    metadata.Revocation,
	}
	// Credentials travel to these addresses, so each has to be encrypted or stay on this machine.
	for _, endpoint := range []string{endpoints.Authorization, endpoints.Token, endpoints.Device, endpoints.Revocation} {
		if endpoint != "" && !secure(endpoint) {
			return Endpoints{}, fmt.Errorf("refusing to sign in over an unencrypted connection to %s", endpoint)
		}
	}
	return endpoints, nil
}

func secure(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	host := parsed.Hostname()
	return parsed.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

func (c *Client) getJSON(ctx context.Context, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nexrender-cli")
	response, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotOffered
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", address, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(into); err != nil {
		return fmt.Errorf("read %s: %w", address, err)
	}
	return nil
}

// SignIn offers both ways at once and takes whichever the user finishes: the browser link, answered on a
// local port, and a code to enter on another device. With deviceOnly it offers the code alone. show is
// called once, when there is something to show.
func (c *Client) SignIn(ctx context.Context, endpoints Endpoints, deviceOnly bool, show func(Prompt)) (Tokens, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type outcome struct {
		tokens Tokens
		err    error
	}
	results := make(chan outcome, 2)
	prompt := Prompt{}
	waiting := 0

	if !deviceOnly && endpoints.Authorization != "" {
		if browser, err := c.startBrowser(endpoints); err == nil {
			prompt.BrowserURL = browser.url
			waiting++
			go func() {
				tokens, err := browser.wait(ctx, c, endpoints)
				results <- outcome{tokens, err}
			}()
		}
	}

	if endpoints.Device != "" {
		if device, err := c.startDevice(ctx, endpoints); err == nil {
			prompt.VerificationURL = device.VerificationURI
			prompt.UserCode = device.UserCode
			waiting++
			go func() {
				tokens, err := c.pollDevice(ctx, endpoints, device)
				results <- outcome{tokens, err}
			}()
		} else if waiting == 0 {
			return Tokens{}, err
		}
	}

	if waiting == 0 {
		return Tokens{}, ErrNotOffered
	}

	show(prompt)
	if prompt.BrowserURL != "" && c.OpenBrowser != nil {
		_ = c.OpenBrowser(prompt.BrowserURL)
	}

	var firstErr error
	for ; waiting > 0; waiting-- {
		select {
		case <-ctx.Done():
			return Tokens{}, ctx.Err()
		case result := <-results:
			if result.err == nil {
				return result.tokens, nil
			}
			// One way failing (a code that ran out, say) leaves the other open.
			if firstErr == nil {
				firstErr = result.err
			}
		}
	}
	return Tokens{}, firstErr
}

type browserFlow struct {
	url      string
	listener net.Listener
	redirect string
	state    string
	verifier string
}

func (c *Client) startBrowser(endpoints Endpoints) (*browserFlow, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	flow := &browserFlow{
		listener: listener,
		redirect: fmt.Sprintf("http://127.0.0.1:%d/callback", listener.Addr().(*net.TCPAddr).Port),
		state:    randomString(),
		verifier: randomString(),
	}
	challenge := sha256.Sum256([]byte(flow.verifier))
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {ClientID},
		"redirect_uri":          {flow.redirect},
		"scope":                 {scope},
		"state":                 {flow.state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"resource":              {endpoints.Resource},
	}
	separator := "?"
	if strings.Contains(endpoints.Authorization, "?") {
		separator = "&"
	}
	flow.url = endpoints.Authorization + separator + query.Encode()
	return flow, nil
}

func (f *browserFlow) wait(ctx context.Context, c *Client, endpoints Endpoints) (Tokens, error) {
	type callback struct {
		code string
		err  error
	}
	received := make(chan callback, 1)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		var result callback
		switch {
		case subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(f.state)) != 1:
			// Not the answer to our request: ignore it and keep waiting.
			http.Error(w, "This sign-in link does not belong to the waiting Nexrender CLI.", http.StatusBadRequest)
			return
		case query.Get("iss") != "" && strings.TrimRight(query.Get("iss"), "/") != endpoints.Issuer:
			result.err = errors.New("the sign-in answer came from an unexpected server")
		case query.Get("error") != "":
			result.err = fmt.Errorf("sign-in was not completed (%s)", query.Get("error"))
		case query.Get("code") == "":
			result.err = errors.New("the sign-in answer carried no code")
		default:
			result.code = query.Get("code")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if result.err != nil {
			fmt.Fprint(w, page("Not signed in", "Go back to the terminal to see what happened."))
		} else {
			fmt.Fprint(w, page("Signed in", "You can close this tab and go back to the terminal."))
		}
		select {
		case received <- result:
		default:
		}
	})
	go func() { _ = server.Serve(f.listener) }()
	defer server.Close()

	select {
	case <-ctx.Done():
		return Tokens{}, ctx.Err()
	case result := <-received:
		if result.err != nil {
			return Tokens{}, result.err
		}
		return c.token(ctx, endpoints.Token, url.Values{
			"grant_type":    {"authorization_code"},
			"client_id":     {ClientID},
			"code":          {result.code},
			"redirect_uri":  {f.redirect},
			"code_verifier": {f.verifier},
			"resource":      {endpoints.Resource},
		})
	}
}

func page(title, text string) string {
	return `<!doctype html><meta charset="utf-8"><title>Nexrender CLI</title>` +
		`<body style="font:16px system-ui,sans-serif;max-width:28rem;margin:20vh auto;text-align:center">` +
		`<h1 style="font-size:1.4rem">` + title + `</h1><p>` + text + `</p></body>`
}

type deviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	Interval        int    `json:"interval"`
	ExpiresIn       int    `json:"expires_in"`
}

func (c *Client) startDevice(ctx context.Context, endpoints Endpoints) (deviceStart, error) {
	var start deviceStart
	_, err := c.post(ctx, endpoints.Device, url.Values{"client_id": {ClientID}, "scope": {scope}}, &start)
	if err != nil {
		return deviceStart{}, err
	}
	if start.DeviceCode == "" || start.UserCode == "" || start.VerificationURI == "" {
		return deviceStart{}, errors.New("the sign-in server gave no code")
	}
	if len(start.UserCode) == 8 {
		start.UserCode = start.UserCode[:4] + "-" + start.UserCode[4:]
	}
	return start, nil
}

func (c *Client) pollDevice(ctx context.Context, endpoints Endpoints, start deviceStart) (Tokens, error) {
	interval := time.Duration(start.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for {
		if err := c.sleep(ctx, interval); err != nil {
			return Tokens{}, err
		}
		tokens, err := c.token(ctx, endpoints.Token, url.Values{
			"grant_type":  {deviceGrant},
			"client_id":   {ClientID},
			"device_code": {start.DeviceCode},
		})
		var refused *RefusedError
		switch {
		case err == nil:
			return tokens, nil
		case errors.As(err, &refused) && refused.Code == "authorization_pending":
		case errors.As(err, &refused) && refused.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &refused) && refused.Code == "access_denied":
			return Tokens{}, errors.New("sign-in was turned down in the dashboard")
		case errors.As(err, &refused) && refused.Code == "expired_token":
			return Tokens{}, errors.New("the code ran out before it was entered")
		default:
			return Tokens{}, err
		}
	}
}

// Refresh trades the refresh token for a new pair. The old refresh token stops working.
func (c *Client) Refresh(ctx context.Context, tokenEndpoint, refreshToken string) (Tokens, error) {
	tokens, err := c.token(ctx, tokenEndpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {ClientID},
		"refresh_token": {refreshToken},
	})
	var refused *RefusedError
	if errors.As(err, &refused) && (refused.Code == "invalid_grant" || refused.Code == "invalid_request" || refused.Code == "invalid_client") {
		return Tokens{}, ErrSignInAgain
	}
	return tokens, err
}

// Revoke ends the sign-in at the server, so it also disappears from the team's list of connected apps.
func (c *Client) Revoke(ctx context.Context, revocationEndpoint, accessToken string) error {
	_, err := c.post(ctx, revocationEndpoint, url.Values{"token": {accessToken}, "client_id": {ClientID}}, nil)
	return err
}

// RefusedError is the server saying no in OAuth's own terms.
type RefusedError struct {
	Code        string
	Description string
}

func (e *RefusedError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("sign-in refused: %s (%s)", e.Description, e.Code)
	}
	return "sign-in refused: " + e.Code
}

func (c *Client) token(ctx context.Context, endpoint string, form url.Values) (Tokens, error) {
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if _, err := c.post(ctx, endpoint, form, &body); err != nil {
		return Tokens{}, err
	}
	if body.AccessToken == "" || body.RefreshToken == "" {
		return Tokens{}, errors.New("the sign-in server answered without tokens")
	}
	return Tokens{
		AccessToken:  body.AccessToken,
		RefreshToken: body.RefreshToken,
		ExpiresAt:    c.now().Add(time.Duration(body.ExpiresIn) * time.Second),
	}, nil
}

func (c *Client) post(ctx context.Context, endpoint string, form url.Values, into any) (int, error) {
	if !secure(endpoint) {
		return 0, fmt.Errorf("refusing to send credentials over an unencrypted connection to %s", endpoint)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nexrender-cli")
	response, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, err
	}
	if response.StatusCode >= 400 {
		var refusal struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(data, &refusal) == nil && refusal.Error != "" {
			return response.StatusCode, &RefusedError{Code: refusal.Error, Description: refusal.Description}
		}
		return response.StatusCode, fmt.Errorf("%s answered %s", endpoint, response.Status)
	}
	if into != nil {
		if err := json.Unmarshal(data, into); err != nil {
			return response.StatusCode, fmt.Errorf("read the answer from %s: %w", endpoint, err)
		}
	}
	return response.StatusCode, nil
}

func randomString() string {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer)
}
