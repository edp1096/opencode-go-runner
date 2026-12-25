package recovery

import (
	"math"
	"testing"
)

func TestJoin(t *testing.T) {
	tests := []struct {
		name          string
		partial, next string
		want          string
	}{
		{"verbatim concat", "foo", "bar", "foobar"},
		{"unicode concat", "你好", "🙂", "你好🙂"},
		{"unicode prefix replay", "hé", "héllo", "héllo"},
		{"full prefix replay", "hello", "hello world", "hello world"},
		{"exact replay", "hello", "hello", "hello"},
		{"non-exact prefix kept", "hello", "help", "hellohelp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Join(tt.partial, tt.next); got != tt.want {
				t.Fatalf("Join(%q, %q) = %q, want %q", tt.partial, tt.next, got, tt.want)
			}
		})
	}
}

func TestUsage(t *testing.T) {
	tests := []struct {
		name                            string
		total, requestBytes, replyBytes int
		want                            int
	}{
		{"positive total", 42, 1000, 2000, 42},
		{"zero total fallback", 0, 120, 30, 50},
		{"fallback rounds up", 0, 1, 3, 2},
		{"fallback minimum one", 0, 0, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Usage(tt.total, tt.requestBytes, tt.replyBytes); got != tt.want {
				t.Fatalf("Usage(%d, %d, %d) = %d, want %d", tt.total, tt.requestBytes, tt.replyBytes, got, tt.want)
			}
		})
	}
}

func TestAddSaturatesAtMaxInt(t *testing.T) {
	tests := []struct {
		name string
		a, b int
		want int
	}{
		{"ordinary", 2, 3, 5},
		{"reaches max", math.MaxInt - 1, 1, math.MaxInt},
		{"saturates one", math.MaxInt, 1, math.MaxInt},
		{"saturates both", math.MaxInt, math.MaxInt, math.MaxInt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Add(tt.a, tt.b); got != tt.want {
				t.Fatalf("Add(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}
