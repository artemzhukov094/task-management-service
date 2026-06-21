package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"task-management-service/internal/domain"
)

type TaskCache struct{ client *redis.Client }

func NewTaskCache(client *redis.Client) *TaskCache { return &TaskCache{client: client} }

func (c *TaskCache) Get(ctx context.Context, key string) ([]domain.Task, bool) {
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		return nil, false
	}
	var tasks []domain.Task
	if json.Unmarshal(data, &tasks) != nil {
		return nil, false
	}
	return tasks, true
}
func (c *TaskCache) Set(ctx context.Context, key string, tasks []domain.Task) {
	if data, err := json.Marshal(tasks); err == nil {
		_ = c.client.Set(ctx, key, data, 5*time.Minute).Err()
	}
}
func (c *TaskCache) Key(teamID, userID int64, rawQuery string) string {
	return fmt.Sprintf("tasks:team:%d:user:%d:%s", teamID, userID, rawQuery)
}
func (c *TaskCache) InvalidateTeam(ctx context.Context, teamID int64) {
	var cursor uint64
	for {
		keys, next, _ := c.client.Scan(ctx, cursor, fmt.Sprintf("tasks:team:%d:*", teamID), 100).Result()
		if len(keys) > 0 {
			_ = c.client.Del(ctx, keys...).Err()
		}
		cursor = next
		if cursor == 0 {
			return
		}
	}
}
