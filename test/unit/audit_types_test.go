package unit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audit"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/audittest"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
)

// config.plan.trial_profile.updated (CAT-5a, CD-51) is not yet in Audit
// Log's taxonomy. It ships ahead of Audit Log: until Audit Log adds it, its
// entries wait in pending_audit_entries as skew (a 422 UNKNOWN_ENTRY_TYPE,
// retried) and are delivered once it does (platform-audit PA-D4). Remove it
// from here when the library's generated taxonomy carries it.
func init() {
	audittest.PendingTypes(domain.AuditEntryTrialProfileUpdated)
}

// Every entry type this service emits is in Audit Log's taxonomy, or
// declared deploy-ahead above (platform-audit iam-adopters §4.5).
func TestAuditEntryTypesAreKnownToAuditLog(t *testing.T) {
	audittest.RequireKnownTypes(t,
		domain.AuditEntryDepartmentCreated,
		domain.AuditEntryDepartmentUpdated,
		domain.AuditEntryPlanUpdated,
		domain.AuditEntryTrialProfileUpdated,
	)
}

// emittedEntries names every entry type this service emits as a constant
// audit.Entry literal. The postgres adapter sets EntryType from a variable
// (audit_outbox.go), which platform-audit's audittypecheck cannot see; this
// table is what `make audit-typecheck` checks against Audit Log's taxonomy
// and the producer restrictions.
var emittedEntries = []audit.Entry{
	{EntryType: domain.AuditEntryDepartmentCreated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryDepartmentUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryPlanUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryTrialProfileUpdated, SourceService: domain.AuditSourceService},
}

// TestAuditEntryTypes_AreComplete: every AuditEntry* constant declared in
// internal/core/domain/audit.go is in emittedEntries (what audittypecheck
// checks) and in TestAuditEntryTypesAreKnownToAuditLog's list (what
// RequireKnownTypes checks: the same four constants), so a new type cannot
// skip either check.
func TestAuditEntryTypes_AreComplete(t *testing.T) {
	path := filepath.Join("..", "..", "internal", "core", "domain", "audit.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var inTable []string
	for _, e := range emittedEntries {
		inTable = append(inTable, e.EntryType)
	}
	declared := 0
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "AuditEntry") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				declared++
				if v := strings.Trim(lit.Value, "\"`"); !slices.Contains(inTable, v) {
					t.Errorf("domain.%s (%q) is missing from emittedEntries and TestAuditEntryTypesAreKnownToAuditLog", name.Name, v)
				}
			}
		}
	}
	if declared != len(emittedEntries) {
		t.Errorf("%d AuditEntry* constants declared, %d in emittedEntries", declared, len(emittedEntries))
	}
}
