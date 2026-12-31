package auth

import (
	"context"

	"example.com/packhouse/internal/engine"
)

type principalKey struct{}

type Identity struct {
	Principal engine.Principal
	User      *User
	SessionID string
}

func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, principalKey{}, id)
}

func IdentityFrom(ctx context.Context) Identity {
	id, ok := ctx.Value(principalKey{}).(Identity)
	if !ok {
		return Identity{Principal: engine.Anonymous()}
	}
	return id
}
