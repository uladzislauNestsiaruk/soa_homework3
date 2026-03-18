package server

import (
	"context"
	"log"
	"time"

	"github.com/vladosy/flight-booking/flight-service/internal/cache"
	"github.com/vladosy/flight-booking/flight-service/internal/repository"
	pb "github.com/vladosy/flight-booking/pkg/flightpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type FlightServer struct {
	pb.UnimplementedFlightServiceServer
	repo  *repository.Repository
	cache *cache.RedisCache
}

func New(repo *repository.Repository, c *cache.RedisCache) *FlightServer {
	return &FlightServer{repo: repo, cache: c}
}

func (s *FlightServer) SearchFlights(ctx context.Context, req *pb.SearchFlightsRequest) (*pb.SearchFlightsResponse, error) {
	if req.Origin == "" || req.Destination == "" {
		return nil, status.Error(codes.InvalidArgument, "origin and destination are required")
	}

	dateStr := ""
	var datePtr *time.Time
	if req.Date != nil {
		t := req.Date.AsTime()
		datePtr = &t
		dateStr = t.Format("2006-01-02")
	}

	// Check cache
	if s.cache != nil {
		if data, ok := s.cache.GetSearchResults(ctx, req.Origin, req.Destination, dateStr); ok {
			var flights []repository.Flight
			if err := cache.UnmarshalJSON(data, &flights); err == nil {
				return &pb.SearchFlightsResponse{Flights: flightsToProto(flights)}, nil
			}
		}
	}

	flights, err := s.repo.SearchFlights(ctx, req.Origin, req.Destination, datePtr)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "search flights: %v", err)
	}

	// Store in cache
	if s.cache != nil {
		if data, err := cache.MarshalJSON(flights); err == nil {
			s.cache.SetSearchResults(ctx, req.Origin, req.Destination, dateStr, data)
		}
	}

	return &pb.SearchFlightsResponse{Flights: flightsToProto(flights)}, nil
}

func (s *FlightServer) GetFlight(ctx context.Context, req *pb.GetFlightRequest) (*pb.GetFlightResponse, error) {
	if req.Id <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid flight id")
	}

	// Check cache
	if s.cache != nil {
		if data, ok := s.cache.GetFlight(ctx, req.Id); ok {
			var f repository.Flight
			if err := cache.UnmarshalJSON(data, &f); err == nil {
				return &pb.GetFlightResponse{Flight: flightToProto(&f)}, nil
			}
		}
	}

	f, err := s.repo.GetFlight(ctx, req.Id)
	if err != nil {
		return nil, err
	}

	// Store in cache
	if s.cache != nil {
		if data, err := cache.MarshalJSON(f); err == nil {
			s.cache.SetFlight(ctx, req.Id, data)
		}
	}

	return &pb.GetFlightResponse{Flight: flightToProto(f)}, nil
}

func (s *FlightServer) ReserveSeats(ctx context.Context, req *pb.ReserveSeatsRequest) (*pb.ReserveSeatsResponse, error) {
	if req.FlightId <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid flight id")
	}
	if req.SeatCount <= 0 {
		return nil, status.Error(codes.InvalidArgument, "seat count must be positive")
	}
	if req.BookingId == "" {
		return nil, status.Error(codes.InvalidArgument, "booking id is required")
	}

	res, err := s.repo.ReserveSeats(ctx, req.FlightId, req.SeatCount, req.BookingId)
	if err != nil {
		return nil, err
	}

	// Invalidate caches
	if s.cache != nil {
		s.cache.InvalidateFlight(ctx, req.FlightId)
		s.cache.InvalidateSearches(ctx)
	}

	log.Printf("[FLIGHT] reserved %d seats on flight %d for booking %s", req.SeatCount, req.FlightId, req.BookingId)

	return &pb.ReserveSeatsResponse{
		ReservationId: res.ID,
		Status:        pb.ReservationStatus_RESERVATION_STATUS_ACTIVE,
	}, nil
}

func (s *FlightServer) ReleaseReservation(ctx context.Context, req *pb.ReleaseReservationRequest) (*pb.ReleaseReservationResponse, error) {
	if req.BookingId == "" {
		return nil, status.Error(codes.InvalidArgument, "booking id is required")
	}

	flightID, err := s.repo.ReleaseReservation(ctx, req.BookingId)
	if err != nil {
		return nil, err
	}

	// Invalidate caches
	if s.cache != nil {
		s.cache.InvalidateFlight(ctx, flightID)
		s.cache.InvalidateSearches(ctx)
	}

	log.Printf("[FLIGHT] released reservation for booking %s", req.BookingId)

	return &pb.ReleaseReservationResponse{Success: true}, nil
}

func flightToProto(f *repository.Flight) *pb.Flight {
	return &pb.Flight{
		Id:             f.ID,
		FlightNumber:   f.FlightNumber,
		Airline:        f.Airline,
		Origin:         f.Origin,
		Destination:    f.Destination,
		DepartureTime:  timestamppb.New(f.DepartureTime),
		ArrivalTime:    timestamppb.New(f.ArrivalTime),
		TotalSeats:     f.TotalSeats,
		AvailableSeats: f.AvailableSeats,
		Price:          f.Price,
		Status:         flightStatusToProto(f.Status),
	}
}

func flightsToProto(flights []repository.Flight) []*pb.Flight {
	result := make([]*pb.Flight, len(flights))
	for i := range flights {
		result[i] = flightToProto(&flights[i])
	}
	return result
}

func flightStatusToProto(s string) pb.FlightStatus {
	switch s {
	case "SCHEDULED":
		return pb.FlightStatus_FLIGHT_STATUS_SCHEDULED
	case "DEPARTED":
		return pb.FlightStatus_FLIGHT_STATUS_DEPARTED
	case "CANCELLED":
		return pb.FlightStatus_FLIGHT_STATUS_CANCELLED
	case "COMPLETED":
		return pb.FlightStatus_FLIGHT_STATUS_COMPLETED
	default:
		return pb.FlightStatus_FLIGHT_STATUS_UNSPECIFIED
	}
}
