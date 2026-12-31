package auth

import (
	"context"
	"slices"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

const DirectorySyncInterval = time.Hour

type DirectoryUser struct {
	Active bool
	Groups []string
}

type Directory interface {
	Enabled() bool
	LookupUser(ctx context.Context, username string) (DirectoryUser, error)
}

type NoDirectory struct{}

func (NoDirectory) Enabled() bool { return false }

func (NoDirectory) LookupUser(context.Context, string) (DirectoryUser, error) {
	return DirectoryUser{}, apperr.New(apperr.Unavailable, "no user directory is configured")
}

type DirectorySyncResult struct {
	Checked  int
	Updated  int
	Disabled int
	Failed   int
}

func (s *Service) SyncDirectory(ctx context.Context) (DirectorySyncResult, error) {
	var res DirectorySyncResult
	if !s.cfg.Directory.Enabled() {
		return res, nil
	}
	defer s.forgetTokens()
	cursor := ""
	for {
		page, err := s.store.ListUsers(ctx, "", cursor, 200)
		if err != nil {
			return res, err
		}
		for _, u := range page.Items {
			if u.Source != SourceOIDC || u.Status != StatusActive {
				continue
			}
			res.Checked++
			s.syncDirectoryUser(ctx, u, &res)
		}
		if page.NextCursor == "" {
			return res, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Service) syncDirectoryUser(ctx context.Context, u User, res *DirectorySyncResult) {
	entry, err := s.cfg.Directory.LookupUser(ctx, u.Username)
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		res.Failed++
		s.log.WarnContext(ctx, "user directory lookup failed", obs.FieldUser, u.Username, obs.FieldError, err)
		return
	}
	if err != nil || !entry.Active {
		u.Status = StatusDisabled
		u.UpdatedAt = s.clock.Now()
		if err := s.store.UpdateUser(ctx, u); err != nil {
			res.Failed++
			s.log.WarnContext(ctx, "disable user from directory failed", obs.FieldUser, u.Username, obs.FieldError, err)
			return
		}
		if err := s.store.DeleteUserSessions(ctx, u.ID, nil); err != nil {
			s.log.WarnContext(ctx, "delete sessions of disabled user failed", obs.FieldUser, u.Username, obs.FieldError, err)
		}
		res.Disabled++
		s.Audit(ctx, AuditEntry{Actor: "directory", Action: "user_disable", Result: resultSuccess, Details: map[string]any{"username": u.Username}})
		return
	}
	groups := s.ssoGroups(ctx, u.Username, entry.Groups)
	if slices.Equal(groups, u.Groups) {
		return
	}
	if err := s.store.SetUserGroups(ctx, u.ID, groups); err != nil {
		res.Failed++
		s.log.WarnContext(ctx, "update groups from directory failed", obs.FieldUser, u.Username, obs.FieldError, err)
		return
	}
	res.Updated++
	s.Audit(ctx, AuditEntry{Actor: "directory", Action: "user_groups_sync", Result: resultSuccess, Details: map[string]any{"username": u.Username, "groups": groups}})
}

func (s *Service) RunDirectorySync(ctx context.Context, interval time.Duration) {
	if !s.cfg.Directory.Enabled() {
		return
	}
	for {
		res, err := s.SyncDirectory(ctx)
		if err != nil {
			s.log.WarnContext(ctx, "user directory sync failed", obs.FieldError, err)
		} else {
			s.log.InfoContext(ctx, "user directory sync finished", obs.FieldCount, res.Checked, obs.FieldUpdated, res.Updated, obs.FieldDisabled, res.Disabled, obs.FieldFailed, res.Failed)
		}
		if s.clock.Sleep(ctx, interval) != nil {
			return
		}
	}
}
