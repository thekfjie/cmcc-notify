package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/thekfjie/cmcc-notify/cmcc"
)

// observeGatewayEvents drains SDK events so disconnects, reconnect attempts,
// and asynchronous gateway errors are not silently discarded. Content,
// recipients and credentials are deliberately never logged.
func (s *Server) observeGatewayEvents(ctx context.Context, channel string, events <-chan cmcc.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-events:
			switch event.Kind {
			case cmcc.EventConnected:
				slog.Info("cmcc_gateway_connected", "channel", channel)
			case cmcc.EventDisconnected:
				slog.Warn("cmcc_gateway_disconnected", "channel", channel)
			case cmcc.EventReconnecting:
				slog.Warn("cmcc_gateway_reconnecting", "channel", channel,
					"attempt", event.Attempt, "next_retry_ms", event.NextRetryIn.Milliseconds(),
					"error_class", fmt.Sprintf("%T", event.Err))
			case cmcc.EventError:
				slog.Warn("cmcc_gateway_error", "channel", channel,
					"error_class", fmt.Sprintf("%T", event.Err),
					"message_id", safeProtocolLabel(event.MessageID),
					"code", safeProtocolLabel(event.Code))
			}
		}
	}
}

func safeProtocolLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		return "[invalid]"
	}
	for _, b := range []byte(s) {
		if b != '_' && b != '-' && b != '.' &&
			(b < '0' || b > '9') && (b < 'a' || b > 'z') &&
			(b < 'A' || b > 'Z') {
			return "[invalid]"
		}
	}
	return s
}
