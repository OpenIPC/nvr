package mqtt

import (
	"context"
	"encoding/json"
	"testing"
)

func TestStatsPublished(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.deps.Stats = &fakeStats{data: map[string]any{
		"cpu_usages": map[string]any{"cpu": 12.5},
		"service":    map[string]any{"version": "test"},
	}}

	b.publishStats(context.Background())
	var got map[string]any
	if err := json.Unmarshal(fake.lastPayload("nvr/stats"), &got); err != nil {
		t.Fatalf("stats не разобраны: %v", err)
	}
	if _, ok := got["cpu_usages"]; !ok {
		t.Fatalf("stats = %v", got)
	}
}

func TestStatsNothingWithoutSource(t *testing.T) {
	fake := &fakePublisher{}
	b := newTestBridge(fake, nil)
	b.publishStats(context.Background())
	if len(fake.msgs) != 0 {
		t.Fatalf("опубликовано без источника: %d", len(fake.msgs))
	}
}
