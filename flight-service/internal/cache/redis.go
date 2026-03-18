package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisCache struct {
	client redis.UniversalClient
	ttl    time.Duration
}

func New(sentinelAddrs []string, masterName string, ttl time.Duration) *RedisCache {
	client := redis.NewFailoverClient(&redis.FailoverOptions{
		MasterName:    masterName,
		SentinelAddrs: sentinelAddrs,
	})
	return &RedisCache{client: client, ttl: ttl}
}

func (c *RedisCache) Ping(ctx context.Context) error {
	return c.client.Ping(ctx).Err()
}

func (c *RedisCache) GetFlight(ctx context.Context, id int64) ([]byte, bool) {
	key := fmt.Sprintf("flight:%d", id)
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		if err != redis.Nil {
			log.Printf("[CACHE] error getting key %s: %v", key, err)
		} else {
			log.Printf("[CACHE] MISS key=%s", key)
		}
		return nil, false
	}
	log.Printf("[CACHE] HIT key=%s", key)
	return data, true
}

func (c *RedisCache) SetFlight(ctx context.Context, id int64, data []byte) {
	key := fmt.Sprintf("flight:%d", id)
	if err := c.client.Set(ctx, key, data, c.ttl).Err(); err != nil {
		log.Printf("[CACHE] error setting key %s: %v", key, err)
	}
}

func (c *RedisCache) InvalidateFlight(ctx context.Context, id int64) {
	key := fmt.Sprintf("flight:%d", id)
	if err := c.client.Del(ctx, key).Err(); err != nil {
		log.Printf("[CACHE] error deleting key %s: %v", key, err)
	}
	log.Printf("[CACHE] INVALIDATED key=%s", key)
}

func (c *RedisCache) GetSearchResults(ctx context.Context, origin, destination, date string) ([]byte, bool) {
	key := fmt.Sprintf("search:%s:%s:%s", origin, destination, date)
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		if err != redis.Nil {
			log.Printf("[CACHE] error getting key %s: %v", key, err)
		} else {
			log.Printf("[CACHE] MISS key=%s", key)
		}
		return nil, false
	}
	log.Printf("[CACHE] HIT key=%s", key)
	return data, true
}

func (c *RedisCache) SetSearchResults(ctx context.Context, origin, destination, date string, data []byte) {
	key := fmt.Sprintf("search:%s:%s:%s", origin, destination, date)
	if err := c.client.Set(ctx, key, data, c.ttl).Err(); err != nil {
		log.Printf("[CACHE] error setting key %s: %v", key, err)
	}
}

func (c *RedisCache) InvalidateSearches(ctx context.Context) {
	// Invalidate all search keys
	iter := c.client.Scan(ctx, 0, "search:*", 100).Iterator()
	for iter.Next(ctx) {
		c.client.Del(ctx, iter.Val())
	}
	if err := iter.Err(); err != nil {
		log.Printf("[CACHE] error scanning search keys: %v", err)
	}
	log.Printf("[CACHE] INVALIDATED all search keys")
}

func MarshalJSON(v interface{}) ([]byte, error) {
	return json.Marshal(v)
}

func UnmarshalJSON(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}
