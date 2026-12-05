package cmcc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSendTextProbesStaleConnectionBeforeWrite(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan string, 2)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var auth map[string]any
		if conn.ReadJSON(&auth) != nil {
			return
		}
		if conn.WriteJSON(map[string]string{"type": "auth_ok"}) != nil {
			return
		}
		for {
			var frame map[string]any
			if conn.ReadJSON(&frame) != nil {
				return
			}
			switch frame["type"] {
			case "ping":
				frames <- "ping"
				if conn.WriteJSON(map[string]string{"type": "pong"}) != nil {
					return
				}
			case "send":
				frames <- "send"
				return
			}
		}
	}))
	defer gateway.Close()

	client, err := NewClient("ak_test", Config{
		ServerURL:      "ws" + strings.TrimPrefix(gateway.URL, "http"),
		HeartbeatEvery: time.Hour, VerifyBeforeSend: true,
		PreflightTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.mu.Lock()
	client.lastPong = time.Now().Add(-time.Minute)
	client.mu.Unlock()
	result, err := client.SendText(context.Background(), "", "hello")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if !result.Accepted || result.Acknowledged {
		t.Fatalf("result: %+v", result)
	}
	for _, want := range []string{"ping", "send"} {
		select {
		case got := <-frames:
			if got != want {
				t.Fatalf("got frame %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %s", want)
		}
	}
}

func TestSendTextRefusesUnresponsiveGatewayWithoutSendingContent(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan string, 2)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var auth map[string]any
		if conn.ReadJSON(&auth) != nil {
			return
		}
		if conn.WriteJSON(map[string]string{"type": "auth_ok"}) != nil {
			return
		}
		for {
			var frame map[string]any
			if conn.ReadJSON(&frame) != nil {
				return
			}
			if kind, ok := frame["type"].(string); ok {
				frames <- kind
			}
			// Deliberately do not answer ping.
		}
	}))
	defer gateway.Close()
	client, err := NewClient("ak_test", Config{
		ServerURL:      "ws" + strings.TrimPrefix(gateway.URL, "http"),
		HeartbeatEvery: time.Hour, VerifyBeforeSend: true,
		PreflightTimeout: 70 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.mu.Lock()
	client.lastPong = time.Now().Add(-time.Minute)
	client.mu.Unlock()
	if _, err := client.SendText(context.Background(), "", "must never send"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected safe-to-retry pre-send error, got %v", err)
	}
	if client.Connected() {
		t.Fatal("unhealthy connection was not dropped")
	}
	select {
	case got := <-frames:
		if got != "ping" {
			t.Fatalf("sent %q without pong", got)
		}
	case <-time.After(time.Second):
		t.Fatal("missing preflight ping")
	}
	select {
	case got := <-frames:
		t.Fatalf("unexpected frame after failed ping: %q", got)
	default:
	}
}

func TestGatewayErrorRetainsCorrelationWithoutTreatingItAsDelivery(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var auth json.RawMessage
		if conn.ReadJSON(&auth) != nil {
			return
		}
		if conn.WriteJSON(map[string]string{"type": "auth_ok"}) != nil {
			return
		}
		if conn.WriteJSON(map[string]any{"type": "error", "code": 429, "messageId": "msg_123", "message": "slow down"}) != nil {
			return
		}
		var stop json.RawMessage
		_ = conn.ReadJSON(&stop)
	}))
	defer gateway.Close()
	client, err := NewClient("ak_test", Config{ServerURL: "ws" + strings.TrimPrefix(gateway.URL, "http"), HeartbeatEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case event := <-client.Events():
			if i == 0 && event.Kind != EventConnected {
				t.Fatalf("first event: %+v", event)
			}
			if i == 1 && (event.Kind != EventError || event.Code != "429" || event.MessageID != "msg_123") {
				t.Fatalf("correlation lost: %+v", event)
			}
		case <-time.After(time.Second):
			t.Fatal("missing websocket event")
		}
	}
}
