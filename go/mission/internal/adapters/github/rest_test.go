package github

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func failingRequest(t *testing.T, status int, body string, payload any) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	api := rest{ctx: t.Context(), base: srv.URL, key: "test-secret-token"}
	var out map[string]any
	return api.request("PATCH", "/issues/1137", payload, &out)
}

func TestARefusalShowsTheGitHubReason(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"message", 401, `{"message":"Bad credentials"}`, "github: PATCH /issues/1137: 401 Unauthorized: Bad credentials"},
		{"resource field code and value", 422,
			`{"message":"Validation Failed","errors":[{"resource":"Label","field":"name","code":"invalid","value":"model:example-vendor-very-long-model-name-number-01-extra"}]}`,
			`github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed: Label name invalid: "model:example-vendor-very-long-model-name-number-01-extra"`},
		{"entry message", 422,
			`{"message":"Validation Failed","errors":[{"message":"Label is invalid","resource":"Label","field":"name","code":"invalid"}]}`,
			"github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed: Label is invalid"},
		{"only a code", 422,
			`{"message":"Validation Failed","errors":[{"code":"invalid"}]}`,
			"github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed: invalid"},
		{"plain string", 422,
			`{"message":"Validation Failed","errors":["Label name is too long"]}`,
			"github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed: Label name is too long"},
		{"empty body", 422, "", "github: PATCH /issues/1137: 422 Unprocessable Entity"},
		{"not JSON", 422, "<html>bad gateway</html>", "github: PATCH /issues/1137: 422 Unprocessable Entity"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := failingRequest(t, c.status, c.body, map[string]any{"title": "Ship"})
			if err == nil || err.Error() != c.want {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
		})
	}
}

func TestALongRefusalIsOneShortLine(t *testing.T) {
	body := `{"message":"Validation Failed\nwith a break","errors":["` + strings.Repeat("very long detail ", 80) + `"]}`
	err := failingRequest(t, 422, body, nil)
	if err == nil {
		t.Fatal("a refused write reported no error")
	}
	got := err.Error()
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("error spans lines: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > 300 {
		t.Fatalf("error is %d characters, want at most 300: %q", n, got)
	}
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed with a break: very long detail") {
		t.Fatalf("error = %q", got)
	}
}

func TestARefusalReadsOnlyABoundedPartOfTheBody(t *testing.T) {
	body := strings.Repeat(" ", bodyLimit+10) + `{"message":"Too late"}`
	err := failingRequest(t, 422, body, nil)
	if err == nil || err.Error() != "github: PATCH /issues/1137: 422 Unprocessable Entity" {
		t.Fatalf("error = %v", err)
	}
}

func TestARefusalNeverShowsTheTokenOrRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"message":"bad header `+r.Header.Get("Authorization")+` token test-secret-token"}`)
	}))
	t.Cleanup(srv.Close)
	api := rest{ctx: t.Context(), base: srv.URL, key: "test-secret-token"}
	var out map[string]any
	err := api.request("PATCH", "/issues/1137", map[string]any{"title": "hidden-payload-value"}, &out)
	if err == nil {
		t.Fatal("a refused write reported no error")
	}
	got := err.Error()
	for _, secret := range []string{"test-secret-token", "hidden-payload-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("error leaks %q: %q", secret, got)
		}
	}
}
