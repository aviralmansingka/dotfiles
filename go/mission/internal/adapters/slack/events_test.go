package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var eventsNow = time.Unix(1_800_000_000, 0)

func signed(secret, body string, at time.Time) *http.Request {
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":" + body))
	r := httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(body))
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return r
}

const messageEvent = `{"type":"event_callback","event_id":"Ev1","event":{"type":"message","channel":"C1","user":"U1","text":"hi","ts":"1.0001"}}`

func TestEventsRefusesBadSignatures(t *testing.T) {
	var got []Message
	h := Events{Secret: "shh", Now: func() time.Time { return eventsNow },
		OnMessage: func(_ context.Context, m Message) error { got = append(got, m); return nil }}
	tampered := signed("shh", messageEvent, eventsNow)
	tampered.Body = http.NoBody
	unsigned := httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(messageEvent))
	for name, r := range map[string]*http.Request{
		"wrong secret": signed("other", messageEvent, eventsNow),
		"replayed":     signed("shh", messageEvent, eventsNow.Add(-MaxSkew-time.Second)),
		"future":       signed("shh", messageEvent, eventsNow.Add(MaxSkew+time.Second)),
		"tampered":     tampered,
		"unsigned":     unsigned,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, w.Code)
		}
	}
	if len(got) != 0 {
		t.Fatalf("refused requests delivered %v", got)
	}
}

func TestEventsDeliversSignedMessagesAndAnswersTheURLCheck(t *testing.T) {
	var got []Message
	var reactions []Reaction
	h := Events{Secret: "shh", Now: func() time.Time { return eventsNow.Add(MaxSkew - time.Second) },
		OnMessage:  func(_ context.Context, m Message) error { got = append(got, m); return nil },
		OnReaction: func(_ context.Context, r Reaction) error { reactions = append(reactions, r); return nil }}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, signed("shh", messageEvent, eventsNow))
	if w.Code != http.StatusOK || len(got) != 1 || got[0].Channel != "C1" || got[0].User != "U1" || got[0].Text != "hi" || got[0].TS != "1.0001" {
		t.Fatalf("status %d, messages %+v", w.Code, got)
	}
	reaction := `{"type":"event_callback","event":{"type":"reaction_removed","user":"U1","reaction":"eyes","item":{"type":"message","channel":"C1","ts":"1.0001"}}}`
	h.ServeHTTP(httptest.NewRecorder(), signed("shh", reaction, eventsNow))
	if len(reactions) != 1 || !reactions[0].Removed || reactions[0].Name != "eyes" {
		t.Fatalf("reactions %+v", reactions)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, signed("shh", `{"type":"url_verification","token":"x","challenge":"c-123"}`, eventsNow))
	if w.Code != http.StatusOK || w.Body.String() != "c-123" {
		t.Fatalf("url check: %d %q", w.Code, w.Body.String())
	}
}

func TestEventsAsksSlackToRetryAFailedDelivery(t *testing.T) {
	h := Events{Secret: "shh", Now: func() time.Time { return eventsNow },
		OnMessage: func(context.Context, Message) error { return context.DeadlineExceeded }}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, signed("shh", messageEvent, eventsNow))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", w.Code)
	}
}
