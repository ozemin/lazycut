package video

import (
	"testing"
	"time"
)

func TestRenderBackoff(t *testing.T) {
	tests := []struct {
		failures int
		want     time.Duration
	}{
		{1, 50 * time.Millisecond},
		{2, 100 * time.Millisecond},
		{3, 200 * time.Millisecond},
		{4, 400 * time.Millisecond},
		{5, 800 * time.Millisecond},
		{6, 1600 * time.Millisecond},
		{7, 2 * time.Second},
		{8, 2 * time.Second},
	}

	for _, tc := range tests {
		if got := renderBackoff(tc.failures); got != tc.want {
			t.Errorf("renderBackoff(%d) = %v, want %v", tc.failures, got, tc.want)
		}
	}
}

func TestFormatSecondsNeverRoundsPastFrame(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{0, "0us"},
		{66733333 * time.Nanosecond, "66733us"},
		{33366667 * time.Nanosecond, "33366us"},
		{100100 * time.Microsecond, "100100us"},
		{90*time.Second + 999999999*time.Nanosecond, "90999999us"},
	}

	for _, tc := range tests {
		if got := formatSeconds(tc.in); got != tc.want {
			t.Errorf("formatSeconds(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
