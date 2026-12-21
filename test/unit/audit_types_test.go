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

// Every entry type this service emits is in Audit Log's taxonomy
// (platform-audit iam-adopters §4.5). config.plan.trial_profile.updated
// (CAT-5a, CD-51) is there since iam-audit-log v0.2.0, which
// platform-audit v0.1.2 pins; it is no longer declared pending.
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
//
// Role audit types (CAT-R1/CAT-R3, ADR-0009) are listed here for structural
// completeness but are NOT added to TestAuditEntryTypesAreKnownToAuditLog
// until they appear in Audit Log's taxonomy (platform-audit v0.1.2 and later).
var emittedEntries = []audit.Entry{
	{EntryType: domain.AuditEntryDepartmentCreated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryDepartmentUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryPlanUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryTrialProfileUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryRoleCreated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryRoleUpdated, SourceService: domain.AuditSourceService},
	{EntryType: domain.AuditEntryRoleRetired, SourceService: domain.AuditSourceService},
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
