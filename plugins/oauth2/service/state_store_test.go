package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/yuWorm/fba-go-admin/plugins/oauth2/service"
)

func TestRedisStateStorePopIsAtomic(t *testing.T) {
	ctx := context.Background()
	client := newReplayRedis()
	store := service.NewRedisStateStore(client, "oauth2:state")
	if err := store.Set(ctx, "single-use", service.StatePayload{Type: service.AuthTypeLogin}, time.Minute); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	results := make(chan error, 2)
	for range 2 {
		go func() {
			payload, err := store.Pop(ctx, "single-use")
			if err == nil && payload.Type != service.AuthTypeLogin {
				err = fmt.Errorf("payload type = %q", payload.Type)
			}
			results <- err
		}()
	}

	var succeeded, rejected int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, service.ErrStateNotFound):
			rejected++
		default:
			t.Fatalf("Pop() error = %v", err)
		}
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatalf("concurrent Pop() results = %d success, %d rejected; want 1 and 1", succeeded, rejected)
	}
}

type replayRedis struct {
	mu         sync.Mutex
	values     map[string]string
	getCount   int
	getBarrier chan struct{}
}

func newReplayRedis() *replayRedis {
	return &replayRedis{values: map[string]string{}, getBarrier: make(chan struct{})}
}

func (r *replayRedis) Get(_ context.Context, key string) *redis.StringCmd {
	// If RedisStateStore regresses to GET followed by DEL, hold both GET calls
	// until they have observed the same value. Both callbacks would then win.
	r.mu.Lock()
	value, ok := r.values[key]
	r.getCount++
	if r.getCount == 2 {
		close(r.getBarrier)
	}
	barrier := r.getBarrier
	r.mu.Unlock()
	<-barrier
	if !ok {
		return redis.NewStringResult("", redis.Nil)
	}
	return redis.NewStringResult(value, nil)
}

func (r *replayRedis) GetDel(_ context.Context, key string) *redis.StringCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.values[key]
	if !ok {
		return redis.NewStringResult("", redis.Nil)
	}
	delete(r.values, key)
	return redis.NewStringResult(value, nil)
}

func (r *replayRedis) Set(_ context.Context, key string, value any, _ time.Duration) *redis.StatusCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[key] = fmt.Sprint(value)
	return redis.NewStatusResult("OK", nil)
}

func (r *replayRedis) Del(_ context.Context, keys ...string) *redis.IntCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	var deleted int64
	for _, key := range keys {
		if _, ok := r.values[key]; ok {
			delete(r.values, key)
			deleted++
		}
	}
	return redis.NewIntResult(deleted, nil)
}

func (*replayRedis) Incr(context.Context, string) *redis.IntCmd {
	return redis.NewIntResult(0, errors.New("not implemented"))
}

func (*replayRedis) Expire(context.Context, string, time.Duration) *redis.BoolCmd {
	return redis.NewBoolResult(false, errors.New("not implemented"))
}

func (*replayRedis) Info(context.Context, ...string) *redis.StringCmd {
	return redis.NewStringResult("", errors.New("not implemented"))
}
