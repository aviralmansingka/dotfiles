package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeGitHubApp(t *testing.T) (string, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app/installations/77/access_tokens" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey"):
			var body struct{ Repositories []string }
			json.NewDecoder(r.Body).Decode(&body)
			var repos []map[string]string
			for _, n := range body.Repositories {
				repos = append(repos, map[string]string{"full_name": "ana/" + n})
			}
			json.NewEncoder(w).Encode(map[string]any{"token": "ghs_doctor_token", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "repositories": repos})
		case r.URL.Path == "/app":
			w.Write([]byte(`{"slug":"ana-missions"}`))
		case strings.HasPrefix(r.URL.Path, "/users/"):
			w.Write([]byte(`{"id":5}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	return srv.URL, base64.StdEncoding.EncodeToString([]byte(pemText))
}

func TestDoctorMintsAGitHubTokenAndListsItsRepos(t *testing.T) {
	path, _ := doctorFileBus(t)
	doctorEnv(t, path)
	url, key := fakeGitHubApp(t)
	cfg := filepath.Join(t.TempDir(), "dispatch.yaml")
	must(t, os.WriteFile(cfg, []byte("timeout: 15m\ngithub:\n  repos: [dotfiles, vault]\n"), 0o600))
	t.Setenv("MISSION_DISPATCH_CONFIG", cfg)
	t.Setenv("MISSION_GITHUB_API_URL", url)
	t.Setenv("MISSION_GITHUB_APP_ID", "4242")
	t.Setenv("MISSION_GITHUB_INSTALLATION_ID", "77")
	t.Setenv("MISSION_GITHUB_APP_PRIVATE_KEY", key)
	code, out := runDoctorCommand(t)
	if code != 0 || !strings.Contains(out, "github      minted a token for ana/dotfiles, ana/vault, valid until") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	if strings.Contains(out, "ghs_doctor_token") || strings.Contains(out, key[:40]) {
		t.Fatalf("doctor printed a secret:\n%s", out)
	}
	t.Setenv("MISSION_GITHUB_INSTALLATION_ID", "")
	code, out = runDoctorCommand(t)
	if code != 1 || !strings.Contains(out, "FAIL  github      the GitHub App needs") {
		t.Fatalf("half-configured doctor = %d:\n%s", code, out)
	}
}

func TestDoctorSkipsGitHubWithoutTheApp(t *testing.T) {
	path, _ := doctorFileBus(t)
	doctorEnv(t, path)
	code, out := runDoctorCommand(t)
	if code != 0 || strings.Contains(out, "github") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
}
