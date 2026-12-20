package validate

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nexrender/nexrender-cli/internal/clierr"
)

const MaxScriptBytes = 256 * 1024

func ScriptDigest(source []byte) string {
	sum := sha256.Sum256(source)
	return hex.EncodeToString(sum[:])
}

func ValidSource(source []byte) bool {
	return len(source) > 0 && len(source) <= MaxScriptBytes && utf8.Valid(source) && !bytes.ContainsRune(source, 0)
}

type digestAsset struct {
	Type   string
	Src    json.RawMessage
	Digest json.RawMessage
	Assets []digestAsset
}

// ScriptDigests validates only explicit script pins. Keep the generated asset
// unions intact and decode nested jobs once. The worker verifies remote bytes.
func ScriptDigests(data []byte) error {
	var job struct{ Assets []digestAsset }
	if err := json.Unmarshal(data, &job); err != nil {
		return clierr.Validation("invalid job assets", "Use an array of asset objects.")
	}
	return checkAssets(job.Assets, nil)
}

func assetPath(indices []int) string {
	var path strings.Builder
	for i, index := range indices {
		if i > 0 {
			path.WriteByte('.')
		}
		fmt.Fprintf(&path, "assets[%d]", index)
	}
	return path.String()
}

func checkAssets(assets []digestAsset, parents []int) error {
	for i, asset := range assets {
		switch asset.Type {
		case "job":
			if err := checkAssets(asset.Assets, append(parents, i)); err != nil {
				return err
			}
		case "script":
			if asset.Digest == nil {
				continue
			}
			path := assetPath(append(parents, i))
			var digest string
			if json.Unmarshal(asset.Digest, &digest) != nil || !validDigest(digest) {
				return clierr.Validation(path+".digest must be a SHA-256 digest in 64 hexadecimal digits",
					"Use nexrender scripting check --file script.js --jq '.data.digest' to hash the exact file.")
			}
			var src string
			if json.Unmarshal(asset.Src, &src) != nil || src == "" {
				return clierr.Validation(path+".src is required with a digest", "Supply the script URL or inline JavaScript.")
			}
			if strings.HasPrefix(src, "data:") {
				if err := checkInlineDigest(src, digest, path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validDigest(value string) bool {
	if len(value) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// Inline JavaScript is literal UTF-8 or standard padded base64. Only compare
// bytes already provided by the caller. Never download a URL during validation.
func checkInlineDigest(src, digest, path string) error {
	header, payload, found := strings.Cut(src, ",")
	mime, encoding, encoded := strings.Cut(strings.ToLower(header), ";")
	invalid := func() error {
		return clierr.Validation(path+".src is not a valid inline script with a digest",
			"Use data:text/javascript, followed by literal JavaScript, or data:text/javascript;base64, and standard padded base64.")
	}
	if !found || (mime != "data:text/javascript" && mime != "data:application/javascript") {
		return invalid()
	}
	source := []byte(payload)
	if encoded {
		decoded, err := base64.StdEncoding.Strict().DecodeString(payload)
		if encoding != "base64" || err != nil || base64.StdEncoding.EncodeToString(decoded) != payload {
			return invalid()
		}
		source = decoded
	}
	if !ValidSource(source) {
		return invalid()
	}
	if !strings.EqualFold(ScriptDigest(source), digest) {
		return clierr.Validation(path+".digest does not match the inline script", "Check the exact UTF-8 source bytes, including line endings.")
	}
	return nil
}
