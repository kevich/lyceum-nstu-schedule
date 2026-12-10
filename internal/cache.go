package internal

import (
	"context"
	"kevich/lyceum-nstu-schedule/domain"
	"sync"
	"time"
)

// ScheduleCache keeps the parsed schedule between calls served by the same
// (warm) function instance, so most requests skip downloading and parsing it.
type ScheduleCache struct {
	TTL     time.Duration
	NowFunc func() time.Time

	mu        sync.Mutex
	schedule  domain.Schedule
	fetchedAt time.Time
}

func NewScheduleCache(ttl time.Duration) *ScheduleCache {
	return &ScheduleCache{TTL: ttl, NowFunc: time.Now}
}

// Get returns the cached schedule, calling load when there is none or it is older than TTL.
// Failed loads are not cached.
func (c *ScheduleCache) Get(ctx context.Context, load func(context.Context) (domain.Schedule, error)) (domain.Schedule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.NowFunc()
	if c.schedule != nil && now.Sub(c.fetchedAt) < c.TTL {
		return c.schedule, nil
	}
	schedule, err := load(ctx)
	if err != nil {
		return nil, err
	}
	c.schedule, c.fetchedAt = schedule, now
	return schedule, nil
}
