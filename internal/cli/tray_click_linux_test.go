//go:build linux

package cli

import (
	"testing"
	"time"
)

func TestTrayClickDestination(t *testing.T) {
	const (
		name  = "org.kde.StatusNotifierItem-123-1"
		owner = ":1.42"
	)
	tests := []struct {
		name        string
		dest, owner string
		want        bool
	}{
		{"well-known name", "org.kde.StatusNotifierItem-123-1", "", true},
		{"unique owner", ":1.42", owner, true},
		{"other item", "org.kde.StatusNotifierItem-456-1", owner, false},
		{"other connection", ":1.99", owner, false},
		{"owner not resolved yet", ":1.42", "", false},
		{"no destination", "", owner, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := trayClickDestination(tt.dest, name, tt.owner); got != tt.want {
				t.Errorf("trayClickDestination(%q, %q, %q) = %v, want %v", tt.dest, name, tt.owner, got, tt.want)
			}
		})
	}
}

func TestTrayMenuCommand(t *testing.T) {
	for _, tc := range []struct {
		body []any
		want string
	}{
		{[]any{int32(0), "opened", nil, uint32(0)}, "menu-open"},
		{[]any{int32(0), "closed"}, "menu-close"},
		{[]any{int32(12), "closed"}, ""},
		{[]any{int32(0), "clicked"}, ""},
		{[]any{int32(0)}, ""},
		{nil, ""},
	} {
		if got := trayMenuCommand(tc.body); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestTrayAnchorWaitsForCurrentClick(t *testing.T) {
	defer lastTrayClick.Store(nil)
	defer usedTrayClick.Store(nil)
	first, next := panelAnchor{1524, 1045}, panelAnchor{1640, 1045}
	lastTrayClick.Store(&first)
	if got, ok := statusItemAnchor(); !ok || got != first {
		t.Fatalf("first click = %v, %v", got, ok)
	}
	timer := time.AfterFunc(5*time.Millisecond, func() { lastTrayClick.Store(&next) })
	defer timer.Stop()
	if got, ok := statusItemAnchor(); !ok || got != next {
		t.Fatalf("reopened at %v, %v, want %v", got, ok, next)
	}
	if got, ok := statusItemAnchor(); !ok || got != next {
		t.Fatalf("menu fallback = %v, %v", got, ok)
	}
}
