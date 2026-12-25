package node

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// A faster JavaScript runtime for YouTube's challenges, when the Anchor has one. yt-dlp
// solves YouTube's challenge for every song by running YouTube's player script, and with
// the QuickJS that Ares carries that takes seconds of a core (APV, Dec 25: about nine
// seconds a song on a one-core homelab). Deno, Node or Bun, if installed on the host, do the
// same in a fraction of the time, so Ares uses the first of them that yt-dlp accepts, and
// QuickJS otherwise. Ares installs nothing.

// FindFastJS looks for Deno, Node and Bun on the host and keeps the first that yt-dlp
// accepts. It returns what it found, for the log.
func (n *Node) FindFastJS(ctx context.Context) string {
	if n.bundled == "" || n.jsRuntime == "" {
		return "no yt-dlp with JavaScript in this build"
	}
	for _, name := range []string{"deno", "node", "bun"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if got := n.checkJSRuntime(ctx, name, path); strings.HasPrefix(got, "ok") {
			n.starts.mu.Lock()
			n.fastJS = name + ":" + path
			n.starts.mu.Unlock()
			return got
		} else {
			n.logf("ares: %s at %s isn't usable by yt-dlp: %s", name, path, got)
		}
	}
	return "none found (Deno, Node or Bun would make each song's lookup faster than QuickJS)"
}

// jsRuntimeArgs are yt-dlp's arguments for the JavaScript runtime to use.
func (n *Node) jsRuntimeArgs() []string {
	n.starts.mu.Lock()
	fast := n.fastJS
	n.starts.mu.Unlock()
	switch {
	case fast != "":
		return []string{"--no-js-runtimes", "--js-runtimes", fast}
	case n.jsRuntime != "":
		return []string{"--no-js-runtimes", "--js-runtimes", "quickjs:" + n.jsRuntime}
	}
	return []string{"--no-js-runtimes"}
}

// JSRuntimeName says which runtime yt-dlp uses, for Settings.
func (n *Node) JSRuntimeName() string {
	n.starts.mu.Lock()
	fast := n.fastJS
	n.starts.mu.Unlock()
	if name, _, ok := strings.Cut(fast, ":"); ok {
		return name
	}
	if n.jsRuntime != "" {
		return "quickjs"
	}
	return "none"
}

func (n *Node) checkJSRuntime(ctx context.Context, name, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".helper-")
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(dir)
	code := "import sys\n" +
		"from yt_dlp import YoutubeDL\n" +
		"y=YoutubeDL({'quiet':True,'js_runtimes':{sys.argv[1]:{'path':sys.argv[2]}}})\n" +
		"info=y._js_runtimes[sys.argv[1]].info\n" +
		"assert info and info.supported, 'not supported'\n" +
		"print('ok', info.name+'-'+info.version)"
	args := []string{"-I", "-S", "-B", "-c", code, name, path}
	if n.pythonHome != "" {
		args = append([]string{"--ares-home", n.pythonHome}, args...)
	}
	cmd := exec.CommandContext(ctx, n.bundled, args...)
	cmd.Dir, cmd.Env = dir, append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LANG=C.UTF-8", "TMPDIR=" + dir}, n.helperEnv...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lines := strings.Split(text, "\n")
		return "failed: " + clip(strings.TrimSpace(lines[len(lines)-1]), 200)
	}
	return clip(text, 200)
}
