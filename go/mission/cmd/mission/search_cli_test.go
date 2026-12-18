package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func searchHits(t *testing.T, argv ...string) ([]bus.SearchHit, string) {
	t.Helper()
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Next string          `json:"next"`
			Hits []bus.SearchHit `json:"hits"`
		} `json:"data"`
	}
	t.Setenv("USER", "ana")
	out := captureStdout(t, func() { execute(append([]string{"search"}, argv...)) })
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK {
		t.Fatalf("mission search %v: %v\n%s", argv, err, out)
	}
	return env.Data.Hits, env.Data.Next
}

func TestBusSearch(t *testing.T) {
	newBus(t)
	root := busOK(t, "ana", "post", "ops", "Deploying the café build tonight").Data.Message
	reply := busOK(t, "ana", "--as", "captain-demo", "reply", idStr(root.ID), "deploy log: https://ci.example/7").Data.Message
	file := filepath.Join(t.TempDir(), "shot.png")
	must(t, os.WriteFile(file, []byte("png"), 0o644))
	shot := busOK(t, "ana", "post", "ops/web", "deploy preview", "--attach", file).Data.Message
	busOK(t, "ana", "post", "general", "lunch?")

	hits, next := searchHits(t, "deplo")
	if len(hits) != 3 || hits[0].Message.ID != shot.ID || next != "mission read "+idStr(shot.ID) {
		t.Fatalf("search deplo = %+v, next %q", hits, next)
	}
	if hits, next := searchHits(t, "cafe"); len(hits) != 1 || !strings.Contains(hits[0].Snippet, "«café»") || next != "mission read "+idStr(root.ID) {
		t.Fatalf("search cafe = %+v, next %q", hits, next)
	}
	for _, tc := range []struct {
		argv []string
		want int64
	}{
		{[]string{"deploy", "--from", "captain-demo"}, reply.ID},
		{[]string{"deploy", "from:@captain-demo"}, reply.ID},
		{[]string{"deploy", "--has", "file"}, shot.ID},
		{[]string{"deploy", "--has:link"}, reply.ID},
		{[]string{"deploy", "--channel", "ops/web"}, shot.ID},
		{[]string{"deploy", "--after", "today", "--limit", "1"}, shot.ID},
	} {
		if hits, _ := searchHits(t, tc.argv...); len(hits) != 1 || hits[0].Message.ID != tc.want {
			t.Errorf("search %v = %+v", tc.argv, hits)
		}
	}
	if hits, next := searchHits(t, "nothing-like-this"); len(hits) != 0 || next != "mission channels" {
		t.Fatalf("no hits = %+v, next %q", hits, next)
	}
	for _, argv := range [][]string{{"search"}, {"search", "x", "--has", "pdf"}, {"search", "x", "--before", "soon"}, {"search", "x", "--limit", "0"}, {"search", "x", "--unread"}} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}
