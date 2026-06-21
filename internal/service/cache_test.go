package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"task-management-service/internal/domain"
)

func TestTaskCacheLifecycle(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewTaskCache(client)
	ctx := context.Background()
	key := cache.Key(10, 20, "team_id=10")
	tasks := []domain.Task{{ID: 1, TeamID: 10, Title: "Cached"}}

	if _, found := cache.Get(ctx, key); found {
		t.Fatal("unexpected cache hit before Set")
	}
	cache.Set(ctx, key, tasks)
	got, found := cache.Get(ctx, key)
	if !found || len(got) != 1 || got[0].Title != "Cached" {
		t.Fatalf("Get() = %+v, %v", got, found)
	}
	if ttl := server.TTL(key); ttl <= 0 {
		t.Fatalf("cache TTL = %v", ttl)
	}
	cache.InvalidateTeam(ctx, 10)
	if _, found := cache.Get(ctx, key); found {
		t.Fatal("cache key survived team invalidation")
	}
}

func TestTaskCacheRejectsMalformedJSON(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewTaskCache(client)
	server.Set(cache.Key(1, 2, "query"), "not-json")
	if _, found := cache.Get(context.Background(), cache.Key(1, 2, "query")); found {
		t.Fatal("malformed cached JSON must be treated as a miss")
	}
}
