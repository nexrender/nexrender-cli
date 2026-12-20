package client

import (
	"strings"
	"testing"

	"github.com/nexrender/nexrender-cli/internal/clierr"
)

func TestV3Root(t *testing.T) {
	tests := map[string]string{
		"https://api.nexrender.com/api/v2": "https://api.nexrender.com/api",
		"http://localhost:3000/api/v2/":    "http://localhost:3000/api",
		"http://localhost:3000/custom":     "http://localhost:3000/custom",
	}
	for input, expected := range tests {
		if actual := v3Root(input); actual != expected {
			t.Fatalf("v3Root(%q) = %q, want %q", input, actual, expected)
		}
	}
}

func TestScriptingErrorHints(t *testing.T) {
	for _, tc := range []struct {
		status     int
		code, hint string
	}{
		{403, "SCRIPTING_DISABLED", "team"},
		{400, "SCRIPT_INTEGRITY", "exact source bytes"},
		{400, "INVALID_SCRIPT", "optional digest"},
		{400, "SCRIPTING_UNSUPPORTED", "renderer"},
		{409, "SCRIPTING_POLICY_CHANGED", "job state"},
		{503, "SCRIPTING_UNAVAILABLE", "capabilities"},
		{503, "LOTTIE_RENDER_UNAVAILABLE", "Lottie rendering"},
		{403, "LOTTIE_RENDER_DISABLED", "Lottie rendering access"},
	} {
		err := HTTPError(tc.status, []byte(`{"error":"rejected","errorCode":"`+tc.code+`"}`), nil)
		detail, ok := err.(*clierr.Error)
		if !ok || !strings.Contains(detail.Hint, tc.hint) || detail.Message != "rejected" {
			t.Fatal(err)
		}
	}
}

func TestScriptingPermissionIsDistinctFromInvalidCredentials(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		code   string
		exit   int
	}{
		{403, `{"errorCode":"SCRIPTING_DISABLED"}`, "scripting_disabled", clierr.ExitValidation},
		{403, `{"errorCode":"LOTTIE_RENDER_DISABLED"}`, "lottie_render_disabled", clierr.ExitValidation},
		{403, `{"error":"forbidden"}`, "authentication_failed", clierr.ExitAuth},
		{401, `{"error":"invalid API key"}`, "authentication_failed", clierr.ExitAuth},
	} {
		got := HTTPError(tc.status, []byte(tc.body), nil).(*clierr.Error)
		if got.Code != tc.code || got.ExitCode != tc.exit {
			t.Fatalf("status %d returned %s with exit %d", tc.status, got.Code, got.ExitCode)
		}
	}
}
