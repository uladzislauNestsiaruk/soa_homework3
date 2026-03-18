package middleware

import (
	"context"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// RetryInterceptor returns a gRPC unary client interceptor that retries
// on UNAVAILABLE and DEADLINE_EXCEEDED errors with exponential backoff.
func RetryInterceptor(maxRetries int, baseDelay time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply interface{}, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		var lastErr error
		for attempt := 0; attempt <= maxRetries; attempt++ {
			lastErr = invoker(ctx, method, req, reply, cc, opts...)
			if lastErr == nil {
				return nil
			}

			st, ok := status.FromError(lastErr)
			if !ok || !isRetryable(st.Code()) {
				return lastErr
			}

			if attempt < maxRetries {
				delay := baseDelay * (1 << attempt) // exponential: 100ms, 200ms, 400ms
				log.Printf("[RETRY] attempt %d/%d for %s failed with %s, retrying in %v",
					attempt+1, maxRetries+1, method, st.Code(), delay)

				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
			}
		}
		return lastErr
	}
}

func isRetryable(code codes.Code) bool {
	return code == codes.Unavailable || code == codes.DeadlineExceeded
}
