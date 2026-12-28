package main

import (
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"time"

	"mission.local/prototype/internal/adapters/github/githubfake"
)

func main() {
	repo := flag.String("repo", "acme/app", "")
	urlFile := flag.String("url-file", "", "")
	pullsFile := flag.String("pulls-file", "", "")
	refuse := flag.String("refuse", "", "")
	refuseValue := flag.String("refuse-value", "model:example-vendor-very-long-model-name-number-01-extra", "")
	flag.Parse()
	s := githubfake.Start(*repo)
	if *refuse != "" {
		s.RefuseNext(*refuse, 100, http.StatusUnprocessableEntity, map[string]any{
			"message": "Validation Failed",
			"errors":  []map[string]any{{"resource": "Label", "field": "name", "code": "invalid", "value": *refuseValue}},
		})
	}
	if *urlFile != "" {
		if err := os.WriteFile(*urlFile, []byte(s.URL), 0o600); err != nil {
			panic(err)
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	for seen := ""; *pullsFile != ""; time.Sleep(100 * time.Millisecond) {
		data, err := os.ReadFile(*pullsFile)
		if err != nil || string(data) == seen {
			continue
		}
		seen = string(data)
		var p githubfake.Pull
		if err := json.Unmarshal(data, &p); err != nil {
			continue
		}
		s.OpenPull(p.Number, p.Title)
		s.ChangePull(p.Number, func(pull *githubfake.Pull) { *pull = p })
	}
	<-stop
	s.Stop()
}
