package router

import (
	"context"
	"testing"
)

func TestSingleShardRouterAlwaysShardZero(t *testing.T) {
	var r Router = SingleShardRouter{}
	for region := range 20 {
		shard, err := r.ShardFor(context.Background(), region)
		if err != nil || shard != 0 {
			t.Errorf("region %d: got shard %d, err %v; want 0, nil", region, shard, err)
		}
	}
}
