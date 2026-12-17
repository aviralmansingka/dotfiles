package unfurl

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const FixturesEnv = "MISSION_UNFURL_FIXTURES"

type Fixtures struct {
	Dir    string
	Routes map[string]string
	mu     sync.Mutex
	Got    []*http.Request
}

func (f *Fixtures) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.Got = append(f.Got, req)
	if f.Routes == nil {
		f.Routes = map[string]string{}
		if data, err := os.ReadFile(filepath.Join(f.Dir, "routes.json")); err == nil {
			_ = json.Unmarshal(data, &f.Routes)
		}
	}
	name, ok := f.Routes[req.Method+" "+req.URL.String()]
	f.mu.Unlock()
	if !ok {
		return reply(404, "404 Not Found", "", ""), nil
	}
	data, err := os.ReadFile(filepath.Join(f.Dir, name))
	if err != nil {
		return nil, err
	}
	ctype := "application/octet-stream"
	switch filepath.Ext(name) {
	case ".html":
		ctype = "text/html; charset=utf-8"
	case ".json":
		ctype = "application/json"
	case ".png":
		ctype = "image/png"
	}
	return reply(200, "200 OK", ctype, string(data)), nil
}

func reply(code int, status, ctype, body string) *http.Response {
	h := http.Header{}
	if ctype != "" {
		h.Set("Content-Type", ctype)
	}
	return &http.Response{StatusCode: code, Status: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}
