package node

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Download details keep what was tried and drop links, proxy settings and tokens.
func TestDownloadDetailsLeaveOutLinksAndTokens(t *testing.T) {
	n := openTestNode(t)
	n.jsRuntime = "/data/app/~~x/io.solarae.ares-1/lib/arm64/libqjs.so"
	r := n.newDownloadReport("abcdefghijk")
	tr := r.try(1, nil)
	stderr := strings.Join([]string{
		"[debug] Command-line config: ['--proxy', 'http://ares:secret@127.0.0.1:4444']",
		"[debug] yt-dlp version stable@2026.12.12 from yt-dlp/yt-dlp [0a046790f] (zip)",
		"[debug] Proxy map: {'all': 'http://ares:secret@127.0.0.1:4444'}",
		"[debug] JS runtimes: quickjs-ng-0.18.0",
		"[youtube] abcdefghijk: Downloading tv_samsung player API JSON",
		"[jsc:quickjs] Solving JS challenges using quickjs",
		"[debug] Invoking http downloader on \"https://rr3---sn-x.googlevideo.com/videoplayback?expire=1&sig=AOq0QJ8wRgIhAKLongSignatureValue1234567890abcdefgh&pot=MnTokenValue\"",
		"[info] abcdefghijk: Downloading 1 format(s): 140",
		"ERROR: unable to download video data: HTTP Error 403: Forbidden",
	}, "\n") + "\n"
	_, _ = tr.Write([]byte(stderr))
	r.result(tr, errors.New("YouTube said: unable to download video data: HTTP Error 403: Forbidden"))
	got, _ := n.SongReport(context.Background(), "")
	text := got["text"].(string)
	for _, want := range []string{"JavaScript runtime: QuickJS, bundled", "Try 1: yt-dlp's defaults", "stable@2026.12.12",
		"JS runtimes: quickjs-ng-0.18.0", "tv_samsung player API JSON", "Solving JS challenges", "format(s): 140", "HTTP Error 403", "Result: failed"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, bad := range []string{"secret", "127.0.0.1", "videoplayback", "sig=", "pot=", "googlevideo", "LongSignature"} {
		if strings.Contains(text, bad) {
			t.Errorf("details hold %q:\n%s", bad, text)
		}
	}
	if string(tr.errorLines()) == "" || !strings.Contains(string(tr.errorLines()), "403") {
		t.Fatal("error lines lost")
	}
}

// Settings and the download details say which Ares answered and where it runs.
func TestAboutSaysVersionAndPlace(t *testing.T) {
	n, err := Open(Options{Dir: t.TempDir(), Place: "this phone", Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	a := n.About(context.Background())
	if a["where"] != "this phone" || a["version"] == "" {
		t.Fatalf("about: %v", a)
	}
	r := n.newDownloadReport("abcdefghijk")
	if first := strings.SplitN(r.String(), "\n", 2)[0]; first != "Ares "+a["version"]+" on this phone" {
		t.Fatalf("first line %q", first)
	}
}
