package grpcclient

import (
	"context"

	pb "github.com/vladosy/flight-booking/pkg/flightpb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// APIKeyAuth implements grpc.PerRPCCredentials for API key authentication.
type APIKeyAuth struct {
	Key string
}

func (a *APIKeyAuth) GetRequestMetadata(ctx context.Context, uri ...string) (map[string]string, error) {
	return map[string]string{"x-api-key": a.Key}, nil
}

func (a *APIKeyAuth) RequireTransportSecurity() bool {
	return false
}

// NewFlightServiceClient creates a gRPC client connection to Flight Service.
func NewFlightServiceClient(addr string, apiKey string, interceptors ...grpc.UnaryClientInterceptor) (pb.FlightServiceClient, *grpc.ClientConn, error) {
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(&APIKeyAuth{Key: apiKey}),
	}

	if len(interceptors) > 0 {
		opts = append(opts, grpc.WithChainUnaryInterceptor(interceptors...))
	}

	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		return nil, nil, err
	}

	return pb.NewFlightServiceClient(conn), conn, nil
}
