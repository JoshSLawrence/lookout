package httpapi

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// auditExportTooLarge answers a download whose filters keep too many
// entries.
var auditExportTooLarge = apiError{
	status: http.StatusBadRequest, code: "audit_export_too_large",
	message: fmt.Sprintf("These filters keep more than %s audit entries, the most one download holds. "+
		"Narrow the date range, or add filters, and download again.", formatCount(audit.MaxExportEntries)),
}

// ExportOrganizationAudit implements GET /api/v1/orgs/{orgSlug}/audit/export.
// The download streams from the database as it's written: see auditExport.
func (s *Server) ExportOrganizationAudit(ctx context.Context, req api.ExportOrganizationAuditRequestObject) (api.ExportOrganizationAuditResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	// Before the export cap, so someone who may not download learns that,
	// not that downloads are busy. Package tenancy checks again.
	if !m.IsAdmin() {
		return failure(tenancy.ErrForbidden, orgNotFoundMessage)
	}
	p := req.Params
	if !p.Format.Valid() {
		return badRequest("format must be csv or json."), nil
	}
	f := auditFilter(auditParams{From: p.From, To: p.To, Actor: p.Actor, Group: p.Group, Action: p.Action,
		Team: p.TeamId, AppRegistration: p.AppRegistrationId, EntraTenant: p.EntraTenantId})
	return auditExport{ctx: ctx, s: s, m: m, filter: f, format: p.Format}, nil
}

// auditExport is a download of the audit log, which reads and writes the
// entries one at a time when the response is written, rather than holding
// them all in memory. Until the first byte goes out, a failure is an error
// response like any other.
type auditExport struct {
	// ctx is the request's.
	ctx    context.Context
	s      *Server
	m      tenancy.Membership
	filter audit.Filter
	format api.ExportOrganizationAuditParamsFormat
}

func (e auditExport) VisitExportOrganizationAuditResponse(w http.ResponseWriter) error {
	limiter := e.s.AuditExports
	if limiter == nil {
		limiter = defaultAuditExports
	}
	release, ok := limiter.tryAcquire()
	if !ok {
		return auditExportBusy.visit(w)
	}
	defer release()

	var out auditEntryWriter
	err := e.s.Tenancy.ExportOrganizationAudit(e.ctx, e.m, e.filter, string(e.format), func(int) error {
		ext, contentType := "csv", "text/csv; charset=utf-8"
		if e.format == api.Json {
			ext, contentType = "json", "application/json"
		}
		name := fmt.Sprintf("lookout-audit-%s-%s.%s", e.m.Slug, time.Now().UTC().Format("20060102T150405Z"), ext)
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.WriteHeader(http.StatusOK)
		out = newAuditEntryWriter(w, e.format)
		return out.begin()
	}, func(r audit.Row) error {
		return out.write(r)
	})
	if out == nil {
		switch {
		case err == nil:
			return errors.New("export the audit log: nothing was written")
		case errors.Is(err, audit.ErrExportTooLarge):
			return auditExportTooLarge.visit(w)
		case errors.Is(err, audit.ErrInvalidFilter):
			return badRequest(err.Error() + ".").visit(w)
		}
		res, err := failure(err, orgNotFoundMessage)
		if err != nil {
			return err
		}
		return res.visit(w)
	}
	if err == nil {
		err = out.end()
	}
	if err != nil {
		// The status has gone out, so there's no error response to send.
		// Cut the connection instead, so the client sees a broken
		// download rather than a file that looks complete.
		e.s.Log.ErrorContext(e.ctx, "audit log download failed partway", "org", e.m.OrgID, "error", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (e apiError) VisitExportOrganizationAuditResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

// auditEntryWriter writes audit entries to a download in one format.
type auditEntryWriter interface {
	begin() error
	write(audit.Row) error
	// end finishes the file and flushes it.
	end() error
}

func newAuditEntryWriter(w io.Writer, format api.ExportOrganizationAuditParamsFormat) auditEntryWriter {
	buf := bufio.NewWriterSize(w, 32<<10)
	if format == api.Json {
		return &auditJSONWriter{w: buf}
	}
	return &auditCSVWriter{buf: buf, w: csv.NewWriter(buf)}
}

// auditCSVHeader names the CSV columns.
var auditCSVHeader = []string{
	"id", "at", "actorType", "actorId", "actorDisplayName", "actingRole", "action",
	"targetType", "targetId", "appRegistrationId", "teamId", "entraTenantId", "details",
}

// auditCSVWriter writes RFC 4180 CSV, with a header row.
type auditCSVWriter struct {
	buf *bufio.Writer
	w   *csv.Writer
}

func (c *auditCSVWriter) begin() error { return c.w.Write(auditCSVHeader) }

func (c *auditCSVWriter) write(r audit.Row) error {
	actorType, actorID := string(api.AuditActorTypeSystem), ""
	if r.ActorAccountID != nil {
		actorType, actorID = string(api.AuditActorTypeAccount), r.ActorAccountID.String()
	}
	record := []string{
		strconv.FormatInt(r.ID, 10),
		r.CreatedAt.UTC().Format(time.RFC3339Nano),
		actorType,
		actorID,
		auditActorName(r),
		r.ActingRole,
		r.Action,
		r.TargetType,
		r.TargetID,
		uuidOrEmpty(r.AppRegistrationID),
		uuidOrEmpty(r.TeamID),
		uuidOrEmpty(r.EntraTenantID),
		string(r.Details),
	}
	for i, cell := range record {
		record[i] = csvSafe(cell)
	}
	return c.w.Write(record)
}

func (c *auditCSVWriter) end() error {
	c.w.Flush()
	if err := c.w.Error(); err != nil {
		return err
	}
	return c.buf.Flush()
}

func uuidOrEmpty(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// csvSafe neutralises CSV formula injection: a cell that a spreadsheet
// would run as a formula, because it starts with =, +, - or @, or with a
// tab or carriage return that some strip first, gets a leading ' so it
// shows as text. Audit entries hold text people chose, such as display
// names and Team names, so any cell may.
func csvSafe(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

// auditJSONWriter writes a JSON array of audit entries, as the audit log
// returns them.
type auditJSONWriter struct {
	w     *bufio.Writer
	wrote bool
}

func (j *auditJSONWriter) begin() error {
	_, err := j.w.WriteString("[")
	return err
}

func (j *auditJSONWriter) write(r audit.Row) error {
	entry, err := auditEntryJSON(r)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encode audit entry %d: %w", r.ID, err)
	}
	sep := "\n"
	if j.wrote {
		sep = ",\n"
	}
	j.wrote = true
	if _, err := j.w.WriteString(sep); err != nil {
		return err
	}
	_, err = j.w.Write(raw)
	return err
}

func (j *auditJSONWriter) end() error {
	if _, err := j.w.WriteString("\n]\n"); err != nil {
		return err
	}
	return j.w.Flush()
}

// formatCount writes n with thousands separators, such as 10,000.
func formatCount(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
