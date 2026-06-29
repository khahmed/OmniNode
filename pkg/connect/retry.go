// Package connect provides gRPC connection helpers with retry and backoff.
package connect

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// defaultBackoff defines retry intervals for DialWithRetry.
var defaultBackoff = []time.Duration{500 * time.Millisecond, 1 * time.Second, 2 * time.Second}

// DialWithRetry establishes a gRPC connection with exponential backoff.
// It retries up to len(backoff) times with the given intervals.
// If backoff is nil, the default [500ms, 1s, 2s] is used.
func DialWithRetry(ctx context.Context, addr string, backoff []time.Duration) (*grpc.ClientConn, error) {
	if backoff == nil {
		backoff = defaultBackoff
	}

	var lastErr error
	for i, wait := range backoff {
		conn, err := grpc.NewClient(addr,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		if err != nil {
			lastErr = err
			// Don't wait on the last attempt.
			if i < len(backoff)-1 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, fmt.Errorf("connect dial %s cancelled: %w", addr, ctx.Err())
				case <-timer.C:
				}
			}
			continue
		}

		// Verify the connection is usable.
		if err := conn.GetState().String(); err == "TRANSIENT_FAILURE" || err == "SHUTDOWN" {
			lastErr = fmt.Errorf("connection in bad state: %v", err)
			conn.Close()
			if i < len(backoff)-1 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, fmt.Errorf("connect dial %s cancelled: %w", addr, ctx.Err())
				case <-timer.C:
				}
			}
			continue
		}

		return conn, nil
	}

	return nil, fmt.Errorf("connect dial %s failed after %d attempts: %w", addr, len(backoff), lastErr)
}

// InsecureConn creates a quick gRPC client connection with insecure credentials.
// For production, use proper TLS.
func InsecureConn(ctx context.Context, addr string) (*grpc.ClientConn, error) {
	return grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
}
