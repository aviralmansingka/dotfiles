package doctor

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

type stubIssuer struct {
	g   grant.Grant
	err error
}

func (s stubIssuer) Issue(context.Context, grant.Request) (grant.Grant, error) { return s.g, s.err }

func TestGrantsReportCoverageAndNeverTheToken(t *testing.T) {
	until := time.Now().Add(15 * time.Minute)
	expires := time.Now().Add(time.Hour)
	var out bytes.Buffer
	checks := Grants(context.Background(), &out, []Grant{
		{Name: "github", Issuer: stubIssuer{g: grant.Grant{Env: map[string]string{"GH_TOKEN": "ghs_secret"}, Expires: expires, Covers: []string{"ana/dotfiles", "ana/vault"}, Fresh: true}}, Request: grant.Request{Until: until}},
		{Name: "linear", Issuer: stubIssuer{g: grant.Grant{Env: map[string]string{"LINEAR_API_KEY": "lin_secret"}, Expires: time.Now().Add(time.Minute), Covers: []string{"Acme"}}}, Request: grant.Request{Until: until}},
		{Name: "linear", Issuer: stubIssuer{err: errors.New("linear oauth: HTTP 400 invalid_grant")}, Request: grant.Request{Until: until}},
		{Name: "github", Err: errors.New("dispatch config names no github repos")},
	})
	if len(checks) != 4 || !checks[0].OK || checks[1].OK || checks[2].OK || checks[3].OK {
		t.Fatalf("checks %+v", checks)
	}
	text := out.String()
	for _, want := range []string{"ok    github      minted a token for ana/dotfiles, ana/vault, valid until " + expires.UTC().Format(time.RFC3339),
		"FAIL  linear      the token expires at", "FAIL  linear      linear oauth: HTTP 400 invalid_grant", "FAIL  github      dispatch config names no github repos"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret") {
		t.Fatalf("printed a token:\n%s", text)
	}
}
