package handler

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/vladosy/flight-booking/booking-service/internal/repository"
	pb "github.com/vladosy/flight-booking/pkg/flightpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Handler struct {
	repo         *repository.Repository
	flightClient pb.FlightServiceClient
}

func New(repo *repository.Repository, flightClient pb.FlightServiceClient) *Handler {
	return &Handler{repo: repo, flightClient: flightClient}
}

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /flights", h.SearchFlights)
	mux.HandleFunc("GET /flights/{id}", h.GetFlight)
	mux.HandleFunc("POST /bookings", h.CreateBooking)
	mux.HandleFunc("GET /bookings/{id}", h.GetBooking)
	mux.HandleFunc("POST /bookings/{id}/cancel", h.CancelBooking)
	mux.HandleFunc("GET /bookings", h.ListBookings)
}

type FlightResponse struct {
	ID             int64   `json:"id"`
	FlightNumber   string  `json:"flight_number"`
	Airline        string  `json:"airline"`
	Origin         string  `json:"origin"`
	Destination    string  `json:"destination"`
	DepartureTime  string  `json:"departure_time"`
	ArrivalTime    string  `json:"arrival_time"`
	TotalSeats     int32   `json:"total_seats"`
	AvailableSeats int32   `json:"available_seats"`
	Price          float64 `json:"price"`
	Status         string  `json:"status"`
}

func protoFlightToResponse(f *pb.Flight) FlightResponse {
	return FlightResponse{
		ID:             f.Id,
		FlightNumber:   f.FlightNumber,
		Airline:        f.Airline,
		Origin:         f.Origin,
		Destination:    f.Destination,
		DepartureTime:  f.DepartureTime.AsTime().Format(time.RFC3339),
		ArrivalTime:    f.ArrivalTime.AsTime().Format(time.RFC3339),
		TotalSeats:     f.TotalSeats,
		AvailableSeats: f.AvailableSeats,
		Price:          f.Price,
		Status:         f.Status.String(),
	}
}

func (h *Handler) SearchFlights(w http.ResponseWriter, r *http.Request) {
	origin := r.URL.Query().Get("origin")
	destination := r.URL.Query().Get("destination")

	if origin == "" || destination == "" {
		writeError(w, http.StatusBadRequest, "origin and destination are required")
		return
	}

	req := &pb.SearchFlightsRequest{
		Origin:      origin,
		Destination: destination,
	}

	if dateStr := r.URL.Query().Get("date"); dateStr != "" {
		t, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid date format, use YYYY-MM-DD")
			return
		}
		req.Date = timestamppb.New(t)
	}

	resp, err := h.flightClient.SearchFlights(r.Context(), req)
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	flights := make([]FlightResponse, len(resp.Flights))
	for i, f := range resp.Flights {
		flights[i] = protoFlightToResponse(f)
	}

	writeJSON(w, http.StatusOK, flights)
}

func (h *Handler) GetFlight(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id := parseID(idStr)
	if id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid flight id")
		return
	}

	resp, err := h.flightClient.GetFlight(r.Context(), &pb.GetFlightRequest{Id: id})
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, protoFlightToResponse(resp.Flight))
}

type CreateBookingRequest struct {
	UserID         string `json:"user_id"`
	FlightID       int64  `json:"flight_id"`
	PassengerName  string `json:"passenger_name"`
	PassengerEmail string `json:"passenger_email"`
	SeatCount      int32  `json:"seat_count"`
}

