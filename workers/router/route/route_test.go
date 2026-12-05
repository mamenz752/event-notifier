package route

import (
	"testing"

	"github.com/mamenz752/event-notifier/packages/shared"
)

func TestTargets(t *testing.T) {
	tests := []struct {
		name      string
		eventType shared.EventType
		want      []Target
	}{
		{"rss", shared.EventTypeRSS, []Target{TargetRSS}},
		{"discord", shared.EventTypeDiscord, []Target{TargetDiscord}},
		{"all", shared.EventTypeAll, []Target{TargetRSS, TargetDiscord}},
		{"未知の種別", shared.EventType("unknown"), nil},
		{"空の種別", shared.EventType(""), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Targets(tt.eventType)
			if len(got) != len(tt.want) {
				t.Fatalf("Targets() = %v, want %v", got, tt.want)
			}
			for i, target := range tt.want {
				if got[i] != target {
					t.Errorf("Targets()[%d] = %v, want %v", i, got[i], target)
				}
			}
		})
	}
}

func TestContains(t *testing.T) {
	targets := Targets(shared.EventTypeAll)

	if !Contains(targets, TargetRSS) {
		t.Error("Contains(RSS) = false, want true")
	}
	if !Contains(targets, TargetDiscord) {
		t.Error("Contains(Discord) = false, want true")
	}
	if Contains(targets, Target("unknown")) {
		t.Error("Contains(unknown) = true, want false")
	}
	if Contains(nil, TargetRSS) {
		t.Error("Contains(nil, RSS) = true, want false")
	}
}
