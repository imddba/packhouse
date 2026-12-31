package model

type Action string

const (
	ActionRead   Action = "read"
	ActionWrite  Action = "write"
	ActionDelete Action = "delete"
	ActionAdmin  Action = "admin"
)

type Principal struct {
	UserID      int64
	Username    string
	Groups      []string
	Admin       bool
	Anonymous   bool
	ViaToken    bool
	TokenScopes []Action
	TokenRepos  []string
}

func Anonymous() Principal {
	return Principal{Anonymous: true}
}

func (p Principal) Name() string {
	if p.Anonymous {
		return "anonymous"
	}
	return p.Username
}
