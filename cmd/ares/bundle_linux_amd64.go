//go:build linux && amd64 && !android

package main

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/ares/internal/store"
)

//go:embed audio
var assets embed.FS

func installHelper(dir string) (string, error) {
	const base = "audio/runtime/"
	manifest, err := assets.ReadFile(base + "SHA256SUMS")
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(string(manifest), "\n"), "\n")
	// qjs is QuickJS, which yt-dlp runs YouTube's JavaScript challenges with.
	names := []string{"python", "python._pth", "modules.zip", "NOTICES", "qjs"}
	if len(lines) != len(names) {
		return "", fmt.Errorf("incomplete embedded audio manifest")
	}
	folder := filepath.Join(dir, "tools", fmt.Sprintf("audio-%x", sha256.Sum256(manifest)))
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", err
	}
	for i, name := range names {
		b, e := assets.ReadFile(base + name)
		if e != nil {
			return "", e
		}
		sum := sha256.Sum256(b)
		if lines[i] != fmt.Sprintf("%x  %s", sum, name) {
			return "", fmt.Errorf("embedded checksum mismatch for %s", name)
		}
		p := filepath.Join(folder, name)
		mode := os.FileMode(0600)
		if name == "python" || name == "qjs" {
			mode = 0700
		}
		if info, e := os.Lstat(p); e == nil && info.Mode().IsRegular() && info.Mode().Perm() == mode && info.Size() == int64(len(b)) {
			if old, e := os.ReadFile(p); e == nil && sha256.Sum256(old) == sum {
				continue
			}
		}
		if err := store.WriteFileAtomic(p, b, mode); err != nil {
			return "", err
		}
	}
	return filepath.Join(folder, "python"), nil
}

func helperNotices() {
	if data, err := assets.ReadFile("audio/runtime/NOTICES"); err == nil {
		fmt.Println(string(data))
	}
}
