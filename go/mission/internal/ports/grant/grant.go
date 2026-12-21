package grant

import (
	"context"
	"time"
)

type Request struct {
	Actor       string
	Channel     string
	Repos       []string
	Permissions map[string]string
	Until       time.Time
}

type Grant struct {
	Env     map[string]string
	Expires time.Time
	Covers  []string
	Fresh   bool
}

type Issuer interface {
	Issue(ctx context.Context, r Request) (Grant, error)
}
