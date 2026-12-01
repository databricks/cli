package acceptance_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShardEveryTestInOneShard(t *testing.T) {
	const n = 6
	perShard := make([]int, n)
	sameShardDirs := 0
	for i := range 200 {
		dir := fmt.Sprintf("bundle/test%d", i)
		shards := map[int]bool{}
		for v := range 3 {
			envset := []string{fmt.Sprintf("DMS=%d", v)}
			runs := 0
			for shard := range n {
				if (shardSelector{index: shard, count: n}).skipReason(dir, envset) == "" {
					runs++
					perShard[shard]++
					shards[shard] = true
				}
			}
			assert.Equal(t, 1, runs, dir)
		}
		if len(shards) == 1 {
			sameShardDirs++
		}
	}
	for shard, count := range perShard {
		assert.Greater(t, count, 50, "shard %d", shard)
	}
	// Variants are hashed individually, so a dir's variants rarely all share one shard.
	assert.Less(t, sameShardDirs, 30)
}

func TestShardDisabled(t *testing.T) {
	assert.Empty(t, shardSelector{}.skipReason("bundle/foo", nil))
}

func TestParseShard(t *testing.T) {
	s, err := parseShard("2/6")
	require.NoError(t, err)
	assert.Equal(t, shardSelector{index: 2, count: 6}, s)

	for _, raw := range []string{"6/6", "-1/6", "1/0", "1", "a/6"} {
		_, err := parseShard(raw)
		assert.Error(t, err, raw)
	}
}
