package validate

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestOptionalScriptDigest(t *testing.T) {
	const prefix = `{"template":{"id":"tpl"},"assets":[{"type":"job","assets":[{"type":"script","src":"https://assets.example.test/a.js"`
	const suffix = `}]}]}`
	digest := strings.Repeat("aF09", 16)
	for _, pin := range []string{"", `,"digest":"` + digest + `"`} {
		if _, err := JobPayload([]byte(prefix + pin + suffix)); err != nil {
			t.Fatal(err)
		}
	}
	for _, pin := range []string{`"short"`, `"` + digest + `A"`, `"` + digest[:63] + `G"`, `null`, `42`} {
		_, err := JobPayload([]byte(prefix + `,"digest":` + pin + suffix))
		if err == nil || !strings.Contains(err.Error(), "assets[0].assets[0].digest") {
			t.Fatalf("invalid digest was not identified: %v", err)
		}
	}
}

func TestDigestPathsFollowJobsOnly(t *testing.T) {
	const literal = `{"type":"script","src":"https://example.test/script.js","parameters":[{"key":"catalog","value":{"assets":[{"type":"script","digest":"data"}]}}]}`
	const prefix = `{"assets":[` + literal + `,{"type":"job","assets":[{"type":"job","assets":[]},{"type":"job","assets":[` + literal + `,`
	const suffix = `]}]}]}`
	if err := ScriptDigests([]byte(prefix + literal + suffix)); err != nil {
		t.Fatal(err)
	}
	err := ScriptDigests([]byte(prefix + `{"type":"script","digest":"short"}` + suffix))
	if err == nil || !strings.Contains(err.Error(), "assets[1].assets[1].assets[1].digest") {
		t.Fatalf("wrong nested asset location: %v", err)
	}
}

func TestInlineDigestUsesExactBytes(t *testing.T) {
	const source = `nx.log("café, 20% off")` + "\r\n"
	const raw = "data:text/javascript,"
	const encoded = "data:application/javascript;base64,"
	check := func(src string) error {
		asset := map[string]string{"type": "script", "src": src, "digest": strings.ToUpper(ScriptDigest([]byte(source)))}
		body, _ := json.Marshal(map[string]any{"assets": []any{asset}})
		return ScriptDigests(body)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(source))
	for _, src := range []string{raw + source, encoded + b64} {
		if err := check(src); err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range []string{raw + strings.TrimSpace(source), encoded + b64 + "\n", encoded + "!", "data:text/plain," + source} {
		if err := check(src); err == nil || !strings.Contains(err.Error(), "assets[0]") || strings.Contains(err.Error(), "café") {
			t.Fatalf("did not safely reject invalid inline script: %v", err)
		}
	}
}
