package main

import (
	"flag"
	"net/http"
	"os"
	"os/signal"

	"mission.local/prototype/internal/adapters/github/githubfake"
)

func main() {
	repo := flag.String("repo", "acme/app", "")
	urlFile := flag.String("url-file", "", "")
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
	<-stop
	s.Stop()
}
