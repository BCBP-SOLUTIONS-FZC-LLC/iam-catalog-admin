package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

type recordingCache struct {
	mu      sync.Mutex
	deletes []string
	ctxErrs []error
	err     error
}

func (c *recordingCache) Get(context.Context, string) ([]byte, error)              { return nil, nil }
func (c *recordingCache) Set(context.Context, string, []byte, time.Duration) error { return nil }
func (c *recordingCache) Health(context.Context) error                             { return nil }
func (c *recordingCache) Close() error                                             { return nil }
func (c *recordingCache) Delete(ctx context.Context, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deletes = append(c.deletes, keys...)
	c.ctxErrs = append(c.ctxErrs, ctx.Err())
	return c.err
}

func (c *recordingCache) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.deletes)
}

type recordingLogger struct {
	mu   sync.Mutex
	msgs []string
}

func (l *recordingLogger) Warn(msg string, _ map[string]interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, msg)
}

func (l *recordingLogger) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.msgs)
}

var _ port.Cache = (*recordingCache)(nil)

// TestInvalidateCatalogKey_DeletesTwice: the key is deleted at once and
// again after cacheRedeleteDelay, both on a context detached from the
// (already cancelled) request.
func TestInvalidateCatalogKey_DeletesTwice(t *testing.T) {
	old := cacheRedeleteDelay
	cacheRedeleteDelay = 20 * time.Millisecond
	t.Cleanup(func() { cacheRedeleteDelay = old })

	cache := &recordingCache{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	invalidateCatalogKey(ctx, cache, "cat:departments", nil)

	assert.Equal(t, 1, cache.count(), "first delete is immediate")
	require.Eventually(t, func() bool { return cache.count() == 2 }, time.Second, 5*time.Millisecond, "second delete after the delay")
	assert.Equal(t, []string{"cat:departments", "cat:departments"}, cache.deletes)
	assert.Equal(t, []error{nil, nil}, cache.ctxErrs, "deletes must not inherit the request's cancellation")
}

func TestInvalidateCatalogKey_LogsFailureAndToleratesNilCache(t *testing.T) {
	old := cacheRedeleteDelay
	cacheRedeleteDelay = time.Millisecond
	t.Cleanup(func() { cacheRedeleteDelay = old })

	log := &recordingLogger{}
	invalidateCatalogKey(context.Background(), &recordingCache{err: errors.New("valkey down")}, "cat:plans", log)
	require.Eventually(t, func() bool { return log.count() == 2 }, time.Second, time.Millisecond)

	assert.NotPanics(t, func() { invalidateCatalogKey(context.Background(), nil, "cat:plans", log) })
}

type blockingNotifier struct {
	gotDeadline bool
	ctxErr      error
	err         error
}

func (n *blockingNotifier) NotifyDepartmentChanged(ctx context.Context, _, _ string, _ port.DepartmentChangeType) error {
	_, n.gotDeadline = ctx.Deadline()
	n.ctxErr = ctx.Err()
	return n.err
}

func (n *blockingNotifier) NotifyPlanChanged(ctx context.Context, _ string, _ map[string]any) error {
	_, n.gotDeadline = ctx.Deadline()
	n.ctxErr = ctx.Err()
	return n.err
}

func (n *blockingNotifier) NotifyRoleChanged(_ context.Context, _, _ string, _ *string, _, _ bool, _ port.RoleChangeType) error {
	return n.err
}

// TestPlanNotify_BoundedDetachedAndLogged: PlanCatalogChanged gets the same
// bounded, detached, logged publish as DepartmentCatalogChanged.
func TestPlanNotify_BoundedDetachedAndLogged(t *testing.T) {
	n := &blockingNotifier{err: errors.New("sns unavailable")}
	log := &recordingLogger{}
	s := NewPlanService(nil, nil).WithEventNotifier(n).WithLogger(log)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.notify(ctx, "pro", map[string]any{"sso": true})

	assert.True(t, n.gotDeadline, "publish must be bounded by eventPublishTimeout")
	assert.NoError(t, n.ctxErr, "publish must not inherit the request's cancellation")
	assert.Equal(t, 1, log.count(), "a failed publish is logged")
}

// TestNotify_BoundedDetachedAndLogged: the publish runs on a context that
// survives the request's cancellation but carries eventPublishTimeout, and a
// failure is logged rather than discarded.
func TestNotify_BoundedDetachedAndLogged(t *testing.T) {
	n := &blockingNotifier{err: errors.New("sns unavailable")}
	log := &recordingLogger{}
	s := NewDepartmentService(nil, nil).WithEventNotifier(n).WithLogger(log)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.notify(ctx, "id", "OPS", port.DepartmentCreated)

	assert.True(t, n.gotDeadline, "publish must be bounded by eventPublishTimeout")
	assert.NoError(t, n.ctxErr, "publish must not inherit the request's cancellation")
	assert.Equal(t, 1, log.count(), "a failed publish is logged")

	n.err = nil
	s.notify(context.Background(), "id", "OPS", port.DepartmentCreated)
	assert.Equal(t, 1, log.count(), "a successful publish logs nothing")
}
