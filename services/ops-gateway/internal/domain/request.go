package domain

import (
	"fmt"
	"regexp"
	"time"
)

// Request is one call, however it arrived (HTTP or MCP).
type Request struct {
	// Caller is who asks: an agent or a person, as "agent:builder". It is claimed, not proven: real
	// identity is a later issue (ADR 0024).
	Caller string
	// Purpose is the issue or alert the call acts for: "issue:85" or "alert:ServiceDown".
	Purpose   string
	Operation string
	Arguments map[string]any
}

var (
	callerRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{1,63}$`)
	// operationRE is the shape of an operation name, and of an argument name: lower-case letters
	// and underscores, no digits, at most 40 characters. A digit could carry a phone number.
	operationRE = regexp.MustCompile(`^[a-z][a-z_]{1,39}$`)
	argNameRE   = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)
	purposeRE   = regexp.MustCompile(`^(issue:[0-9]{1,9}|alert:[A-Za-z][A-Za-z0-9_]{1,99})$`)
)

// CheckIdentity refuses a call that does not say who asks and what for. The purpose has a fixed
// shape on purpose: it names an issue or an alert and cannot carry free text.
func (r Request) CheckIdentity() error {
	if r.Caller == "" {
		return fmt.Errorf("%w: a call needs a caller, such as \"agent:builder\"", ErrRefused)
	}
	if !callerRE.MatchString(r.Caller) {
		return fmt.Errorf("%w: the caller must be lower-case letters, digits and . _ : -, such as \"agent:builder\"", ErrRefused)
	}
	if r.Purpose == "" {
		return fmt.Errorf("%w: a call needs the issue or alert it acts for, such as \"issue:85\" or \"alert:ServiceDown\"", ErrRefused)
	}
	if !purposeRE.MatchString(r.Purpose) {
		return fmt.Errorf("%w: the purpose must be \"issue:<number>\" or \"alert:<name>\"", ErrRefused)
	}
	return nil
}

// Invalid is what the audit log and the logs keep in place of a caller or purpose that does not
// have the allowed shape: it is free text the caller chose, and free text can carry personal data.
const Invalid = "(invalid)"

// RecordableCaller returns the caller if it has the allowed shape, empty if missing, else Invalid.
func (r Request) RecordableCaller() string { return recordable(r.Caller, callerRE) }

// RecordablePurpose is RecordableCaller for the purpose.
func (r Request) RecordablePurpose() string { return recordable(r.Purpose, purposeRE) }

// RecordableOperation returns the operation name if it has the shape of a name (lower-case words
// with underscores), even when it is not in the catalog: a record that someone asked for "run_sql"
// is what the audit log is for. A name of any other shape is free text and becomes Invalid.
func (r Request) RecordableOperation() string { return recordable(r.Operation, operationRE) }

// RecordableArguments returns the arguments as the audit log may keep them. A value is kept only
// when it has the shape its operation accepts for that argument (an order id, a state of the enum,
// a duration…); any other value, and every value of an operation or argument that does not exist,
// becomes Invalid. An argument name must be lower-case letters and underscores (40 at most), else it is recorded as Invalid.
// So the log shows what was asked for but cannot be used to store free text.
func (r Request) RecordableArguments(c Catalog) map[string]any {
	op, known := c.Find(r.Operation)
	out := make(map[string]any, len(r.Arguments))
	for name, v := range r.Arguments {
		key := name
		if !argNameRE.MatchString(name) {
			key = Invalid
		}
		out[key] = Invalid
		if !known {
			continue
		}
		for _, p := range op.Params {
			if p.Name != name {
				continue
			}
			var a Args
			if a.set(p, v, op.MaxRows) == nil {
				out[key] = v
			}
		}
	}
	return out
}

func recordable(s string, re *regexp.Regexp) string {
	if s == "" || re.MatchString(s) {
		return s
	}
	return Invalid
}

// Cut says an answer was stopped at a limit.
type Cut struct {
	// By is "rows" or "time".
	By      string `json:"by"`
	Limit   string `json:"limit"`
	Message string `json:"message"`
}

// Row is one line of an answer, already masked. Its "kind" says what it is.
type Row map[string]any

// Result is what a call answers.
type Result struct {
	Operation string `json:"operation"`
	Rows      []Row  `json:"rows"`
	RowCount  int    `json:"row_count"`
	// Cut is present when the answer is not the whole answer.
	Cut *Cut `json:"cut,omitempty"`
}

// AuditEntry is what is kept of every call.
type AuditEntry struct {
	At        time.Time
	Caller    string
	Purpose   string
	Operation string
	// Arguments is the JSON the caller sent, cut to a fixed size.
	Arguments string
	// Outcome is ok, cut, refused, unknown_operation, invalid_arguments, not_found or error.
	Outcome string
	Rows    int
	Detail  string
}

// Outcomes of a call.
const (
	OutcomeOK               = "ok"
	OutcomeCut              = "cut"
	OutcomeRefused          = "refused"
	OutcomeUnknownOperation = "unknown_operation"
	OutcomeInvalidArguments = "invalid_arguments"
	OutcomeNotFound         = "not_found"
	OutcomeError            = "error"
)

// Outcomes lists them all.
var Outcomes = []string{
	OutcomeOK, OutcomeCut, OutcomeRefused, OutcomeUnknownOperation,
	OutcomeInvalidArguments, OutcomeNotFound, OutcomeError,
}
