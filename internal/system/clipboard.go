package system

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// CopyToClipboard copies text using the session clipboard helper.
func CopyToClipboard(text string) error {
	type candidate struct {
		name string
		args []string
	}
	var candidates []candidate
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		candidates = append(candidates, candidate{"wl-copy", nil})
	}
	candidates = append(candidates,
		candidate{"xclip", []string{"-selection", "clipboard"}},
		candidate{"xsel", []string{"--clipboard", "--input"}},
	)
	for _, c := range candidates {
		path, err := exec.LookPath(c.name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, c.args...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return nil
		}
	}
	return errors.New("未找到可用的剪贴板工具（xclip / xsel / wl-copy）")
}
