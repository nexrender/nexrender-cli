package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nexrender/nexrender-cli/internal/api"
	"github.com/nexrender/nexrender-cli/internal/auth"
	"github.com/nexrender/nexrender-cli/internal/client"
	"github.com/nexrender/nexrender-cli/internal/clierr"
	"github.com/nexrender/nexrender-cli/internal/oauth"
	"github.com/spf13/cobra"
)

type AuthStatus struct {
	Authenticated    bool   `json:"authenticated"`
	Profile          string `json:"profile"`
	Server           string `json:"server"`
	CredentialSource string `json:"credentialSource,omitempty"`
	Message          string `json:"message,omitempty"`
}

func newAuthCommand(state *State) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Sign in to Nexrender and manage the stored credential"}
	cmd.AddCommand(newAuthStatusCommand(state))
	cmd.AddCommand(newAuthLoginCommand(state))
	cmd.AddCommand(newAuthLogoutCommand(state))
	return cmd
}

func newAuthStatusCommand(state *State) *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Check the active API credential", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := state.Resolve(false)
			if err != nil {
				return err
			}
			status := AuthStatus{Profile: resolved.Profile, Server: resolved.Server, CredentialSource: resolved.CredentialSource}
			if resolved.Token == "" {
				status.Message = "No credential configured"
				return printAuthStatus(state, status)
			}
			if err := verifyToken(cmd.Context(), resolved.Server, resolved.Token, state.Timeout); err != nil {
				status.Message = err.Error()
				return printAuthStatus(state, status)
			}
			status.Authenticated = true
			status.Message = "Credential accepted"
			return printAuthStatus(state, status)
		},
	}
}

func printAuthStatus(state *State, status AuthStatus) error {
	summary := "Not authenticated"
	if status.Authenticated {
		summary = "Authenticated"
	}
	return state.Printer(state.Out).Success(status, summary, func(w io.Writer) error {
		fmt.Fprintf(w, "Profile: %s\nServer: %s\nAuthenticated: %t\n", status.Profile, status.Server, status.Authenticated)
		if status.CredentialSource != "" {
			fmt.Fprintf(w, "Credential source: %s\n", status.CredentialSource)
		}
		if status.Message != "" {
			fmt.Fprintf(w, "Status: %s\n", status.Message)
		}
		return nil
	})
}

func newAuthLoginCommand(state *State) *cobra.Command {
	var tokenStdin, withToken, deviceOnly bool
	cmd := &cobra.Command{
		Use: "login", Short: "Sign in through the browser, or store an API token", Args: cobra.NoArgs,
		Long: "Sign in to Nexrender. The command prints a link to open in a browser and a code to enter on another\n" +
			"device, and continues once either is done. Use --token or --token-stdin to store an API token instead.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := state.Resolve(false)
			if err != nil {
				return err
			}
			var stored string
			if tokenStdin || withToken {
				token, err := state.ReadSecret(tokenStdin)
				if err != nil {
					return err
				}
				if err := verifyToken(cmd.Context(), resolved.Server, token, state.Timeout); err != nil {
					return err
				}
				stored = token
			} else {
				session, err := signIn(cmd.Context(), state, resolved.Server, deviceOnly)
				if errors.Is(err, oauth.ErrNotOffered) {
					return &clierr.Error{Code: "sign_in_unavailable", Message: err.Error(), Hint: "Run nexrender auth login --token to store an API token.", ExitCode: clierr.ExitAuth}
				}
				if err != nil {
					return err
				}
				stored = session.Encode()
			}
			// A sign-in this one replaces would otherwise stay open at the server.
			endSession(cmd.Context(), state, resolved.Session)
			source, err := state.Credential.Set(resolved.Profile, stored)
			if err != nil {
				return err
			}
			if resolved.CredentialSource == "environment" {
				fmt.Fprintln(state.Err, "Note: NEXRENDER_API_KEY is set and is used in place of what was just stored. Unset it to use this sign-in.")
			}
			result := AuthStatus{Authenticated: true, Profile: resolved.Profile, Server: resolved.Server, CredentialSource: source, Message: "Credential accepted"}
			return printAuthStatus(state, result)
		},
	}
	cmd.Flags().BoolVar(&withToken, "token", false, "enter an API token instead of signing in")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read an API token from stdin")
	cmd.Flags().BoolVar(&deviceOnly, "device", false, "sign in with a code only, without a browser link for this machine")
	cmd.MarkFlagsMutuallyExclusive("token", "token-stdin", "device")
	return cmd
}

