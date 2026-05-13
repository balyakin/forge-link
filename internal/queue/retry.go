package queue

import (
	"math/rand"
	"net"
	"time"

	"forgelink/internal/config"
)

var DefaultRetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

type RetryPolicy struct {
	MaxAttempts   int
	Delays        []time.Duration
	JitterPercent int
}

func PolicyFromDestination(dest config.Destination) RetryPolicy {
	delays, _ := dest.RetryDelayDurations()
	if len(delays) == 0 {
		delays = DefaultRetryDelays
	}
	max := dest.MaxAttempts
	if max <= 0 {
		max = 5
	}
	return RetryPolicy{MaxAttempts: max, Delays: delays, JitterPercent: dest.RetryJitterPercent}
}

func (p RetryPolicy) NextDelay(attempts int) time.Duration {
	if len(p.Delays) == 0 {
		return 0
	}
	idx := attempts - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(p.Delays) {
		idx = len(p.Delays) - 1
	}
	delay := p.Delays[idx]
	if p.JitterPercent <= 0 {
		return delay
	}
	jitter := float64(delay) * float64(p.JitterPercent) / 100
	offset := (rand.Float64()*2 - 1) * jitter
	return delay + time.Duration(offset)
}

type RetryableError interface {
	error
	Retryable() bool
}

func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if re, ok := err.(RetryableError); ok {
		return re.Retryable()
	}
	if _, ok := err.(net.Error); ok {
		return true
	}
	return false
}
