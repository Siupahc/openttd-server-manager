//go:build !linux

package process

import "time"

// sampler is a no-op outside Linux: it always reports zero Metrics.
type sampler struct{}

func newSampler(int, time.Time) *sampler { return &sampler{} }

func (*sampler) sample() (Metrics, error) { return Metrics{}, nil }
