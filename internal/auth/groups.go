package auth

import (
	"context"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

const MaxGroupMembers = 1000

type GroupSummary struct {
	Name    string
	Members int64
	Admin   bool
}

func (s *Service) GroupSummaries(ctx context.Context) ([]GroupSummary, error) {
	names, err := s.ListGroupNames(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.store.CountGroupMembers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GroupSummary, 0, len(names))
	for _, n := range names {
		out = append(out, GroupSummary{Name: n, Members: counts[n], Admin: n == s.cfg.AdminGroup})
	}
	return out, nil
}

func (s *Service) GroupMembers(ctx context.Context, group string) ([]User, bool, error) {
	members, err := s.store.ListGroupMembers(ctx, group, MaxGroupMembers+1)
	if err != nil {
		return nil, false, err
	}
	if len(members) > MaxGroupMembers {
		return members[:MaxGroupMembers], true, nil
	}
	return members, false, nil
}

func (s *Service) IsAdminGroup(group string) bool {
	return group == s.cfg.AdminGroup
}

func (s *Service) SetGroupMember(ctx context.Context, actor model.Principal, group string, userID int64, member bool) error {
	groups, err := normalizeGroups([]string{group})
	if err != nil {
		return err
	}
	if len(groups) != 1 {
		return apperr.New(apperr.Invalid, "group name is required")
	}
	group = groups[0]
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if u.Source == SourceOIDC {
		return apperr.New(apperr.Invalid, "groups of single sign-on users come from the identity provider")
	}
	if !member && userID == actor.UserID && group == s.cfg.AdminGroup {
		return apperr.New(apperr.Invalid, "you cannot remove your own administrator role")
	}
	action := "group_member_add"
	if member {
		err = s.store.AddUserGroup(ctx, userID, group)
	} else {
		action = "group_member_remove"
		err = s.store.RemoveUserGroup(ctx, userID, group)
	}
	if err != nil {
		return err
	}
	s.forgetTokens()
	s.Audit(ctx, AuditEntry{Actor: actor.Username, Action: action, Result: "success", Details: map[string]any{"username": u.Username, "group": group}})
	return nil
}
