package shell

import (
	"os"
	"path/filepath"
	"runtime"
)

func DataRoot() string {
	if d := os.Getenv("HYPERCUBE_DATA"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if ad := os.Getenv("APPDATA"); ad != "" {
			return filepath.Join(ad, "Hypercube")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".hypercube")
	}
	return "hypercube-data"
}

type Session struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}
