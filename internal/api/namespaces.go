package api

import (
	"context"
	"net/http"
	"slices"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

func toNamespace(n engine.Namespace) gen.Namespace {
	return gen.Namespace{
		Id: n.ID, Format: string(n.Format), Prefix: n.Prefix, OwnerGroup: n.OwnerGroup,
		Status: gen.NamespaceStatus(n.Status), RequestedBy: n.RequestedBy, ReviewedBy: strPtr(n.ReviewedBy),
		CreatedAt: n.CreatedAt.UTC(), UpdatedAt: n.UpdatedAt.UTC(),
	}
}

func (s *Server) auditNamespace(ctx context.Context, r *http.Request, actor, action string, n engine.Namespace) {
	s.auth.Audit(ctx, auth.AuditEntry{
		Actor: actor, RemoteAddr: remoteAddr(r), Action: action, Result: "success",
		Details: map[string]any{
			"namespace_id": n.ID, "format": string(n.Format), "prefix": n.Prefix,
			"owner_group": n.OwnerGroup, "status": string(n.Status),
		},
	})
}

func (s *Server) ListNamespaces(w http.ResponseWriter, r *http.Request, params gen.ListNamespacesParams) {
	if _, err := s.requireUser(r); err != nil {
		s.fail(w, r, err)
		return
	}
	filter := engine.NamespaceFilter{Format: engine.Format(deref(params.Format))}
	if params.Status != nil {
		if !params.Status.Valid() {
			s.fail(w, r, apperr.New(apperr.Invalid, "status must be pending or approved"))
			return
		}
		filter.Status = engine.NamespaceStatus(*params.Status)
	}
	list, err := s.eng.Namespaces().List(r.Context(), filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.NamespaceList{Items: make([]gen.Namespace, 0, len(list))}
	for _, n := range list {
		out.Items = append(out.Items, toNamespace(n))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) RequestNamespace(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.NamespaceInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	admin := auth.ActsAsAdmin(p)
	if !admin && !slices.Contains(p.Groups, in.OwnerGroup) {
		s.fail(w, r, apperr.New(apperr.Forbidden, "you can only request namespaces for a group you belong to"))
		return
	}
	n, err := s.eng.Namespaces().Request(r.Context(), engine.NamespaceRequest{
		Format: engine.Format(in.Format), Prefix: in.Prefix, OwnerGroup: in.OwnerGroup, Actor: p.Name(), Approve: admin,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditNamespace(r.Context(), r, p.Name(), "namespace_request", n)
	writeJSON(w, http.StatusCreated, toNamespace(n))
}

func (s *Server) ApproveNamespace(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := s.eng.Namespaces().Approve(r.Context(), id, p.Name())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditNamespace(r.Context(), r, p.Name(), "namespace_approve", n)
	writeJSON(w, http.StatusOK, toNamespace(n))
}

func (s *Server) RejectNamespace(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := s.eng.Namespaces().Reject(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditNamespace(r.Context(), r, p.Name(), "namespace_reject", n)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DeleteNamespace(w http.ResponseWriter, r *http.Request, id gen.ID) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := s.eng.Namespaces().Delete(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auditNamespace(r.Context(), r, p.Name(), "namespace_delete", n)
	w.WriteHeader(http.StatusNoContent)
}
