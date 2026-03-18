package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "github.com/lib/pq"

	"github.com/vladosy/flight-booking/flight-service/internal/cache"
	"github.com/vladosy/flight-booking/flight-service/internal/interceptor"
	"github.com/vladosy/flight-booking/flight-service/internal/repository"
	"github.com/vladosy/flight-booking/flight-service/internal/server"
	pb "github.com/vladosy/flight-booking/pkg/flightpb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	dbURL := envOrDefault("DATABASE_URL", "postgres://flight:flight@flight-db:5432/flight?sslmode=disable")
	grpcPort := envOrDefault("GRPC_PORT", "50051")
	apiKey := envOrDefault("API_KEY", "supersecretkey")
	sentinelAddrs := envOrDefault("REDIS_SENTINEL_ADDRS", "redis-sentinel-1:26379,redis-sentinel-2:26379,redis-sentinel-3:26379")
	redisMaster := envOrDefault("REDIS_MASTER_NAME", "mymaster")
	migrationsPath := envOrDefault("MIGRATIONS_PATH", "file:///migrations")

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

	// Connect to Redis Sentinel
	addrs := strings.Split(sentinelAddrs, ",")
	redisCache := cache.New(addrs, redisMaster, 7*time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := 0; i < 15; i++ {
		if err := redisCache.Ping(ctx); err == nil {
			log.Println("[STARTUP] connected to Redis Sentinel")
			break
		} else if i == 14 {
			log.Printf("[STARTUP] WARNING: could not connect to Redis, running without cache: %v", err)
			redisCache = nil
		} else {
			log.Printf("[STARTUP] waiting for Redis... (%d/15): %v", i+1, err)
			time.Sleep(2 * time.Second)
		}
	}

	// Create gRPC server
	repo := repository.New(db)
	srv := server.New(repo, redisCache)

	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(interceptor.AuthUnaryInterceptor(apiKey)),
	)
	pb.RegisterFlightServiceServer(grpcServer, srv)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", grpcPort))
	if err != nil {
		log.Fatalf("failed to listen: %v", err)
	}

	log.Printf("[STARTUP] Flight Service listening on :%s", grpcPort)
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("failed to serve: %v", err)
	}
}

func envOrDefault(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}
