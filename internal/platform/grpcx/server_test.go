package grpcx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestLocalServerWithoutIdentity(t *testing.T) {
	for _, key := range []string{"GRPC_ADDR", "RPC_TIMEOUT", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE"} {
		t.Setenv(key, "")
	}
	cfg, err := LoadServer(true)
	if err != nil || cfg.transport != nil || cfg.Timeout != 2*time.Second || cfg.Addr != "127.0.0.1:9090" {
		t.Fatalf("unexpected local RPC configuration: %v", err)
	}
}

func TestLimitRPCPreservesDeadlineAndResult(t *testing.T) {
	for _, tc := range []struct {
		name         string
		parent, want time.Duration
		reply        any
		err          error
	}{
		{"server limit", time.Minute, 2 * time.Second, "reply", nil},
		{"earlier caller deadline", time.Second, time.Second, nil, status.Error(codes.NotFound, "not found")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
				defer cancel()
				calls := 0
				reply, err := limitRPC(defaultRPCTimeout)(ctx, "request", &grpc.UnaryServerInfo{}, func(child context.Context, req any) (any, error) {
					calls++
					deadline, ok := child.Deadline()
					if req != "request" || !ok || time.Until(deadline) != tc.want {
						t.Fatalf("request=%v, budget=%v, want %v", req, time.Until(deadline), tc.want)
					}
					return tc.reply, tc.err
				})
				if calls != 1 || reply != tc.reply || !errors.Is(err, tc.err) || ctx.Err() != nil {
					t.Fatalf("calls=%d, reply=%v, error=%v, parent error=%v", calls, reply, err, ctx.Err())
				}
			})
		})
	}
}

func TestGuardUnaryRedactsPanic(t *testing.T) {
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError})))
	var message string
	guard := guardUnary(server.NewAdmission(0), "catalog")
	for _, canary := range []string{"PRIVATE-CANARY", "SECOND-SECRET"} {
		logs.Reset()
		calls := 0
		info := &grpc.UnaryServerInfo{FullMethod: "/catalog/" + canary}
		reply, err := guard(t.Context(), canary+"-request", info, func(context.Context, any) (any, error) {
			calls++
			panic(canary + "-panic")
		})
		s, ok := status.FromError(err)
		if calls != 1 || reply != nil || !ok || s.Code() != codes.Internal || s.Message() != "internal error" || len(s.Details()) != 0 {
			t.Fatalf("calls=%d, reply=%v, error=%v", calls, reply, err)
		}
		var event struct{ Msg string }
		if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg == "" || strings.Contains(logs.String(), canary) || strings.Contains(logs.String(), "goroutine ") {
			t.Fatalf("expected one safe panic event, got %s", &logs)
		}
		if message != "" && event.Msg != message {
			t.Fatalf("panic event changed from %q to %q", message, event.Msg)
		}
		message = event.Msg
	}
}

func TestLimitRPC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		for _, tc := range []struct {
			parent context.Context
			want   time.Duration
		}{{t.Context(), 2 * time.Second}, {short, time.Second}} {
			var call context.Context
			_, err := limitRPC(defaultRPCTimeout)(tc.parent, nil, nil, func(ctx context.Context, _ any) (any, error) {
				call = ctx
				end, ok := ctx.Deadline()
				if !ok || time.Until(end) != tc.want {
					t.Fatalf("RPC budget = %v, want %v", time.Until(end), tc.want)
				}
				return nil, ctx.Err()
			})
			if err != nil || call == nil || call.Err() != context.Canceled || tc.parent.Err() != nil {
				t.Fatalf("RPC did not release its own context on return: %v", err)
			}
		}
	})
}
