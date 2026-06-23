package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"vihi-user-service/internal/client"
	"vihi-user-service/internal/config"
	"vihi-user-service/internal/discoverysettings"
	"vihi-user-service/internal/handler"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/presence"
	"vihi-user-service/internal/repository"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/auth"
	googlepkg "vihi-user-service/pkg/google"
	natspkg "vihi-user-service/pkg/nats"
	"vihi-user-service/pkg/ratelimit"

	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

func main() {
	// Load centralized configuration
	cfg := config.Load()

	log.Printf("Auth Config: AccessTokenExpiry=%v, RefreshTokenExpiry=%v", cfg.Auth.AccessTokenExpiry, cfg.Auth.RefreshTokenExpiry)

	// Initialize Redis for rate limiting
	var redisClient *redis.Client
	redisCtx, redisCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer redisCancel()

	if cfg.Redis.Mode == "sentinel" {
		// Sentinel mode
		if len(cfg.Redis.SentinelAddrs) == 0 {
			log.Fatalf("REDIS_SENTINEL_ADDRS is required when REDIS_MODE=sentinel")
		}
		failoverOpts := &redis.FailoverOptions{
			MasterName:    cfg.Redis.MasterName,
			SentinelAddrs: cfg.Redis.SentinelAddrs,
			Password:      cfg.Redis.Password,
			DB:            cfg.Redis.DB,
		}
		// Set Sentinel password if provided (for authenticated Sentinel nodes)
		if cfg.Redis.SentinelPassword != "" {
			failoverOpts.SentinelPassword = cfg.Redis.SentinelPassword
		}
		redisClient = redis.NewFailoverClient(failoverOpts)
		log.Printf("Initialized Redis client in sentinel mode (master: %s, sentinels: %v)", cfg.Redis.MasterName, cfg.Redis.SentinelAddrs)
	} else {
		// Standalone mode
		redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
		log.Printf("Initialized Redis client in standalone mode (addr: %s)", cfg.Redis.Addr)
	}
	defer redisClient.Close()

	// Ping Redis to ensure connection
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		log.Printf("Warning: Failed to connect to Redis: %v. Rate limiting will be disabled.", err)
	} else {
		log.Println("Successfully connected to Redis")
	}

	// Initialize rate limiter
	// Initialize rate limiter
	limiter := ratelimit.NewLimiter(redisClient, cfg.Redis.KeyPrefix)

	db, err := sql.Open("postgres", cfg.GetDatabaseURL())
	if err != nil {
		log.Fatalf("Failed to open Database: %v", err)
	}

	// Configure connection pool from config
	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.ConnMaxLifetime)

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

	// Initialize Repositories
	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	sessionCache := repository.NewSessionCache(redisClient, cfg.Redis.KeyPrefix)
	followRepo := repository.NewFollowRepository(db)
	otpRepo := repository.NewOTPRepository(db)
	phoneOTPRepo := repository.NewPhoneOTPRepository(db)
	blockRepo := repository.NewBlockRepository(db)
	supportTicketRepo := repository.NewSupportTicketRepository(db)
	appPolicyService := service.NewAppUpdatePolicyService(repository.NewAppUpdatePolicyRepository(db))
	supportUploadCache := repository.NewSupportUploadSessionCache(redisClient, cfg.Redis.KeyPrefix)
	providerProfileRepo := repository.NewProviderProfileRepository(db)
	servicePackageRepo := repository.NewServicePackageRepository(db)
	savedProviderRepo := repository.NewSavedProviderRepository(db)
	clientAddressRepo := repository.NewClientAddressRepository(db)
	servedAreaRepo := repository.NewServedAreaRepository(db)
	presenceRepo := presence.NewRepository(db)
	discoverySettingsRepo := discoverysettings.NewRepository(db)
	presenceHub := presence.NewHub()
	presenceService := presence.NewService(presenceRepo, presenceHub, redisClient, cfg.Redis.KeyPrefix)
	gigClient := client.NewGigClient(cfg.Gig.BaseURL, cfg.Gig.Timeout)

	// Initialize JWT Manager
	jwtManager := auth.NewJWTManager(cfg.Auth.JWTSecret, cfg.Auth.AccessTokenExpiry, cfg.Auth.RefreshTokenExpiry)

	// Initialize Google OAuth
	googleOAuth := googlepkg.NewGoogleOAuth(cfg.Auth.GoogleClientID, cfg.Auth.GoogleClientSecret)

	// Initialize NATS OTP Publisher
	emailOTPConfig := &natspkg.EmailOTPConfig{
		FromName:      cfg.OTP.EmailFromName,
		FromEmail:     cfg.OTP.EmailFromEmail,
		ExpiryMinutes: cfg.OTP.ExpiryMinutes, // Using shared minutes
		CompanyName:   cfg.OTP.EmailCompanyName,
	}
	smsOTPConfig := &natspkg.SMSOTPConfig{
		ExpiryMinutes: cfg.OTP.ExpiryMinutes, // Using shared minutes
	}
	natsPublisher, err := natspkg.NewPublisher(
		cfg.NATS.Servers,
		cfg.NATS.AuthToken,
		cfg.NATS.EmailSubject,
		cfg.NATS.SMSSubject,
		cfg.NATS.UserEventSubject,
		emailOTPConfig,
		smsOTPConfig,
	)
	if err != nil {
		log.Fatalf("Failed to initialize NATS publisher: %v", err)
	}
	defer natsPublisher.Close()

	// Ping NATS to ensure connection
	natsCtx, natsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := natsPublisher.Ping(natsCtx); err != nil {
		log.Printf("Warning: Failed to connect to NATS: %v. OTP publishing may fail.", err)
	} else {
		log.Println("Successfully connected to NATS")
	}
	natsCancel()
	discoverySettingsService := discoverysettings.NewService(discoverySettingsRepo, natsPublisher)

	// Initialize S3 Client
	s3Config, err := awsconfig.LoadDefaultConfig(context.TODO(),
		awsconfig.WithRegion(cfg.Storage.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cfg.Storage.AccessKey,
			cfg.Storage.SecretKey,
			"",
		)),
	)
	if err != nil {
		log.Fatalf("Failed to load AWS config: %v", err)
	}

	var s3Client *s3.Client
	if cfg.Storage.Endpoint != "" {
		s3Client = s3.NewFromConfig(s3Config, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(cfg.Storage.Endpoint)
			o.UsePathStyle = true
		})
	} else {
		s3Client = s3.NewFromConfig(s3Config)
	}

	// Initialize Service
	userService := service.NewUserService(
		userRepo,
		sessionRepo,
		sessionCache,
		followRepo,
		otpRepo,
		phoneOTPRepo,
		blockRepo,
		jwtManager,
		googleOAuth,
		natsPublisher,
		s3Client,
		gigClient,
		cfg,
	)
	userService.SetPresenceHooks(presenceService)
	userService.SetSupportTicketDependencies(supportTicketRepo, supportUploadCache)
	userService.SetProviderAccountDependencies(providerProfileRepo, servicePackageRepo, savedProviderRepo, clientAddressRepo)
	userService.SetServiceabilityDependencies(servedAreaRepo)

	serviceCtx, serviceCancel := context.WithCancel(context.Background())
	defer serviceCancel()
	presenceService.Start(serviceCtx)
	accountDeletionConsumer, err := natspkg.StartAccountDeletionCleanupConsumer(
		serviceCtx,
		cfg.NATS.Servers,
		cfg.NATS.AuthToken,
		cfg.NATS.UserEventSubject,
		"vihi-user-service-account-deletion",
		func(ctx context.Context, event natspkg.AccountDeletionCleanupCompleted) error {
			return userService.HandleAccountDeletionCleanupCompleted(ctx, event.UserID, event.DeletionJobID, event.ServiceName)
		},
	)
	if err != nil {
		log.Printf("Warning: account deletion cleanup consumer disabled: %v", err)
	} else {
		defer accountDeletionConsumer.Close()
		log.Println("Started account deletion cleanup consumer")
	}

	// Initialize Interceptors
	interceptors := []connect.Interceptor{
		middleware.NewErrorInterceptor(),                 // Re-added as it was in the original code
		middleware.NewRateLimitInterceptor(limiter, cfg), // Changed to use limiter and cfg
		middleware.NewAuthInterceptor(cfg),               // Auth interceptor for JWT validation
	}

	// Create Connect Handler
	path, userH := userv1connect.NewUserServiceHandler(
		handler.NewUserHandler(userService, presenceService, discoverySettingsService, gigClient, cfg, appPolicyService),
		connect.WithInterceptors(interceptors...),
	)

	// Create Internal User Service Handler (service-to-service only)
	internalUserHandler := handler.NewInternalUserServiceHandler(userService, presenceService, discoverySettingsService, gigClient, cfg, appPolicyService)
	internalPath, internalH := userv1connect.NewInternalUserServiceHandler(
		internalUserHandler,
		connect.WithInterceptors(interceptors...),
	)

	// Register reflection service on gRPC (both public and internal for service discovery)
	reflector := grpcreflect.NewStaticReflector(
		userv1connect.UserServiceName,
		userv1connect.InternalUserServiceName,
	)
	mux := http.NewServeMux()
	mux.Handle(path, userH)
	mux.Handle(internalPath, internalH)

	// Enable reflection if configured
	if cfg.Service.EnableReflection {
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
		log.Println("gRPC reflection enabled")
	}

	// Health check
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})
	mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		checks := []readinessCheck{
			readyCheck("database", pingReady(r.Context(), db.PingContext)),
			readyCheck("redis", func() error {
				ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
				defer cancel()
				return redisClient.Ping(ctx).Err()
			}),
		}
		writeReadiness(w, checks)
	})

	// Note: CORS is handled by the gateway - this service is not directly exposed to browsers
	// All client requests go through gateway which handles CORS headers

	// Use h2c so we can serve HTTP/2 without TLS (for development/internal communication)
	serverPort := cfg.Server.Port
	addr := fmt.Sprintf("0.0.0.0:%s", serverPort)
	log.Printf("Starting User Service on %s", addr)

	srv := &http.Server{
		Addr: addr,
		// Wrapper for h2c to support HTTP/2 over cleartext
		Handler:           h2c.NewHandler(mux, &http2.Server{}),
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
	}

	// Start background cleanup goroutine for expired sessions and OTPs
	cleanupTicker := time.NewTicker(1 * time.Hour)
	go func() {
		if err := userService.ProcessDueAccountDeletionJobs(context.Background(), 50); err != nil {
			log.Printf("Failed to process due account deletion jobs on startup: %v", err)
		}
	}()
	go func() {
		for range cleanupTicker.C {
			ctx := context.Background()
			if err := sessionRepo.DeleteExpired(ctx); err != nil {
				log.Printf("Failed to cleanup expired sessions: %v", err)
			}
			if err := otpRepo.DeleteExpired(ctx); err != nil {
				log.Printf("Failed to cleanup expired OTPs: %v", err)
			}
			if err := phoneOTPRepo.DeleteExpired(ctx); err != nil {
				log.Printf("Failed to cleanup expired phone OTPs: %v", err)
			}
			if err := userService.ProcessDueAccountDeletionJobs(ctx, 50); err != nil {
				log.Printf("Failed to process due account deletion jobs: %v", err)
			}
			log.Println("Completed periodic cleanup of expired sessions and OTPs")
		}
	}()

	// Graceful Shutdown
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to serve: %v", err)
		}
	}()

	// Wait for interrupt signal to gracefully shutdown the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout) // Changed ctx, cancel to shutdownCtx, shutdownCancel
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	// Stop cleanup ticker
	cleanupTicker.Stop()
	serviceCancel()

	log.Println("Server exiting")
}

type readinessCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type readinessResponse struct {
	Status string           `json:"status"`
	Checks []readinessCheck `json:"checks"`
}

func readyCheck(name string, fn func() error) readinessCheck {
	if err := fn(); err != nil {
		return readinessCheck{Name: name, Status: "fail", Detail: err.Error()}
	}
	return readinessCheck{Name: name, Status: "ok"}
}

func pingReady(ctx context.Context, fn func(context.Context) error) func() error {
	return func() error {
		readyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return fn(readyCtx)
	}
}

func checkHTTPDependency(ctx context.Context, baseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/health", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}

func writeReadiness(w http.ResponseWriter, checks []readinessCheck) {
	status := http.StatusOK
	body := readinessResponse{Status: "ok", Checks: checks}
	for _, check := range checks {
		if check.Status != "ok" {
			status = http.StatusServiceUnavailable
			body.Status = "fail"
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
