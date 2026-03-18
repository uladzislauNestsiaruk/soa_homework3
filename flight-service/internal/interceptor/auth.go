package interceptor

import (
	"context"
	"log"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func AuthUnaryInterceptor(apiKey string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		md, ok := metadata.FromIncomingContext(ctx)
		if !ok {
			log.Printf("[AUTH] rejected: no metadata in request to %s", info.FullMethod)
			return nil, status.Error(codes.Unauthenticated, "missing metadata")
		}

		keys := md["x-api-key"]
		if len(keys) == 0 || keys[0] != apiKey {
			log.Printf("[AUTH] rejected: invalid api key for %s", info.FullMethod)
			return nil, status.Error(codes.Unauthenticated, "invalid api key")
		}

		return handler(ctx, req)
	}
}
