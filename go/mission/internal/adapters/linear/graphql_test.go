package linear

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func failingQuery(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	a := api{ctx: t.Context(), endpoint: srv.URL, key: "lin_api_secret_token"}
	var data map[string]any
	return a.query("query {}", nil, &data)
}

func TestALinearRefusalShowsTheFirstGraphQLError(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"GraphQL error", `{"errors":[{"message":"Label name is too long"}]}`, "linear: HTTP 400: Label name is too long"},
		{"user presentable message", `{"errors":[{"message":"raw","extensions":{"userPresentableMessage":"The label name is too long"}}]}`,
			"linear: HTTP 400: The label name is too long"},
		{"first of several", `{"errors":[{"message":"first"},{"message":"second"}]}`, "linear: HTTP 400: first"},
		{"no GraphQL error", `{"data":null}`, "linear: HTTP 400"},
		{"empty body", ``, "linear: HTTP 400"},
		{"not JSON", `<html>bad gateway</html>`, "linear: HTTP 400"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := failingQuery(t, http.StatusBadRequest, c.body)
			if err == nil || err.Error() != c.want {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
		})
	}
}

func TestALinearRefusalStaysOneShortLine(t *testing.T) {
	body := `{"errors":[{"message":"` + strings.Repeat("very long detail ", 80) + `"}]}`
	err := failingQuery(t, http.StatusBadRequest, body)
	if err == nil {
		t.Fatal("a refused request reported no error")
	}
	got := err.Error()
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("error spans lines: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > 300 {
		t.Fatalf("error is %d characters, want at most 300", n)
	}
	if !strings.HasPrefix(got, "linear: HTTP 400: very long detail") || !strings.HasSuffix(got, "…") {
		t.Fatalf("error = %q", got)
	}
}

func TestALinearRefusalNeverShowsTheToken(t *testing.T) {
	err := failingQuery(t, http.StatusUnauthorized, `{"errors":[{"message":"bad token lin_api_secret_token"}]}`)
	if err == nil || strings.Contains(err.Error(), "lin_api_secret_token") {
		t.Fatalf("error = %v", err)
	}
	err = failingQuery(t, http.StatusOK, `{"errors":[{"message":"bad token lin_api_secret_token"}]}`)
	if err == nil || strings.Contains(err.Error(), "lin_api_secret_token") {
		t.Fatalf("error = %v", err)
	}
}
