package service

import (
	"context"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// cacheRedeleteDelay is how long after a write the cat:* key is deleted a
// second time. A reader that loaded the catalog from Postgres just before
// the write committed can Set that stale copy just after the first Delete;
// without the second Delete it would be served for the whole TTL (60 s)
// even though DepartmentCatalogChanged already told consumers to reload.
// Reads are a single small query plus a 50 ms-capped Valkey Set, so 2 s
// comfortably covers one in flight.
var cacheRedeleteDelay = 2 * time.Second

// cacheDeleteTimeout bounds each Delete, which runs detached from the
// request so a client disconnect cannot skip it.
const cacheDeleteTimeout = time.Second

// invalidateCatalogKey deletes key now and again after cacheRedeleteDelay
// (delayed double delete). Both deletes are best-effort (CAT-FAIL-1: the
// cache is advisory and the TTL is the backstop), but a failure is logged
// rather than discarded so a degraded Valkey is visible.
func invalidateCatalogKey(ctx context.Context, cache port.Cache, key string, logger port.Logger) {
	if cache == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	deleteKey(bg, cache, key, logger)
	time.AfterFunc(cacheRedeleteDelay, func() { deleteKey(bg, cache, key, logger) })
}

func deleteKey(ctx context.Context, cache port.Cache, key string, logger port.Logger) {
	ctx, cancel := context.WithTimeout(ctx, cacheDeleteTimeout)
	defer cancel()
	if err := cache.Delete(ctx, key); err != nil && logger != nil {
		logger.Warn(key+" cache invalidation failed — stale until TTL expiry",
			map[string]interface{}{"key": key, "error": err.Error()})
	}
}
