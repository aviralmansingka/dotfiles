package doctor

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

type Grant struct {
	Name    string
	Issuer  grant.Issuer
	Request grant.Request
	Err     error
}

func Grants(ctx context.Context, w io.Writer, grants []Grant) []Check {
	d := &probe{w: w}
	for _, g := range grants {
		if g.Err != nil {
			d.report(g.Name, g.Err, "")
			continue
		}
		got, err := g.Issuer.Issue(ctx, g.Request)
		if err == nil && got.Expires.Before(g.Request.Until) {
			err = fmt.Errorf("the token expires at %s, before a turn started now would end", got.Expires.UTC().Format(time.RFC3339))
		}
		how := "minted"
		if !got.Fresh {
			how = "reused"
		}
		d.report(g.Name, err, "%s a token for %s, valid until %s", how, strings.Join(got.Covers, ", "), got.Expires.UTC().Format(time.RFC3339))
	}
	return d.checks
}
