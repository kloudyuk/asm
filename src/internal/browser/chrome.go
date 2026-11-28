package browser

import (
	"fmt"
	"os"
	"os/exec"
)

func findChrome() (string, error) {
	for _, name := range []string{"google-chrome", "chromium"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	path := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	return "", fmt.Errorf("Chrome executable not found; install Chrome or put google-chrome on PATH")
}
