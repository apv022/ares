package main

import (
	"bytes"
	"crypto/sha256"
	"io"
	"log"
	"os"
	"path/filepath"
)

// refreshCommand keeps the ares command that install.sh put in ~/.local/bin on the same
// version as the Ares that Sol runs: when Sol updates Ares from its update list, the next
// start copies the new binary over the old command. Only a file that is an Ares binary is
// replaced, and only when it differs.
func refreshCommand(logger *log.Logger) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	dst := filepath.Join(home, ".local", "bin", "ares")
	info, err := os.Lstat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return // no command installed, or one the person set up themselves (a link)
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	if same, _ := filepath.EvalSymlinks(self); same == dst {
		return
	}
	mine, err := fileSum(self)
	if err != nil {
		return
	}
	theirs, err := fileSum(dst)
	if err != nil || theirs == mine || !isAres(dst) {
		return
	}
	in, err := os.Open(self)
	if err != nil {
		return
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".ares.*")
	if err != nil {
		return
	}
	_, err = io.Copy(tmp, in)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		logger.Printf("ares: couldn't update the ares command in %s: %v", dst, err)
		return
	}
	logger.Printf("ares: the ares command in %s now matches this Ares", dst)
}

func fileSum(p string) ([sha256.Size]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [sha256.Size]byte{}, err
	}
	var out [sha256.Size]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

// isAres reports whether a file is an Ares build (its module path is in the binary).
func isAres(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	marker := []byte("github.com/apv022/ares")
	var tail []byte
	for {
		n, err := f.Read(buf)
		chunk := append(tail, buf[:n]...)
		if bytes.Contains(chunk, marker) {
			return true
		}
		if len(chunk) > len(marker) {
			tail = append([]byte(nil), chunk[len(chunk)-len(marker):]...)
		}
		if err != nil {
			return false
		}
	}
}
