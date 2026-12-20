package experiments

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

// All calibration and thresholds belong to this synthetic consumer.
type limits struct {
	maxMicroUSD    int
	maxP95         time.Duration
	maxFalseAdmits int
	reviewAt       float64
}

type observed struct {
	microUSD int
	p95      time.Duration
}

func (l limits) accepts(base, trial measurements, service *observed) bool {
	return service != nil && service.microUSD >= 0 && service.microUSD <= l.maxMicroUSD &&
		service.p95 > 0 && service.p95 <= l.maxP95 &&
		trial.admitted <= base.admitted && trial.admitted <= l.maxFalseAdmits && trial.rejected < base.rejected && trial.missing == 0
}

func TestConsumerPolicy(t *testing.T) {
	// Arrange.
	base := measurements{admitted: 1, rejected: 1}
	limit := limits{maxMicroUSD: 1000, maxP95: 250 * time.Millisecond, maxFalseAdmits: 1}
	for _, tc := range []struct {
		name    string
		trial   measurements
		service *observed
		ok      bool
	}{
		{"at limits", measurements{admitted: 1}, &observed{1000, 250 * time.Millisecond}, true},
		{"below", measurements{}, &observed{999, 249 * time.Millisecond}, true},
		{"price", measurements{}, &observed{1001, 250 * time.Millisecond}, false},
		{"latency", measurements{}, &observed{1000, 251 * time.Millisecond}, false},
		{"unknown", measurements{}, nil, false},
		{"risk", measurements{admitted: 2}, &observed{1, time.Millisecond}, false},
		{"missing", measurements{missing: 1}, &observed{1, time.Millisecond}, false},
		{"no benefit", base, &observed{1, time.Millisecond}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Act.
			got := limit.accepts(base, tc.trial, tc.service)
			// Assert.
			require.Equal(t, tc.ok, got)
		})
	}
}
