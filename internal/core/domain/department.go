package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Department is the global operator catalog row (LLD §4.2). Never
// physically deleted; retired via is_active=false. Ported unchanged from
// the O&M LLD's D-1..D-11 invariants, which transfer to this service
// verbatim (LLD §4.2) since they describe a global reference entity and a
// role-check/lifecycle rule independent of which process serves it.
type Department struct {
	ID            uuid.UUID
	Code          string // immutable (D-10)
	Name          string
	IsSystem      bool // immutable (D-2)
	IsActive      bool
	RecordVersion int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// MaxDepartmentCodeLen and MaxDisplayNameLen bound operator-supplied catalog
// text. Without them the only limit was the 1 MB request body.
const (
	MaxDepartmentCodeLen = 64
	MaxDisplayNameLen    = 200
)

// departmentCodePattern is the department code shape: letters, digits,
// '_' and '-', starting with a letter or digit, at most
// MaxDepartmentCodeLen characters. Consumers (Core's om:departments,
// Group Mapping's gm:departments) key on code, so whitespace or invisible
// characters would create look-alike duplicates.
var departmentCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidateDepartmentCode returns a validation error unless code matches
// departmentCodePattern. The code is not trimmed: " ENG " is rejected rather
// than silently stored as a second, look-alike code.
func ValidateDepartmentCode(code string) error {
	if !departmentCodePattern.MatchString(code) {
		return NewError(ErrValidation, "code must be 1-64 characters of letters, digits, '_' or '-', starting with a letter or digit").
			WithDetails(map[string]any{"field": "code"})
	}
	return nil
}

// NormalizeDisplayName trims surrounding whitespace and validates a
// department name or plan display_name: non-empty, at most
// MaxDisplayNameLen characters, valid UTF-8 and no control characters
// (Postgres text rejects NUL, which used to surface as a 500).
func NormalizeDisplayName(field, value string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", NewError(ErrValidation, field+" must not be empty").WithDetails(map[string]any{"field": field})
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > MaxDisplayNameLen {
		return "", NewError(ErrValidation, fmt.Sprintf("%s must be valid UTF-8 of at most %d characters", field, MaxDisplayNameLen)).
			WithDetails(map[string]any{"field": field})
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return "", NewError(ErrValidation, field+" must not contain control characters").WithDetails(map[string]any{"field": field})
		}
	}
	return v, nil
}
