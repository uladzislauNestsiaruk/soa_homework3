package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Flight struct {
	ID             int64
	FlightNumber   string
	Airline        string
	Origin         string
	Destination    string
	DepartureTime  time.Time
	ArrivalTime    time.Time
	TotalSeats     int32
	AvailableSeats int32
	Price          float64
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type SeatReservation struct {
	ID        int64
	FlightID  int64
	BookingID string
	SeatCount int32
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Repository struct {
	db *sql.DB
}

func New(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) SearchFlights(ctx context.Context, origin, destination string, date *time.Time) ([]Flight, error) {
	var rows *sql.Rows
	var err error

	if date != nil {
		rows, err = r.db.QueryContext(ctx,
			`SELECT id, flight_number, airline, origin, destination, departure_time, arrival_time,
			        total_seats, available_seats, price, status
			 FROM flights
			 WHERE origin = $1 AND destination = $2 AND flight_date(departure_time) = $3::date AND status = 'SCHEDULED'
			 ORDER BY departure_time`,
			origin, destination, *date)
	} else {
		rows, err = r.db.QueryContext(ctx,
			`SELECT id, flight_number, airline, origin, destination, departure_time, arrival_time,
			        total_seats, available_seats, price, status
			 FROM flights
			 WHERE origin = $1 AND destination = $2 AND status = 'SCHEDULED'
			 ORDER BY departure_time`,
			origin, destination)
	}
	if err != nil {
		return nil, fmt.Errorf("query flights: %w", err)
	}
	defer rows.Close()

	var flights []Flight
	for rows.Next() {
		var f Flight
		if err := rows.Scan(&f.ID, &f.FlightNumber, &f.Airline, &f.Origin, &f.Destination,
			&f.DepartureTime, &f.ArrivalTime, &f.TotalSeats, &f.AvailableSeats, &f.Price, &f.Status); err != nil {
			return nil, fmt.Errorf("scan flight: %w", err)
		}
		flights = append(flights, f)
	}
	return flights, rows.Err()
}

func (r *Repository) GetFlight(ctx context.Context, id int64) (*Flight, error) {
	var f Flight
	err := r.db.QueryRowContext(ctx,
		`SELECT id, flight_number, airline, origin, destination, departure_time, arrival_time,
		        total_seats, available_seats, price, status
		 FROM flights WHERE id = $1`, id).
		Scan(&f.ID, &f.FlightNumber, &f.Airline, &f.Origin, &f.Destination,
			&f.DepartureTime, &f.ArrivalTime, &f.TotalSeats, &f.AvailableSeats, &f.Price, &f.Status)
	if err == sql.ErrNoRows {
		return nil, status.Error(codes.NotFound, "flight not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get flight: %w", err)
	}
	return &f, nil
}

func (r *Repository) ReserveSeats(ctx context.Context, flightID int64, seatCount int32, bookingID string) (*SeatReservation, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Idempotency: check if reservation already exists for this booking
	var existing SeatReservation
	err = tx.QueryRowContext(ctx,
		`SELECT id, flight_id, booking_id, seat_count, status, created_at
		 FROM seat_reservations WHERE booking_id = $1`, bookingID).
		Scan(&existing.ID, &existing.FlightID, &existing.BookingID, &existing.SeatCount, &existing.Status, &existing.CreatedAt)
	if err == nil {
		// Already reserved — return existing (idempotent)
		return &existing, nil
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("check existing reservation: %w", err)
	}

	// Lock the flight row with SELECT FOR UPDATE
	var availableSeats int32
	var flightStatus string
	err = tx.QueryRowContext(ctx,
		`SELECT available_seats, status FROM flights WHERE id = $1 FOR UPDATE`, flightID).
		Scan(&availableSeats, &flightStatus)
	if err == sql.ErrNoRows {
		return nil, status.Error(codes.NotFound, "flight not found")
	}
	if err != nil {
		return nil, fmt.Errorf("lock flight: %w", err)
	}

	if flightStatus != "SCHEDULED" {
		return nil, status.Error(codes.FailedPrecondition, "flight is not scheduled")
	}

	if availableSeats < seatCount {
		return nil, status.Error(codes.ResourceExhausted, fmt.Sprintf("not enough seats: requested %d, available %d", seatCount, availableSeats))
	}

	// Decrease available seats
	_, err = tx.ExecContext(ctx,
		`UPDATE flights SET available_seats = available_seats - $1, updated_at = NOW() WHERE id = $2`,
		seatCount, flightID)
	if err != nil {
		return nil, fmt.Errorf("update seats: %w", err)
	}

	// Create reservation
	var res SeatReservation
	err = tx.QueryRowContext(ctx,
		`INSERT INTO seat_reservations (flight_id, booking_id, seat_count, status)
		 VALUES ($1, $2, $3, 'ACTIVE')
		 RETURNING id, flight_id, booking_id, seat_count, status, created_at`,
		flightID, bookingID, seatCount).
		Scan(&res.ID, &res.FlightID, &res.BookingID, &res.SeatCount, &res.Status, &res.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("create reservation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return &res, nil
}

func (r *Repository) ReleaseReservation(ctx context.Context, bookingID string) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Find active reservation
	var resID, flightID int64
	var seatCount int32
	err = tx.QueryRowContext(ctx,
		`SELECT id, flight_id, seat_count FROM seat_reservations
		 WHERE booking_id = $1 AND status = 'ACTIVE'
		 FOR UPDATE`, bookingID).
		Scan(&resID, &flightID, &seatCount)
	if err == sql.ErrNoRows {
		return 0, status.Error(codes.NotFound, "active reservation not found")
	}
	if err != nil {
		return 0, fmt.Errorf("find reservation: %w", err)
	}

	// Return seats to flight
	_, err = tx.ExecContext(ctx,
		`UPDATE flights SET available_seats = available_seats + $1, updated_at = NOW() WHERE id = $2`,
		seatCount, flightID)
	if err != nil {
		return 0, fmt.Errorf("return seats: %w", err)
	}

	// Mark reservation as released
	_, err = tx.ExecContext(ctx,
		`UPDATE seat_reservations SET status = 'RELEASED', updated_at = NOW() WHERE id = $1`, resID)
	if err != nil {
		return 0, fmt.Errorf("release reservation: %w", err)
	}

	return flightID, tx.Commit()
}
