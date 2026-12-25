package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/doctor"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

const doctorHelp = `Check a bus end to end:
  mission doctor [--agent NAME [--wait 120s]] [--json]
      Checks the bus MISSION_BUS names (file, postgres:// or https://): it
      answers, the token is accepted, who you act as, a post read back, a
      long-poll woken by a post, and an attachment round trip with its hash
      checked. --agent posts an @mention of NAME and waits for its reply in
      the thread, which proves dispatch and an agent turn. Probes go to the
      private channel mission-doctor and are deleted afterwards. With the
      GitHub App in the environment it mints a token for the dispatch
      config's default repos and lists them; with the Linear OAuth app, it
      gets a Linear token, refreshing it in the database MISSION_LINEAR_STATE
      or the bus names, never printing it. For each GitHub repo and
      Linear team, it fails when writes are waiting to reach it. Prints one
      line per check and exits 1 on any failure.
`

func cmdDoctor(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		fmt.Print(doctorHelp)
		return 0
	}
	for k := range a.Flags {
		if k != "agent" && k != "wait" && k != "as" && k != "json" {
			return emit(nil, mission.Problem("usage", "doctor does not take --%s", k))
		}
	}
	if len(a.Pos) != 1 {
		return emit(nil, mission.Problem("usage", "doctor takes no arguments"))
	}
	wait := 120 * time.Second
	if a.Has("wait") {
		d, err := positiveDuration(a, "wait")
		if err != nil {
			return emit(nil, err)
		}
		wait = d
	}
	if a.Has("wait") && !a.Has("agent") {
		return emit(nil, mission.Problem("usage", "--wait goes with --agent NAME"))
	}
	actor, err := ledger.Actor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var w io.Writer = os.Stdout
	if a.Has("json") {
		w = io.Discard
	}
	checks := doctor.Run(ctx, w, locateDoctorBus, actor, a.Get("agent"), wait)
	cfg, cfgErr := dispatchapp.LoadConfig("", dispatchHarnessNamed)
	grants, closeGrants := grantChecks(ctx, cfg, cfgErr)
	checks = append(checks, doctor.Grants(ctx, w, grants)...)
	closeGrants()
	if b, err := openBus(ctx); err == nil {
		checks = append(checks, doctor.Trackers(ctx, w, b, b, time.Now())...)
		b.Close()
	}
	failed := 0
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	if a.Has("json") {
		var e error
		if failed > 0 {
			e = mission.Problem("doctor_failed", "%d of %d checks failed", failed, len(checks))
		}
		emitTo(os.Stdout, busResponse{"checks": checks}, e, false)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func locateDoctorBus() (doctor.Target, error) {
	loc, err := busLocation()
	if err != nil {
		return doctor.Target{}, err
	}
	t := doctor.Target{Where: doctorWhere(loc), Open: func(ctx context.Context) (doctor.Bus, error) { return openBus(ctx) }}
	if httpbus.IsURL(loc) {
		t.Dial = func() (doctor.Remote, error) {
			c, err := httpbus.Dial(loc, nil)
			if err != nil {
				return nil, err
			}
			cache := scratchDir("mission-doctor-cache")
			c.Cache = blobstore.Dir(cache)
			return doctorRemote{c, cache}, nil
		}
	}
	return t, nil
}

func doctorWhere(loc string) string {
	switch {
	case httpbus.IsURL(loc):
		return loc
	case pgbus.IsURL(loc):
		u, err := url.Parse(loc)
		if err != nil {
			return "postgres bus"
		}
		return "postgres://" + u.Host + u.Path
	}
	return "file bus " + loc
}

type doctorRemote struct {
	*httpbus.Client
	cache string
}

func (r doctorRemote) Whoami(ctx context.Context) (string, error) {
	p, err := r.Client.Whoami(ctx)
	if errors.Is(err, httpbus.ErrUnauthorized) {
		err = fmt.Errorf("the server refused the token: check MISSION_BUS_TOKEN or %s", httpbus.RemoteEnvPath())
	}
	return p, err
}

func (r doctorRemote) Allowed(principal, actor string) bool { return httpbus.Allowed(principal, actor) }

func (r doctorRemote) Close() error {
	os.RemoveAll(r.cache)
	return r.Client.Close()
}

func scratchDir(name string) string {
	dir, err := os.MkdirTemp("", name+"-*")
	if err != nil {
		return os.TempDir()
	}
	return dir
}
