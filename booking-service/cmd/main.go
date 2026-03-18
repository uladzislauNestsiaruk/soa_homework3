package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "github.com/lib/pq"

	"github.com/vladosy/flight-booking/booking-service/internal/grpcclient"
	"github.com/vladosy/flight-booking/booking-service/internal/handler"
	"github.com/vladosy/flight-booking/booking-service/internal/middleware"
	"github.com/vladosy/flight-booking/booking-service/internal/repository"
)

func main() {
	dbURL := envOrDefault("DATABASE_URL", "postgres://booking:booking@booking-db:5432/booking?sslmode=disable")
	httpPort := envOrDefault("HTTP_PORT", "8080")
	flightServiceAddr := envOrDefault("FLIGHT_SERVICE_ADDR", "flight-service:50051")
	apiKey := envOrDefault("API_KEY", "supersecretkey")
	migrationsPath := envOrDefault("MIGRATIONS_PATH", "file:///migrations")

	// Circuit breaker config from env
	cbThreshold := envOrDefaultInt("CB_FAILURE_THRESHOLD", 5)
	cbTimeout := envOrDefaultDuration("CB_TIMEOUT", 15*time.Second)

	// Retry config
	retryMax := envOrDefaultInt("RETRY_MAX_ATTEMPTS", 3)
	retryBaseDelay := envOrDefaultDuration("RETRY_BASE_DELAY", 100*time.Millisecond)

	// Connect to PostgreSQL with retries
	var db *sql.DB
	var err error
	for i := 0; i < 30; i++ {
		db, err = sql.Open("postgres", dbURL)
		if err == nil {
			err = db.Ping()
		}
		if err == nil {
			break
		}
		log.Printf("[STARTUP] waiting for database... (%d/30): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("failed to connect to database: %v", err)
	}
	defer db.Close()
	log.Println("[STARTUP] connected to PostgreSQL")

	// Run migrations
	driver, err := postgres.WithInstance(db, &postgres.Config{})
	if err != nil {
		log.Fatalf("failed to create migration driver: %v", err)
	}
	m, err := migrate.NewWithDatabaseInstance(migrationsPath, "postgres", driver)
	if err != nil {
		log.Fatalf("failed to create migrator: %v", err)
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		log.Fatalf("migration failed: %v", err)
	}
	log.Println("[STARTUP] migrations applied")

	// Create circuit breaker and retry interceptors
	cb := middleware.NewCircuitBreaker(cbThreshold, cbTimeout)
	retryInterceptor := middleware.RetryInterceptor(retryMax, retryBaseDelay)

	// Connect to Flight Service via gRPC
	flightClient, conn, err := grpcclient.NewFlightServiceClient(
		flightServiceAddr,
		apiKey,
		cb.UnaryClientInterceptor(), // outer: circuit breaker
		retryInterceptor,            // inner: retry
	)
	if err != nil {
		log.Fatalf("failed to connect to flight service: %v", err)
	}
	defer conn.Close()
	log.Printf("[STARTUP] connected to Flight Service at %s", flightServiceAddr)

	// Set up HTTP server
	repo := repository.New(db)
	h := handler.New(repo, flightClient)

	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	log.Printf("[STARTUP] Booking Service listening on :%s", httpPort)
	if err := http.ListenAndServe(fmt.Sprintf(":%s", httpPort), mux); err != nil {
		log.Fatalf("failed to start server: %v", err)
	}
}

func envOrDefault(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func envOrDefaultInt(key string, defaultVal int) int {
	if val := os.Getenv(key); val != "" {
		if n, err := strconv.Atoi(val); err == nil {
			return n
		}
	}
	return defaultVal
}

func envOrDefaultDuration(key string, defaultVal time.Duration) time.Duration {
	if val := os.Getenv(key); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
	}
	return defaultVal
}
