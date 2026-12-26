package main

import (
	"flag"
	"os"
	"os/signal"

	"mission.local/prototype/internal/adapters/github/githubfake"
)

func main() {
	repo := flag.String("repo", "acme/app", "")
	urlFile := flag.String("url-file", "", "")
	flag.Parse()
	s := githubfake.Start(*repo)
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
