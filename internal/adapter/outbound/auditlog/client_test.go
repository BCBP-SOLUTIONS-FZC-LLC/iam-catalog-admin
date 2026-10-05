package auditlog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

var platformTenant = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")

func sampleEntry() domain.AuditEntry {
	return domain.AuditEntry{
		EntryType: domain.AuditEntryDepartmentCreated, Action: domain.AuditActionCreate,
		Actor:           domain.AuditActor{Type: domain.AuditActorUser, ID: uuid.NewString()},
		Target:          &domain.AuditTarget{Type: "department", ID: uuid.NewString()},
		OccurredAt:      time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC),
		SourceService:   domain.AuditSourceService,
		SourceEventType: domain.AuditSourceDepartmentCreated,
		Metadata:        json.RawMessage(`{"code":"OPS"}`),
	}
}

func TestWriteEntry_SendsAL5RequestWithPlatformTenant(t *testing.T) {
	var got *http.Request
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		raw, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(raw, &body))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	entry := sampleEntry()
	require.NoError(t, New(srv.URL+"/", platformTenant, time.Second).WriteEntry(context.Background(), "key-1", entry))

	assert.Equal(t, http.MethodPost, got.Method)
	assert.Equal(t, "/api/v1/internal/audit-entries", got.URL.Path, "trailing slash on the base URL is trimmed")
	assert.Equal(t, "application/json", got.Header.Get("Content-Type"))
	assert.Equal(t, "key-1", got.Header.Get("Idempotency-Key"))
	assert.Equal(t, domain.SystemActorID, got.Header.Get("x-user-id"))
	assert.Equal(t, platformTenant.String(), got.Header.Get("x-tenant-id"))
	assert.Equal(t, "iam-system", got.Header.Get("x-tenant-roles"))

	assert.Equal(t, platformTenant.String(), body["tenant_id"], "every entry is platform-owned")
	assert.Equal(t, entry.EntryType, body["entry_type"])
	assert.Equal(t, entry.SourceEventType, body["source_event_type"])
	assert.Equal(t, "2026-09-24T10:00:00Z", body["occurred_at"])
	assert.Equal(t, map[string]any{"type": "department", "id": entry.Target.ID}, body["target"])
	assert.NotContains(t, body, "ip_address", "empty optional fields are omitted")
}

func TestWriteEntry_StatusClassification(t *testing.T) {
	cases := []struct {
		status    int
		wantErr   bool
		permanent bool
	}{
		{http.StatusCreated, false, false},
		{http.StatusOK, false, false}, // idempotent replay
		{http.StatusTooManyRequests, true, false},
		{http.StatusServiceUnavailable, true, false},
		{http.StatusUnprocessableEntity, true, true},
		{http.StatusForbidden, true, true},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(" {\"code\":\"unknown_entry_type\"} "))
			}))
			defer srv.Close()
			err := New(srv.URL, platformTenant, time.Second).WriteEntry(context.Background(), "k", sampleEntry())
			if !tc.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.permanent, errors.Is(err, port.ErrAuditEntryRejected))
			if tc.permanent {
				assert.Contains(t, err.Error(), `{"code":"unknown_entry_type"}`, "rejection body is kept, trimmed")
			}
		})
	}
}

func TestWriteEntry_TransportErrorIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	err := New(url, platformTenant, time.Second).WriteEntry(context.Background(), "k", sampleEntry())
	require.Error(t, err)
	assert.False(t, errors.Is(err, port.ErrAuditEntryRejected))
}

func TestWriteEntry_UnencodableEntryIsPermanent(t *testing.T) {
	e := sampleEntry()
	e.Metadata = json.RawMessage("not valid json")
	err := New("http://audit.invalid", platformTenant, time.Second).WriteEntry(context.Background(), "k", e)
	require.ErrorIs(t, err, port.ErrAuditEntryRejected)
}

func TestWriteEntry_MalformedBaseURLIsPermanent(t *testing.T) {
	err := New("http://[::1", platformTenant, time.Second).WriteEntry(context.Background(), "k", sampleEntry())
	require.ErrorIs(t, err, port.ErrAuditEntryRejected)
}
