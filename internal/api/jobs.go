package api

import (
	"net/http"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
)

func toTiming(sc jobs.Schedule) *gen.JobTiming {
	out := &gen.JobTiming{Kind: string(sc.Kind())}
	switch sc.Kind() {
	case jobs.KindEvery:
		seconds := int64(sc.Every.Seconds())
		out.EverySeconds = &seconds
	case jobs.KindDaily, jobs.KindWeekly:
		at, zone := sc.Clock(), sc.Zone()
		out.At, out.TimeZone = &at, &zone
		if sc.Kind() == jobs.KindWeekly {
			day := int(sc.Weekday)
			out.Weekday = &day
		}
	}
	return out
}

func toJob(st jobs.Status) gen.Job {
	out := gen.Job{
		Name: st.Name, Schedule: st.Schedule, Running: st.Running, LastItems: st.LastItems, LastDurationMs: st.LastDurationMS,
		LastSummary: st.LastSummary, LastError: strPtr(st.LastError), LastReport: strPtr(st.LastReport),
		LastStartedAt: timePtr(st.LastStartedAt), LastFinishedAt: timePtr(st.LastFinishedAt), RequestedAt: timePtr(st.RequestedAt),
		NextRunAt: timePtr(st.NextRun), Timing: toTiming(st.Timing),
	}
	if out.LastSummary == nil {
		out.LastSummary = map[string]int64{}
	}
	if st.Running {
		out.Owner, out.LeaseUntil = strPtr(st.Owner), timePtr(st.LeaseUntil)
	}
	if st.LastResult != "" {
		r := gen.JobLastResult(st.LastResult)
		out.LastResult = &r
	}
	return out
}

func (s *Server) jobStatus(r *http.Request, name string) (gen.Job, error) {
	all, err := s.jobs.Runner().Status(r.Context())
	if err != nil {
		return gen.Job{}, err
	}
	for _, st := range all {
		if st.Name == name {
			return toJob(st), nil
		}
	}
	return gen.Job{}, apperr.New(apperr.NotFound, "job "+name+" not found")
}

func (s *Server) ListJobs(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	all, err := s.jobs.Runner().Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.JobList{Items: make([]gen.Job, 0, len(all))}
	for _, st := range all {
		out.Items = append(out.Items, toJob(st))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) RunJob(w http.ResponseWriter, r *http.Request, job string) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if job == jobs.JobReindex {
		s.fail(w, r, apperr.New(apperr.Invalid, "start a reindex with POST /reindex"))
		return
	}
	if err := s.jobs.Runner().Prepare(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.jobs.Runner().Request(r.Context(), job, nil); err != nil {
		s.fail(w, r, err)
		return
	}
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "job_run", Result: "success", Details: map[string]any{"job": job}})
	out, err := s.jobStatus(r, job)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *Server) ReindexRepositories(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.ReindexInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	req := jobs.ReindexRequest{Repositories: deref(in.Repositories), Format: model.Format(deref(in.Format)), Restore: in.RestoreMetadata == nil || *in.RestoreMetadata}
	if err := s.jobs.Runner().Prepare(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.jobs.RequestReindex(r.Context(), req); err != nil {
		s.fail(w, r, err)
		return
	}
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "reindex", Result: "success", Details: map[string]any{
		"repositories": req.Repositories, "format": req.Format, "restore_metadata": req.Restore,
	}})
	out, err := s.jobStatus(r, jobs.JobReindex)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *Server) GetOrphanReport(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	rep, err := s.jobs.LatestOrphanReport(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.OrphanReport{
		Key: rep.Key, GeneratedAt: rep.GeneratedAt.UTC(), Buckets: rep.Buckets, Scanned: rep.Scanned, Orphans: rep.Orphans,
		OrphanBytes: rep.OrphanBytes, Truncated: rep.Truncated, Items: make([]gen.OrphanObject, 0, len(rep.Items)),
	}
	if out.Buckets == nil {
		out.Buckets = []string{}
	}
	for _, o := range rep.Items {
		out.Items = append(out.Items, gen.OrphanObject{Bucket: o.Bucket, Key: o.Key, Size: o.Size, LastModified: o.LastModified.UTC(), Reason: o.Reason})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) DeleteOrphans(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.jobs.DeleteOrphans(r.Context(), p.Username)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.OrphanDeletion{Report: res.Report, Deleted: res.Deleted, Bytes: res.Bytes, Kept: res.Kept})
}
