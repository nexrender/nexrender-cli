package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

const serviceName = "nexrender-cli"

type Credential struct {
	Token  string `json:"-"`
	Source string `json:"source"`
	// Session is set when the credential is a sign-in through the dashboard, not an API token.
	Session *Session `json:"-"`
}

// Session is a sign-in through the dashboard: an access token that runs out, the refresh token that renews
// it, and where to renew and end it. It is stored where an API token would be, as JSON.
type Session struct {
	AccessToken        string    `json:"accessToken"`
	RefreshToken       string    `json:"refreshToken"`
	ExpiresAt          time.Time `json:"expiresAt"`
	TokenEndpoint      string    `json:"tokenEndpoint"`
	RevocationEndpoint string    `json:"revocationEndpoint,omitempty"`
}

// Encode is the stored form of a session, to hand to Store.Set.
func (s Session) Encode() string {
	data, _ := json.Marshal(s)
	return string(data)
}

// Parse reads a stored value: a session's JSON, or else an API token as it is.
func Parse(value, source string) Credential {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "{") {
		var session Session
		if json.Unmarshal([]byte(value), &session) == nil && session.AccessToken != "" {
			return Credential{Token: session.AccessToken, Source: source, Session: &session}
		}
	}
	return Credential{Token: value, Source: source}
}

// Locker is a Store that can keep two CLI runs from renewing the same session at once. Renewing replaces
// the refresh token, so the second run has to wait and read what the first one stored.
type Locker interface {
	Lock(profile string) (unlock func(), err error)
}

type Store interface {
	Get(profile string) (Credential, error)
	Set(profile, token string) (string, error)
	Delete(profile string) error
}

type DefaultStore struct {
	FilePath string
}

func NewDefaultStore() (*DefaultStore, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("find user config directory: %w", err)
	}
	return &DefaultStore{FilePath: filepath.Join(dir, "nexrender", "credentials.json")}, nil
}

func (s *DefaultStore) Get(profile string) (Credential, error) {
	if token := strings.TrimSpace(os.Getenv("NEXRENDER_API_KEY")); token != "" {
		return Credential{Token: token, Source: "environment"}, nil
	}
	if token, err := keyring.Get(serviceName, profile); err == nil && strings.TrimSpace(token) != "" {
		return Parse(token, "keyring"), nil
	}
	values, err := s.readFile()
	if err != nil {
		return Credential{}, err
	}
	if token := strings.TrimSpace(values[profile]); token != "" {
		return Parse(token, "file"), nil
	}
	return Credential{}, os.ErrNotExist
}

func (s *DefaultStore) Set(profile, token string) (string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("token cannot be empty")
	}
	if err := keyring.Set(serviceName, profile, token); err == nil {
		return "keyring", nil
	}
	// The keyring refused (none on this machine, or the value is too long for it). Drop what it may still
	// hold for the profile, or Get would keep finding that older value first.
	_ = keyring.Delete(serviceName, profile)
	values, err := s.readFile()
	if err != nil {
		return "", err
	}
	values[profile] = token
	if err := s.writeFile(values); err != nil {
		return "", err
	}
	return "file", nil
}

func (s *DefaultStore) Delete(profile string) error {
	_ = keyring.Delete(serviceName, profile)
	values, err := s.readFile()
	if err != nil {
		return err
	}
	delete(values, profile)
	return s.writeFile(values)
}

func (s *DefaultStore) Lock(profile string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.FilePath), 0o700); err != nil {
		return nil, fmt.Errorf("create credential directory: %w", err)
	}
	path := filepath.Join(filepath.Dir(s.FilePath), "session-"+profile+".lock")
	deadline := time.Now().Add(20 * time.Second)
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("lock credentials: %w", err)
		}
		// A run that died mid-renewal leaves its lock behind; a renewal never takes this long.
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > 30*time.Second {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("another nexrender command is renewing the sign-in; try again")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *DefaultStore) readFile() (map[string]string, error) {
	data, err := os.ReadFile(s.FilePath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	values := map[string]string{}
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("parse credentials: %w", err)
	}
	return values, nil
}

func (s *DefaultStore) writeFile(values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(s.FilePath), 0o700); err != nil {
		return fmt.Errorf("create credential directory: %w", err)
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return fmt.Errorf("encode credentials: %w", err)
	}
	data = append(data, '\n')
	tmp := s.FilePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write credentials: %w", err)
	}
	if err := os.Rename(tmp, s.FilePath); err != nil {
		return fmt.Errorf("replace credentials: %w", err)
	}
	return nil
}
