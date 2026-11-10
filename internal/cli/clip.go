package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/atotto/clipboard"
)

var mdRe = regexp.MustCompile("(?m)^(#{1,6} |[-*] |\\d+\\. |```)")

// LooksLikeMarkdown is the heuristic for treating pasted text as Markdown.
func LooksLikeMarkdown(s string) bool { return mdRe.MatchString(s) }

// clipItem is clipboard content written to a temp file.
type clipItem struct {
	Path string // temp file
	Name string // share path
	MIME string
}

// readClipboard returns an image (macOS, PNG) or text from the clipboard.
func readClipboard(tmpDir string) (clipItem, error) {
	if runtime.GOOS == "darwin" {
		p := filepath.Join(tmpDir, "clipboard.png")
		script := `set f to open for access POSIX file "` + p + `" with write permission
write (the clipboard as «class PNGf») to f
close access f`
		if err := exec.Command("osascript", "-e", script).Run(); err == nil {
			if st, err := os.Stat(p); err == nil && st.Size() > 0 {
				return clipItem{Path: p, Name: "clipboard.png", MIME: "image/png"}, nil
			}
		}
	}
	text, err := clipboard.ReadAll()
	if err != nil {
		return clipItem{}, err
	}
	if strings.TrimSpace(text) == "" {
		return clipItem{}, errors.New("clipboard is empty")
	}
	item := clipItem{Name: "clipboard.txt", MIME: "text/plain"}
	if LooksLikeMarkdown(text) {
		item.Name, item.MIME = "clipboard.md", "text/markdown"
	}
	item.Path = filepath.Join(tmpDir, item.Name)
	return item, os.WriteFile(item.Path, []byte(text), 0o600)
}

func copyToClipboard(s string) bool { return clipboard.WriteAll(s) == nil }

func openURL(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, u).Start()
}
