package config

import (
	"strings"
	"testing"
	"time"
)

func TestSecret(t *testing.T) {
	for _, tt := range []struct {
		value string
		ok    bool
	}{{"", false}, {"short", false}, {strings.Repeat("s", MinSecretLength), true}} {
		t.Setenv("JWT_SECRET", tt.value)
		if _, err := Secret(); (err == nil) != tt.ok {
			t.Fatalf("value len=%d err=%v", len(tt.value), err)
		}
	}
}

func TestDuration(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{{"", time.Hour, true}, {"30m", 30 * time.Minute, true}, {"0s", 0, false}, {"bad", 0, false}} {
		t.Setenv("JWT_TTL", tt.value)
		got, err := Duration("JWT_TTL", time.Hour)
		if (err == nil) != tt.ok || got != tt.want {
			t.Fatalf("value=%q got=%s err=%v", tt.value, got, err)
		}
	}
}
