package metrics

import (
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
)

// TestMustShared: a collector platform-events registered first is adopted,
// not duplicated; any other registration error panics like MustRegister.
func TestMustShared(t *testing.T) {
	existing := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "x_seconds"}, []string{"a"})
	fresh := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "x_seconds"}, []string{"a"})

	assert.Same(t, fresh, mustShared(fresh, nil))
	assert.Same(t, existing, mustShared(fresh, prometheus.AlreadyRegisteredError{ExistingCollector: existing, NewCollector: fresh}))
	assert.Panics(t, func() { mustShared(fresh, errors.New("descriptor mismatch")) })
	assert.Panics(t, func() {
		other := prometheus.NewCounter(prometheus.CounterOpts{Name: "x_total"})
		mustShared(fresh, prometheus.AlreadyRegisteredError{ExistingCollector: other, NewCollector: fresh})
	}, "an existing collector of another type is not adoptable")
}

// TestObserveDependencyCall_NilSafe: recording before Register is a no-op.
func TestObserveDependencyCall_NilSafe(t *testing.T) {
	saved := DependencyRequestSeconds
	DependencyRequestSeconds = nil
	t.Cleanup(func() { DependencyRequestSeconds = saved })
	assert.NotPanics(t, func() { ObserveDependencyCall("auditlog", "write_entry", DependencyOutcomeSuccess, 0.01) })
}