// signIn runs the sign-in through the dashboard and checks that the API takes the result.
func signIn(ctx context.Context, state *State, server string, deviceOnly bool) (auth.Session, error) {
	oauthClient := state.oauthClient()
	discoverCtx, cancel := state.withTimeout(ctx)
	endpoints, err := oauthClient.Discover(discoverCtx, server)
	cancel()
	if errors.Is(err, oauth.ErrNotOffered) {
		return auth.Session{}, err
	}
	if err != nil {
		return auth.Session{}, clierr.Wrap("sign_in_failed", "could not start signing in: "+err.Error(), clierr.ExitNetwork, err)
	}

	// The user needs these lines whatever the output format is, so they go to stderr unconditionally.
	show := func(prompt oauth.Prompt) {
		fmt.Fprintln(state.Err, "Sign in to Nexrender")
		if prompt.BrowserURL != "" {
			fmt.Fprintf(state.Err, "\n  Open this link in a browser on this machine:\n  %s\n", prompt.BrowserURL)
		}
		if prompt.UserCode != "" {
			where := "Go to"
			if prompt.BrowserURL != "" {
				where = "Or, on another device, go to"
			}
			fmt.Fprintf(state.Err, "\n  %s %s\n  and enter the code %s\n", where, prompt.VerificationURL, prompt.UserCode)
		}
		fmt.Fprintln(state.Err, "\nWaiting for you to finish in the browser...")
	}

	// As long as the code lives at the server, with some room.
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	tokens, err := oauthClient.SignIn(waitCtx, endpoints, deviceOnly, show)
	if errors.Is(err, oauth.ErrNotOffered) {
		return auth.Session{}, err
	}
	if err != nil {
		return auth.Session{}, &clierr.Error{Code: "sign_in_failed", Message: err.Error(), Hint: "Run nexrender auth login to try again.", ExitCode: clierr.ExitAuth, Cause: err}
	}
	if err := verifyToken(ctx, server, tokens.AccessToken, state.Timeout); err != nil {
		return auth.Session{}, err
	}
	return auth.Session{
		AccessToken:        tokens.AccessToken,
		RefreshToken:       tokens.RefreshToken,
		ExpiresAt:          tokens.ExpiresAt,
		TokenEndpoint:      endpoints.Token,
		RevocationEndpoint: endpoints.Revocation,
	}, nil
}

// endSession tells the server a sign-in is over. Best effort: the local copy is removed either way.
func endSession(ctx context.Context, state *State, session *auth.Session) {
	if session == nil || session.RevocationEndpoint == "" {
		return
	}
	ctx, cancel := state.withTimeout(ctx)
	defer cancel()
	_ = state.oauthClient().Revoke(ctx, session.RevocationEndpoint, session.AccessToken)
}

func newAuthLogoutCommand(state *State) *cobra.Command {
	return &cobra.Command{
		Use: "logout", Short: "Sign out and remove the stored credential", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := state.Resolve(false)
			if err != nil {
				return err
			}
			endSession(cmd.Context(), state, resolved.Session)
			if err := state.Credential.Delete(resolved.Profile); err != nil {
				return err
			}
			return state.Printer(state.Out).Success(map[string]string{"profile": resolved.Profile}, "Removed stored credential for "+resolved.Profile, nil)
		},
	}
}

func verifyToken(ctx context.Context, server, token string, timeout time.Duration) error {
	apiClient, err := client.New(server, token, timeout)
	if err != nil {
		return err
	}
	limit := 1
	minimal := api.ListJobsParamsMinimal("true")
	response, err := apiClient.V2.ListJobsWithResponse(ctx, &api.ListJobsParams{Limit: &limit, Minimal: &minimal})
	if err != nil {
		return client.NetworkError(err)
	}
	if response.StatusCode() != http.StatusOK {
		return client.HTTPError(response.StatusCode(), response.Body, response.HTTPResponse.Header)
	}
	return nil
}
