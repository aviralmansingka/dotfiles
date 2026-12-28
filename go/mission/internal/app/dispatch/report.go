package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"mission.local/prototype/internal/app/dispatch/brief"
	"mission.local/prototype/internal/ports/bus"
)

type reporting struct{ *Dispatcher }

func (d reporting) run(ctx context.Context, j bus.DispatchJob, ac Actor, started time.Time, end func(state, reason string)) {
	reports, ok := d.store.(bus.Reporter)
	if !ok {
		end("failed", "this bus cannot file reports")
		return
	}
	r, err := reports.OpenReport(ctx, j.Actor, j.Report)
	if err != nil {
		d.again(ctx, j, err, func(reason string) { end("failed", reason) })
		return
	}
	file := func(text string) (posted bus.PostResult, err error) {
		err = d.insist(j, "report", func(ctx context.Context) (err error) {
			posted, err = reports.FileReport(ctx, j.Actor, r.ID, text)
			return err
		})
		return posted, err
	}
	plain := func(reason string) {
		if _, err := file(""); err != nil {
			reason = oneLine(err.Error())
		}
		end("failed", reason)
	}
	switch r.State {
	case bus.ReportFiled:
		end("done", fmt.Sprintf("reported as #%d", r.Posted))
		return
	case bus.ReportHanded:
		plain("the commander's tab filed no report within " + d.cfg.Timeout.String())
		return
	}
	if d.Cody != nil && ac.Harness == "pi" {
		err := (handoff{d.Dispatcher, j}).brief(ctx, r)
		if err == nil {
			err = d.insist(j, "hand over", func(ctx context.Context) error {
				return reports.HandReport(ctx, j.Actor, r.ID, time.Now().Add(d.cfg.Timeout))
			})
		}
		if err != nil {
			d.again(ctx, j, err, plain)
			return
		}
		d.logf("job %d %s #%d: report %d handed to the commander's Rex tab in %s", j.ID, j.Actor, j.Message, r.ID, time.Since(started).Round(time.Millisecond))
		return
	}
	chat := bus.CommanderChat(r.Project)
	sess, err := d.store.DispatchSession(ctx, j.Actor, bus.ConversationID(chat))
	if err != nil || sess.Harness != ac.Harness {
		sess = bus.DispatchSession{Actor: j.Actor, Thread: bus.ConversationID(chat), Harness: ac.Harness}
	}
	ask := brief.Report(r) + "\nPrint only the report: mission dispatch posts your output as you.\n"
	known := (handoff{d.Dispatcher, j}).recall(ctx, chat, ac.Cwd)
	if known.Text != "" {
		ask = known.Text + "\n\n" + ask
	}
	if persona := d.cfg.personas[ac.PromptFile]; sess.Session == "" && persona != "" {
		ask = persona + "\n\n" + ask
	}
	rctx, stop := d.beating(ctx, j, chat)
	text, session, err := d.exec(rctx, ac, j, "m/"+r.Events[0].Mission, known.Project, sess, ask)
	stop()
	if err == nil {
		err = ctx.Err()
	}
	var posted bus.PostResult
	if err == nil {
		posted, err = file(text)
	}
	if err != nil {
		d.again(ctx, j, err, plain)
		return
	}
	if session != "" {
		sess.Session = session
		d.insist(j, "session", func(ctx context.Context) error { return d.store.SetDispatchSession(ctx, sess) })
	}
	end("done", fmt.Sprintf("reported as #%d with %s in %s", posted.Message.ID, ac.Harness, time.Since(started).Round(time.Millisecond)))
}

func (d handoff) brief(ctx context.Context, r bus.Report) error {
	if len(r.Events) == 0 {
		return errors.New("the report has no events")
	}
	lead, chat := r.Events[0], bus.CommanderChat(r.Project)
	rctx, stop := d.beating(ctx, d.job, chat)
	defer stop()
	tab, err := d.Cody.Hail("m/"+lead.Mission, "")
	if err != nil {
		return err
	}
	id := strconv.FormatInt(r.ID, 10)
	return d.deliver(rctx, tab, Letter{Report: r.ID, Memory: d.recall(ctx, chat, "").Text,
		Message: bus.Message{ID: lead.Message, Channel: chat, Author: lead.Sender, CreatedAt: lead.Post.CreatedAt,
			Text: "Report " + id + " is due.", Labels: map[string]string{"kind": "event", bus.LabelReport: id}},
		Context: brief.Report(r) + "\nSend it once, and nowhere else, with: mission --as " + bus.CommanderProfile + " report " + id + " --text TEXT\n"})
}
