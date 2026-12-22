package phone

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"sort"
)

// Android keeps its trusted roots one file per certificate, named by OpenSSL's old
// subject hash. The bundled Python's OpenSSL 3 looks certificates up by the new hash, so
// pointing SSL_CERT_DIR at these folders finds nothing and every HTTPS request fails with
// CERTIFICATE_VERIFY_FAILED. Instead, each start gathers the phone's current roots into
// one PEM file for SSL_CERT_FILE. Android 14+ updates its roots through the Conscrypt
// module (the apex folder), so that one is read first. Certificate checks stay on.
var caDirs = []string{"/apex/com.android.conscrypt/cacerts", "/system/etc/security/cacerts"}

// buildCABundle writes the phone's trusted roots to dir/cacerts.pem and returns its path
// and how many certificates it holds.
func buildCABundle(dir string) (string, int, error) {
	seen := map[[32]byte]bool{}
	var out bytes.Buffer
	for _, d := range caDirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.Type().IsRegular() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			raw, err := os.ReadFile(filepath.Join(d, name))
			if err != nil || len(raw) > 64<<10 {
				continue
			}
			// The files hold a text dump of the certificate followed by its PEM block.
			for rest := raw; ; {
				var b *pem.Block
				b, rest = pem.Decode(rest)
				if b == nil {
					break
				}
				if b.Type != "CERTIFICATE" {
					continue
				}
				c, err := x509.ParseCertificate(b.Bytes)
				if err != nil || !c.IsCA {
					continue
				}
				sum := sha256.Sum256(b.Bytes)
				if seen[sum] {
					continue
				}
				seen[sum] = true
				_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: b.Bytes})
			}
		}
	}
	if len(seen) == 0 {
		return "", 0, errors.New("no trusted certificates found on this phone")
	}
	path := filepath.Join(dir, "cacerts.pem")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o600); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", 0, err
	}
	return path, len(seen), nil
}
