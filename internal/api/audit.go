package api

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	auditPageMax    = 200
	auditExportMax  = 100000
	auditExportPage = 500
)

func auditQuery(actor, action, repository, result *string, since, until *time.Time) model.AuditQuery {
	q := model.AuditQuery{
		Actor: strings.TrimSpace(deref(actor)), Action: strings.TrimSpace(deref(action)),
		Repository: strings.TrimSpace(deref(repository)), Result: strings.TrimSpace(deref(result)),
	}
	if since != nil {
		q.Since = since.UTC()
	}
	if until != nil {
		q.Until = until.UTC()
	}
	return q
}

func (s *Server) ListAudit(w http.ResponseWriter, r *http.Request, params gen.ListAuditParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	q := auditQuery(params.Actor, params.Action, params.Repository, params.Result, params.Since, params.Until)
	q.Cursor, q.Limit = deref(params.Cursor), min(deref(params.Limit), auditPageMax)
	page, err := s.audit.ListAudit(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.AuditPage{Items: make([]gen.AuditEntry, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, e := range page.Items {
		entry := gen.AuditEntry{
			OccurredAt: e.OccurredAt.UTC(), Actor: e.Actor, Action: e.Action, Result: e.Result,
			RemoteAddr: strPtr(e.RemoteAddr), Repository: strPtr(e.Repository), Path: strPtr(e.Path),
		}
		if len(e.Details) > 0 {
			d := e.Details
			entry.Details = &d
		}
		out.Items = append(out.Items, entry)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ExportAudit(w http.ResponseWriter, r *http.Request, params gen.ExportAuditParams) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := auditQuery(params.Actor, params.Action, params.Repository, params.Result, params.Since, params.Until)
	q.Limit = auditExportPage
	first, err := s.audit.ListAudit(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="packhouse-audit-`+s.clock.Now().UTC().Format("20060102-150405")+`.csv"`)
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"occurred_at", "actor", "remote_addr", "action", "repository", "path", "result", "request_id", "details"})
	written := 0
	page := first
	for {
		for _, e := range page.Items {
			if written == auditExportMax {
				break
			}
			_ = cw.Write(auditCSVRow(e))
			written++
		}
		cw.Flush()
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if page.NextCursor == "" || written == auditExportMax || cw.Error() != nil || r.Context().Err() != nil {
			break
		}
		q.Cursor = page.NextCursor
		if page, err = s.audit.ListAudit(r.Context(), q); err != nil {
			s.log.WarnContext(r.Context(), "audit export stopped", obs.FieldError, err, obs.FieldCount, written)
			break
		}
	}
	s.log.InfoContext(r.Context(), "audit log exported", obs.FieldUser, p.Username, obs.FieldCount, written)
}

func failureDetails(err error) map[string]any {
	return map[string]any{"code": string(apperr.CodeOf(err)), "reason": apperr.MessageOf(err)}
}

func auditCSVRow(e model.AuditEntry) []string {
	details := ""
	requestID := ""
	if len(e.Details) > 0 {
		if id, ok := e.Details["request_id"].(string); ok {
			requestID = id
		}
		if b, err := json.Marshal(e.Details); err == nil {
			details = string(b)
		}
	}
	return []string{e.OccurredAt.UTC().Format(time.RFC3339Nano), csvSafe(e.Actor), e.RemoteAddr, csvSafe(e.Action), csvSafe(e.Repository), csvSafe(e.Path), csvSafe(e.Result), requestID, csvSafe(details)}
}

func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
