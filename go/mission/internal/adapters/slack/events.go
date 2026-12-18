package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/slack-go/slack/slackevents"
)

// MaxSkew is how old a signed request may be before it is refused as a replay.
const MaxSkew = 5 * time.Minute

var ErrBadSignature = errors.New("slack: bad request signature")

// Verify checks Slack's v0 request signature over the raw body.
func Verify(secret string, h http.Header, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(h.Get("X-Slack-Request-Timestamp"), 10, 64)
	if err != nil || secret == "" {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > MaxSkew || d < -MaxSkew {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + strconv.FormatInt(ts, 10) + ":"))
	mac.Write(body)
	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(h.Get("X-Slack-Signature"))) {
		return ErrBadSignature
	}
	return nil
}

// Events serves the Events API request URL: it verifies each request,
// answers the URL check, and routes messages and reactions like Socket Mode.
type Events struct {
	Secret     string
	OnMessage  func(context.Context, Message) error
	OnReaction func(context.Context, Reaction) error
	Now        func() time.Time
}

func (e Events) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	if err := Verify(e.Secret, r.Header, body, now()); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	api, err := slackevents.ParseEvent(json.RawMessage(body), slackevents.OptionNoVerifyToken())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if api.Type == slackevents.URLVerification {
		var c slackevents.ChallengeResponse
		if err := json.Unmarshal(body, &c); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, c.Challenge)
		return
	}
	var failed error
	route(api, func(m Message) {
		if e.OnMessage != nil {
			failed = errors.Join(failed, e.OnMessage(r.Context(), m))
		}
	}, func(re Reaction) {
		if e.OnReaction != nil {
			failed = errors.Join(failed, e.OnReaction(r.Context(), re))
		}
	})
	if failed != nil {
		// A 5xx makes Slack retry; the bridge links Slack ts to bus ids, so a
		// retry of an applied event is a no-op.
		http.Error(w, failed.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
