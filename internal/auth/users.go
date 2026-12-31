package auth

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
	groupPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
)

type CreateUserRequest struct {
	Username           string
	DisplayName        string
	Email              string
	Password           string
	Groups             []string
	MustChangePassword bool
}

func normalizeGroups(groups []string) ([]string, error) {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if len(g) > 128 || !groupPattern.MatchString(g) {
			return nil, apperr.New(apperr.Invalid, "invalid group name: "+g)
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *Service) CreateUser(ctx context.Context, actor string, req CreateUserRequest) (User, error) {
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) == 0 || len(req.Username) > maxUsernameLength || !usernamePattern.MatchString(req.Username) {
		return User{}, apperr.New(apperr.Invalid, "username may contain letters, digits, dot, underscore, at sign and hyphen")
	}
	if err := s.ValidatePassword(req.Password); err != nil {
		return User{}, err
	}
	groups, err := normalizeGroups(req.Groups)
	if err != nil {
		return User{}, err
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		return User{}, apperr.Wrap(apperr.Internal, "hash password", err)
	}
	now := s.clock.Now()
	u, err := s.store.CreateUser(ctx, User{
		Username: req.Username, Source: SourceLocal, DisplayName: req.DisplayName, Email: req.Email,
		PasswordHash: hash, MustChangePassword: req.MustChangePassword, Status: StatusActive,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		if apperr.Is(err, apperr.Conflict) {
			s.Audit(ctx, AuditEntry{Actor: actor, Action: "user_create", Result: "failure", Details: map[string]any{"username": req.Username, "reason": "duplicate"}})
			return User{}, apperr.New(apperr.Conflict, "username already exists")
		}
		return User{}, err
	}
	if err := s.store.SetUserGroups(ctx, u.ID, groups); err != nil {
		return User{}, err
	}
	u.Groups = groups
	s.Audit(ctx, AuditEntry{Actor: actor, Action: "user_create", Result: "success", Details: map[string]any{"username": u.Username}})
	return u, nil
}

type UpdateUserRequest struct {
	DisplayName *string
	Email       *string
	Disabled    *bool
	Groups      *[]string
}

func (s *Service) UpdateUser(ctx context.Context, actor string, id int64, req UpdateUserRequest) (User, error) {
	u, err := s.store.GetUser(ctx, id)
	if err != nil {
		return User{}, err
	}
	if req.Groups != nil && u.Source == SourceOIDC {
		return User{}, apperr.New(apperr.Invalid, "groups of single sign-on users come from the identity provider")
	}
	if req.DisplayName != nil {
		u.DisplayName = *req.DisplayName
	}
	if req.Email != nil {
		u.Email = *req.Email
	}
	disabling := false
	if req.Disabled != nil {
		if *req.Disabled {
			disabling = u.Status == StatusActive
			u.Status = StatusDisabled
		} else {
			u.Status = StatusActive
		}
	}
	u.UpdatedAt = s.clock.Now()
	if err := s.store.UpdateUser(ctx, u); err != nil {
		return User{}, err
	}
	if req.Groups != nil {
		groups, err := normalizeGroups(*req.Groups)
		if err != nil {
			return User{}, err
		}
		if err := s.store.SetUserGroups(ctx, u.ID, groups); err != nil {
			return User{}, err
		}
		u.Groups = groups
	}
	if disabling {
		if err := s.store.DeleteUserSessions(ctx, u.ID, nil); err != nil {
			return User{}, err
		}
	}
	s.forgetTokens()
	action := "user_update"
	if disabling {
		action = "user_disable"
	}
	s.Audit(ctx, AuditEntry{Actor: actor, Action: action, Result: "success", Details: map[string]any{"username": u.Username}})
	return u, nil
}

func (s *Service) ResetPassword(ctx context.Context, actor string, id int64, password string) error {
	u, err := s.store.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if u.Source != SourceLocal {
		return apperr.New(apperr.Invalid, "only local accounts have passwords")
	}
	if err := s.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return apperr.Wrap(apperr.Internal, "hash password", err)
	}
	u.PasswordHash = hash
	u.MustChangePassword = true
	u.FailedLogins = 0
	u.LockedUntil = nil
	u.UpdatedAt = s.clock.Now()
	if err := s.store.UpdateUser(ctx, u); err != nil {
		return err
	}
	if err := s.store.DeleteUserSessions(ctx, u.ID, nil); err != nil {
		return err
	}
	s.Audit(ctx, AuditEntry{Actor: actor, Action: "password_reset", Result: "success", Details: map[string]any{"username": u.Username}})
	return nil
}

func (s *Service) ListUsers(ctx context.Context, query, cursor string, limit int) (engine.Page[User], error) {
	return s.store.ListUsers(ctx, query, cursor, limit)
}

func (s *Service) GetUser(ctx context.Context, id int64) (User, error) {
	return s.store.GetUser(ctx, id)
}

func (s *Service) ListGroupNames(ctx context.Context) ([]string, error) {
	names, err := s.store.ListGroupNames(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(names, s.cfg.AdminGroup) {
		names = append(names, s.cfg.AdminGroup)
		slices.Sort(names)
	}
	return names, nil
}

func (s *Service) EnsureAdmin(ctx context.Context, username, password string) (bool, error) {
	if _, err := s.store.GetUserByName(ctx, username); err == nil {
		return false, nil
	} else if !apperr.Is(err, apperr.NotFound) {
		return false, err
	}
	_, err := s.CreateUser(ctx, "bootstrap", CreateUserRequest{
		Username: username, Password: password, Groups: []string{s.cfg.AdminGroup}, MustChangePassword: true,
	})
	return err == nil, err
}
