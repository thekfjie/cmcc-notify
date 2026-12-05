package httpapi

import "testing"

func TestSafeProtocolLabelDoesNotLeakArbitraryGatewayContent(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"msg_123", "msg_123"},
		{" rate-limited ", "rate-limited"},
		{"", ""},
		{"token=ak_secret", "[invalid]"},
		{"some user content with spaces", "[invalid]"},
		{string(make([]byte, 81)), "[invalid]"},
	} {
		if got := safeProtocolLabel(tc.value); got != tc.want {
			t.Fatalf("safeProtocolLabel(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
}
