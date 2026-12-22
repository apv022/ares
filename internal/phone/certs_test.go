package phone

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testCA(t *testing.T, name string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c, key, der
}

// androidFile writes a certificate the way Android's cacerts folders hold it: a text
// dump, then the PEM block, under an old-style subject hash name.
func androidFile(t *testing.T, dir, name string, der []byte) {
	t.Helper()
	body := "Certificate:\n    Data:\n        Version: 3 (0x2)\n" + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPhoneRootsBecomeOneBundlePythonTrusts(t *testing.T) {
	apex, system, out := t.TempDir(), t.TempDir(), t.TempDir()
	old := caDirs
	caDirs = []string{apex, filepath.Join(t.TempDir(), "missing"), system}
	defer func() { caDirs = old }()
	ca, key, der := testCA(t, "Ares test root")
	_, _, other := testCA(t, "Other root")
	androidFile(t, apex, "5ad8a5d6.0", der)
	androidFile(t, system, "5ad8a5d6.0", der) // the same root in both folders counts once
	androidFile(t, system, "b0e59380.0", other)
	if err := os.WriteFile(filepath.Join(system, "junk.0"), []byte("not a certificate"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, n, err := buildCABundle(out)
	if err != nil || n != 2 {
		t.Fatal(path, n, err)
	}
	// A server whose certificate that root signed.
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, ca, &leafKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}}
	srv.StartTLS()
	defer srv.Close()
	url := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 to check the bundle with OpenSSL")
	}
	code := "import sys,urllib.request;print(urllib.request.urlopen(sys.argv[1],timeout=10).read().decode())"
	run := func(env ...string) (string, error) {
		cmd := exec.Command(py, "-I", "-S", "-c", code, url)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	// The old way: a folder of old-hash names. OpenSSL 3 finds nothing there.
	if got, err := run("SSL_CERT_FILE=/nonexistent", "SSL_CERT_DIR="+system); err == nil {
		t.Fatalf("old-hash folder unexpectedly trusted: %s", got)
	} else if !strings.Contains(got, "CERTIFICATE_VERIFY_FAILED") {
		t.Fatalf("unexpected failure: %s", got)
	}
	if got, err := run("SSL_CERT_FILE="+path, "SSL_CERT_DIR=/nonexistent"); err != nil || strings.TrimSpace(got) != "ok" {
		t.Fatalf("bundle not trusted: %v: %s", err, got)
	}
}

func TestNoRootsIsAnError(t *testing.T) {
	old := caDirs
	caDirs = []string{t.TempDir()}
	defer func() { caDirs = old }()
	if _, _, err := buildCABundle(t.TempDir()); err == nil {
		t.Fatal("empty bundle")
	}
}