func (h *Handler) CreateBooking(w http.ResponseWriter, r *http.Request) {
	var req CreateBookingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.UserID == "" || req.FlightID <= 0 || req.PassengerName == "" || req.PassengerEmail == "" || req.SeatCount <= 0 {
		writeError(w, http.StatusBadRequest, "all fields are required and must be valid")
		return
	}

	// Step 1: Get flight info (including price)
	flightResp, err := h.flightClient.GetFlight(r.Context(), &pb.GetFlightRequest{Id: req.FlightID})
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	// Step 2: Generate booking ID before reservation (for idempotency)
	bookingID := uuid.New().String()

	// Step 3: Reserve seats via gRPC
	_, err = h.flightClient.ReserveSeats(r.Context(), &pb.ReserveSeatsRequest{
		FlightId:  req.FlightID,
		SeatCount: req.SeatCount,
		BookingId: bookingID,
	})
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	// Step 4: Calculate price and create booking
	totalPrice := float64(req.SeatCount) * flightResp.Flight.Price

	booking := &repository.Booking{
		ID:             bookingID,
		UserID:         req.UserID,
		FlightID:       req.FlightID,
		PassengerName:  req.PassengerName,
		PassengerEmail: req.PassengerEmail,
		SeatCount:      req.SeatCount,
		TotalPrice:     totalPrice,
		Status:         "CONFIRMED",
	}

	if err := h.repo.CreateBooking(r.Context(), booking); err != nil {
		// Booking creation failed — attempt to release reservation
		log.Printf("[BOOKING] failed to create booking, releasing reservation: %v", err)
		_, releaseErr := h.flightClient.ReleaseReservation(r.Context(), &pb.ReleaseReservationRequest{
			BookingId: bookingID,
		})
		if releaseErr != nil {
			log.Printf("[BOOKING] failed to release reservation: %v", releaseErr)
		}
		writeError(w, http.StatusInternalServerError, "failed to create booking")
		return
	}

	log.Printf("[BOOKING] created booking %s for flight %d, %d seats, total %.2f",
		bookingID, req.FlightID, req.SeatCount, totalPrice)

	// Fetch the created booking to include timestamps
	created, _ := h.repo.GetBooking(r.Context(), bookingID)
	if created != nil {
		writeJSON(w, http.StatusCreated, created)
	} else {
		writeJSON(w, http.StatusCreated, booking)
	}
}

func (h *Handler) GetBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "booking id is required")
		return
	}

	booking, err := h.repo.GetBooking(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if booking == nil {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}

	writeJSON(w, http.StatusOK, booking)
}

func (h *Handler) CancelBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "booking id is required")
		return
	}

	// Get booking first to verify it exists and is confirmed
	booking, err := h.repo.GetBooking(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if booking == nil {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}
	if booking.Status != "CONFIRMED" {
		writeError(w, http.StatusConflict, "booking is not in CONFIRMED status")
		return
	}

	// Release reservation in Flight Service
	_, err = h.flightClient.ReleaseReservation(r.Context(), &pb.ReleaseReservationRequest{
		BookingId: id,
	})
	if err != nil {
		st, ok := status.FromError(err)
		if ok && st.Code() == codes.NotFound {
			log.Printf("[BOOKING] reservation not found for booking %s, proceeding with cancellation", id)
		} else {
			writeGRPCError(w, err)
			return
		}
	}

	// Cancel booking in DB
	if err := h.repo.CancelBooking(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to cancel booking")
		return
	}

	log.Printf("[BOOKING] cancelled booking %s", id)

	// Return updated booking
	updated, _ := h.repo.GetBooking(r.Context(), id)
	if updated != nil {
		writeJSON(w, http.StatusOK, updated)
	} else {
		writeJSON(w, http.StatusOK, map[string]string{"status": "CANCELLED"})
	}
}

func (h *Handler) ListBookings(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "user_id is required")
		return
	}

	bookings, err := h.repo.ListBookings(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if bookings == nil {
		bookings = []repository.Booking{}
	}

	writeJSON(w, http.StatusOK, bookings)
}

// Helpers

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeGRPCError(w http.ResponseWriter, err error) {
	st, ok := status.FromError(err)
	if !ok {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	switch st.Code() {
	case codes.NotFound:
		writeError(w, http.StatusNotFound, st.Message())
	case codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, st.Message())
	case codes.ResourceExhausted:
		writeError(w, http.StatusConflict, st.Message())
	case codes.FailedPrecondition:
		writeError(w, http.StatusConflict, st.Message())
	case codes.Unauthenticated:
		writeError(w, http.StatusUnauthorized, st.Message())
	case codes.Unavailable:
		writeError(w, http.StatusServiceUnavailable, st.Message())
	default:
		writeError(w, http.StatusInternalServerError, st.Message())
	}
}

func parseID(s string) int64 {
	var id int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		id = id*10 + int64(c-'0')
	}
	return id
}
