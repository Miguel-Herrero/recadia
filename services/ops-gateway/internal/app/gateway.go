// Package app is the gateway's use case: check who asks, run one named operation within its
// limits, mask the answer, and write the call down before anything is returned.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/ports"
)

const (
	// maxArgumentsLogged bounds what the audit log keeps of the arguments.
	maxArgumentsLogged = 1000
	// maxNameLogged bounds what it keeps of a name the caller made up.
	maxNameLogged = 120
	auditTimeout  = 3 * time.Second
)

// runner answers one operation. It returns the rows it found, masked, and may return one more than
// limit: the gateway cuts there and says so.
type runner func(ctx context.Context, g *Gateway, a domain.Args, limit int) ([]domain.Row, error)

// Gateway runs the operations of a catalog.
type Gateway struct {
	catalog domain.Catalog
	runners map[string]runner
	reader  ports.Reader
	auditor ports.Auditor
	masker  domain.Masker
	metrics ports.Metrics
	now     func() time.Time
	log     *slog.Logger
}

// New returns a Gateway. Every operation of the catalog must have an implementation here and the
// other way round: the catalog is the whole surface.
func New(c domain.Catalog, r ports.Reader, a ports.Auditor, m domain.Masker, mt ports.Metrics, now func() time.Time, log *slog.Logger) (*Gateway, error) {
	g := &Gateway{catalog: c, runners: runners(), reader: r, auditor: a, masker: m, metrics: mt, now: now, log: log}
	var missing []string
	for _, op := range c {
		if g.runners[op.Name] == nil {
			missing = append(missing, op.Name)
		}
	}
	for name := range g.runners {
		if _, ok := c.Find(name); !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("the catalog and the implementations differ on: %s", strings.Join(missing, ", "))
	}
	return g, nil
}

// Catalog returns the operations on offer.
func (g *Gateway) Catalog() domain.Catalog { return g.catalog }

// Call runs one request. Whatever happens it is written to the audit log; if that cannot be done,
// the answer is withheld (domain.ErrAudit) rather than given unrecorded.
func (g *Gateway) Call(ctx context.Context, req domain.Request) (domain.Result, error) {
	start := g.now()
	entry := domain.AuditEntry{
		At:        start.UTC(),
		Caller:    req.RecordableCaller(),
		Purpose:   req.RecordablePurpose(),
		Operation: recordableOperation(g.catalog, req.Operation),
		Arguments: encodeArguments(req.Arguments),
	}
	res, err := g.run(ctx, req, &entry)
	took := g.now().Sub(start)
	g.metrics.Call(metricOperation(g.catalog, req.Operation), entry.Outcome, took)
	if aerr := g.audit(ctx, entry); aerr != nil {
		g.metrics.AuditFailed()
		g.log.ErrorContext(ctx, "audit write failed: the answer is withheld", "operation", entry.Operation, "error", aerr)
		return domain.Result{}, fmt.Errorf("%w: the call was not answered because it could not be recorded", domain.ErrAudit)
	}
	g.log.InfoContext(ctx, "call", "caller", entry.Caller, "purpose", entry.Purpose, "operation", entry.Operation,
		"outcome", entry.Outcome, "rows", entry.Rows, "duration_ms", took.Milliseconds())
	return res, err
}

func (g *Gateway) run(ctx context.Context, req domain.Request, entry *domain.AuditEntry) (domain.Result, error) {
	refuse := func(outcome string, err error) (domain.Result, error) {
		entry.Outcome, entry.Detail = outcome, clean(err.Error(), 240)
		return domain.Result{}, err
	}
	if err := req.CheckIdentity(); err != nil {
		return refuse(domain.OutcomeRefused, err)
	}
	op, ok := g.catalog.Find(req.Operation)
	if !ok {
		err := fmt.Errorf("%w: the operation is not in the catalog (%s)",
			domain.ErrUnknownOperation, strings.Join(g.catalog.Names(), ", "))
		return refuse(domain.OutcomeUnknownOperation, err)
	}
	args, err := op.Parse(req.Arguments)
	if err != nil {
		return refuse(domain.OutcomeInvalidArguments, err)
	}

	limit := op.MaxRows
	if args.Limit > 0 && args.Limit < limit {
		limit = args.Limit
	}
	callCtx, cancel := context.WithTimeout(ctx, op.TimeLimit)
	defer cancel()
	rows, err := g.runners[op.Name](callCtx, g, args, limit)
	res := domain.Result{Operation: op.Name, Rows: []domain.Row{}}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return refuse(domain.OutcomeNotFound, err)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded):
		// What was read before the limit is not returned: half an answer can mislead.
		res.Cut = &domain.Cut{By: "time", Limit: op.TimeLimit.String(),
			Message: fmt.Sprintf("cut: the operation did not finish within its time limit of %s; no rows are returned", op.TimeLimit)}
		entry.Outcome, entry.Detail = domain.OutcomeCut, "time limit"
		return res, nil
	case err != nil:
		entry.Outcome, entry.Detail = domain.OutcomeError, "the data source failed"
		g.log.ErrorContext(ctx, "operation failed", "operation", op.Name, "error", err)
		return domain.Result{}, fmt.Errorf("%w: try again", domain.ErrUnavailable)
	}
	if len(rows) > limit {
		rows = rows[:limit]
		res.Cut = &domain.Cut{By: "rows", Limit: fmt.Sprintf("%d rows", limit),
			Message: fmt.Sprintf("cut: there are more rows than the limit of %d; narrow the question", limit)}
	}
	res.Rows, res.RowCount = rows, len(rows)
	entry.Outcome, entry.Rows = domain.OutcomeOK, len(rows)
	if res.Cut != nil {
		entry.Outcome, entry.Detail = domain.OutcomeCut, "row limit"
	}
	return res, nil
}

// audit writes the entry on a context the caller cannot cancel: a client that hangs up must not
// leave a call unrecorded.
func (g *Gateway) audit(ctx context.Context, e domain.AuditEntry) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	return g.auditor.Record(ctx, e)
}

// metricOperation keeps the metric's label to the names of the catalog.
func metricOperation(c domain.Catalog, name string) string {
	if _, ok := c.Find(name); ok {
		return name
	}
	return "unknown"
}

// recordableOperation keeps a name that is in the catalog and nothing else: a made-up name is free
// text and must not reach the audit log or the logs.
func recordableOperation(c domain.Catalog, name string) string {
	if _, ok := c.Find(name); ok || name == "" {
		return name
	}
	return domain.Invalid
}

func clean(s string, n int) string {
	return domain.Truncate(strings.ToValidUTF8(s, "?"), n)
}

func encodeArguments(args map[string]any) string {
	if len(args) == 0 {
		return "{}"
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "{}"
	}
	return clean(string(b), maxArgumentsLogged)
}
