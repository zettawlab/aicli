// clipboard.go copies text to the system clipboard: a native tool when one
// is installed, else an OSC 52 escape the terminal applies itself (works
// over SSH in most modern terminals).
package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// copyToClipboard copies text, reporting whether a native tool handled it
// (false means the OSC 52 fallback was sent, which can't confirm success).
func copyToClipboard(text string) (native bool) {
	for _, c := range clipboardTools() {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if cmd.Run() == nil {
			return true
		}
	}
	// OSC 52: ESC ] 52 ; c ; <base64> BEL. Sent on stderr, which shares the
	// terminal but not Bubble Tea's stdout render buffer.
	fmt.Fprintf(os.Stderr, "\x1b]52;c;%s\a", base64.StdEncoding.EncodeToString([]byte(text)))
	return false
}

// clipboardTools lists native clipboard writers in preference order.
func clipboardTools() [][]string {
	switch runtime.GOOS {
	case "darwin":
		return [][]string{{"pbcopy"}}
	case "windows":
		return [][]string{{"clip.exe"}}
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			return [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}}
		}
		if os.Getenv("DISPLAY") != "" {
			return [][]string{{"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}}
		}
		return nil
	}
}
