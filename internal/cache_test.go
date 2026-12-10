package internal

import (
	"context"
	"errors"
	"kevich/lyceum-nstu-schedule/domain"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScheduleCache(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	cache := NewScheduleCache(10 * time.Minute)
	cache.NowFunc = func() time.Time { return now }

	loads := 0
	var loadErr error
	load := func(context.Context) (domain.Schedule, error) {
		loads++
		if loadErr != nil {
			return nil, loadErr
		}
		return domain.Schedule{"7а": {}}, nil
	}

	loadErr = errors.New("site is down")
	_, err := cache.Get(context.Background(), load)
	assert.Error(t, err)

	loadErr = nil
	_, err = cache.Get(context.Background(), load)
	require.NoError(t, err)
	assert.Equal(t, 2, loads, "a failed load is not cached")

	now = now.Add(9 * time.Minute)
	schedule, err := cache.Get(context.Background(), load)
	require.NoError(t, err)
	assert.Contains(t, schedule, "7а")
	assert.Equal(t, 2, loads, "fresh schedule is reused")

	now = now.Add(2 * time.Minute)
	_, err = cache.Get(context.Background(), load)
	require.NoError(t, err)
	assert.Equal(t, 3, loads, "stale schedule is reloaded")
}
