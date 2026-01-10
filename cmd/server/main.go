package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/rs/cors"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/handler"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/repository"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/auth"
	googlepkg "vihi-user-service/pkg/google"
	kafkapkg "vihi-user-service/pkg/kafka"
	"vihi-user-service/pkg/ratelimit"

	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

func main() {
	// Load centralized configuration
	cfg := config.Load()

	// Initialize Redis for rate limiting
	redisClient := redis.NewClient(&redis.Options{
		Addr: cfg.RedisURL,
	})
	defer redisClient.Close()

	// Ping Redis to ensure connection
	redisCtx, redisCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		log.Printf("Warning: Failed to connect to Redis: %v. Rate limiting will be disabled.", err)
	} else {
		log.Println("Successfully connected to Redis")
	}
	redisCancel()

	// Initialize rate limiter
	limiter := ratelimit.NewLimiter(redisClient)

	var userRepo repository.UserRepository
	var sessionRepo repository.SessionRepository
	var followRepo repository.FollowRepository
	var otpRepo repository.OTPRepository
	var phoneOTPRepo repository.PhoneOTPRepository
	var blockRepo repository.BlockRepository

	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Failed to open Database: %v", err)
	}

	// Configure connection pool from config
	db.SetMaxOpenConns(cfg.DBMaxOpenConns)
	db.SetMaxIdleConns(cfg.DBMaxIdleConns)
	db.SetConnMaxLifetime(cfg.DBConnMaxLifetime)

	// Retry connecting to Database
	var pingErr error
	for i := 0; i < 5; i++ {
		pingErr = db.Ping()
		if pingErr == nil {
			break
		}
		log.Printf("Failed to ping Database (attempt %d/5): %v", i+1, pingErr)
		time.Sleep(2 * time.Second)
	}

	if pingErr != nil {
		log.Fatalf("Failed to connect to Database after retries: %v", pingErr)
	}

	log.Println("Successfully connected to Database")
	defer db.Close()

	userRepo = repository.NewUserRepository(db)
	sessionRepo = repository.NewSessionRepository(db)
	followRepo = repository.NewFollowRepository(db)
	otpRepo = repository.NewOTPRepository(db)
	phoneOTPRepo = repository.NewPhoneOTPRepository(db)
	blockRepo = repository.NewBlockRepository(db)

	// Initialize JWT manager from config
	jwtManager := auth.NewJWTManager(
		cfg.JWTSecret,
		cfg.AccessTokenExpiry,
		cfg.RefreshTokenExpiry,
	)

	// Initialize Google OAuth
	googleOAuth := googlepkg.NewGoogleOAuth(cfg.GoogleClientID, cfg.GoogleClientSecret)

	// Initialize Kafka OTP Publisher
	kafkaBrokers := strings.Split(cfg.KafkaBrokers, ",")
	emailOTPConfig := &kafkapkg.EmailOTPConfig{
		FromName:      cfg.EmailOTPFromName,
		FromEmail:     cfg.EmailOTPFromEmail,
		ExpiryMinutes: cfg.EmailOTPExpiryMinutes,
		CompanyName:   cfg.EmailOTPCompanyName,
	}
	smsOTPConfig := &kafkapkg.SMSOTPConfig{
		ExpiryMinutes: cfg.SMSOTPExpiryMinutes,
	}
	kafkaPublisher := kafkapkg.NewOTPPublisher(
		kafkaBrokers,
		cfg.KafkaEmailTopic,
		cfg.KafkaSMSTopic,
		emailOTPConfig,
		smsOTPConfig,
	)
	defer kafkaPublisher.Close()

	// Ping Kafka to ensure connection
	kafkaCtx, kafkaCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := kafkaPublisher.Ping(kafkaCtx); err != nil {
		log.Printf("Warning: Failed to connect to Kafka: %v. OTP publishing may fail.", err)
	} else {
		log.Println("Successfully connected to Kafka")
	}
	kafkaCancel()

	// Initialize service
	userService := service.NewUserService(
		userRepo,
		sessionRepo,
		followRepo,
		otpRepo,
		phoneOTPRepo,
		blockRepo,
		jwtManager,
		googleOAuth,
		kafkaPublisher,
		cfg,
	)

	// Initialize Connect-RPC handler
	userHandler := handler.NewUserHandler(userService, cfg)

	// Setup Connect interceptors using config
	// Order: Error handling → Rate limiting → Authentication
	interceptors := connect.WithInterceptors(
		middleware.NewErrorInterceptor(),
		middleware.NewRateLimitInterceptor(limiter, cfg),
		middleware.NewAuthInterceptor(cfg),
	)

	// Setup HTTP mux
	mux := http.NewServeMux()

	// Register Connect-RPC handlers
	path, connectHandler := userv1connect.NewUserServiceHandler(userHandler, interceptors)
	mux.Handle(path, connectHandler)

	// Enable reflection if configured
	if cfg.EnableReflection {
		reflector := grpcreflect.NewStaticReflector(
			userv1connect.UserServiceName,
		)
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
		log.Println("gRPC reflection enabled")
	}

	// Health check
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	// CORS middleware
	c := cors.New(cors.Options{
		AllowedOrigins: []string{"*"},
		AllowedMethods: []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{"*"},
	})

	h := c.Handler(mux)

	// Register TraceID middleware
	h = middleware.TraceIDMiddleware(h)

	// Wrap handler with h2c to support HTTP/2 for reflection endpoint
	// This is required for gRPC reflection streaming to work
	h = h2c.NewHandler(h, &http2.Server{})

	// Start server
	server := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: h,
	}

	// Graceful shutdown
	go func() {
		log.Printf("User Service starting on port %s", cfg.Port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited")
}
