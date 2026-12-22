package phone

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartServesTheAppWithItsToken(t *testing.T) {
	dir := t.TempDir()
	r, err := Start(Options{Dir: filepath.Join(dir, "data"), Library: filepath.Join(dir, "Music")})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	if !strings.HasPrefix(r.Origin, "http://127.0.0.1:") || !strings.Contains(r.Origin, "/login?token=") {
		t.Fatal(r.Origin)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(r.Origin)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<html") {
		t.Fatal(resp.StatusCode)
	}
	base := strings.Split(r.Origin, "/login")[0]
	if resp, err := http.Get(base + "/api/action/ares.library"); err == nil && resp.StatusCode == 200 {
		t.Fatal("API answered without the login cookie")
	}
	req, _ := http.NewRequest("POST", base+"/api/action/ares.library_folder", strings.NewReader("{}"))
	req.Header.Set("X-Ares", "1")
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), filepath.Join(dir, "Music")) {
		t.Fatal(resp.StatusCode, string(b))
	}
}

// With a real launcher (ARES_PYLAUNCH=/path/to/pylaunch and ARES_PYHOME), the phone node runs
// yt-dlp through it exactly as the Android build does.
func TestPhoneRunsBundledYtDlp(t *testing.T) {
	launcher, home := os.Getenv("ARES_PYLAUNCH"), os.Getenv("ARES_PYHOME")
	if launcher == "" || home == "" {
		t.Skip("set ARES_PYLAUNCH and ARES_PYHOME")
	}
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	_ = os.MkdirAll(native, 0o755)
	data, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(native, "libpylaunch.so"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := Start(Options{Dir: filepath.Join(dir, "data"), Library: filepath.Join(dir, "Music"), NativeDir: native, PythonHome: home})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	out, err := r.Node().HelperVersion(context.Background())
	if err != nil || !strings.HasPrefix(out, "20") {
		t.Fatalf("yt-dlp through the launcher: %q %v", out, err)
	}
	t.Log("yt-dlp", out)
}
