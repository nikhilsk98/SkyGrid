// Package router decides which shard owns a region.
//
// This is the ONLY place in the coordinator where region -> shard is decided.
// Everything else asks a Router.
package router

import "context"

// Router maps regions to shards.
type Router interface {
	// ShardFor returns the shard that owns a region.
	ShardFor(ctx context.Context, region int) (shardID int, err error)
}

// SingleShardRouter sends every region to shard 0. It is the Phase 1 router:
// the whole grid lives on one shard.
//
// Phase 2 replaces it with a router that reads routing_table from the
// metadata DB, caches it, and reloads it whenever routing_version changes
// (docs/design.md sections 1 and 8).
type SingleShardRouter struct{}

// ShardFor always returns shard 0.
func (SingleShardRouter) ShardFor(context.Context, int) (int, error) {
	return 0, nil
}

// Compile-time check that SingleShardRouter implements Router.
var _ Router = SingleShardRouter{}
