package auth

import (
	"net/url"
	"os/exec"
	"runtime"
	"strings"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

// OpenBrowser opens an http(s) URL with the operating system's browser
// launcher without invoking a shell.
func OpenBrowser(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return apperr.New(apperr.CodeUsage, "invalid browser URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return apperr.New(apperr.CodeUsage, "browser URL must use http or https")
	}

	var candidates [][]string
	switch runtime.GOOS {
	case "darwin":
		candidates = [][]string{{"open", rawURL}}
	case "windows":
		candidates = [][]string{{"rundll32", "url.dll,FileProtocolHandler", rawURL}}
	default:
		candidates = [][]string{
			{"xdg-open", rawURL},
			{"gio", "open", rawURL},
		}
	}

	for _, args := range candidates {
		cmd := exec.Command(args[0], args[1:]...)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return apperr.New(apperr.CodeUnsupported, "unable to open browser")
}
