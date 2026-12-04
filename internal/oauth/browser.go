package oauth

import (
	"errors"
	"os/exec"
	"runtime"
)

// OpenBrowser opens the URL in the user's default browser. It fails on a machine that has none, which is
// fine: the link is printed too.
func OpenBrowser(address string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", address)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		path, err := exec.LookPath("xdg-open")
		if err != nil {
			return errors.New("no browser opener found")
		}
		command = exec.Command(path, address)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}
