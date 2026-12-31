package engine

import "context"

type Authorizer interface {
	Can(ctx context.Context, p Principal, repo Repository, path string, a Action) bool
}
