package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"vihi-user-service/internal/client"
	"vihi-user-service/internal/config"
	"vihi-user-service/internal/handler"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/presence"
	"vihi-user-service/internal/repository"
	"vihi-user-service/internal/service"
	verificationaccountdeletion "vihi-user-service/internal/verification/accountdeletion"
	verificationclient "vihi-user-service/internal/verification/client"
	verificationconfig "vihi-user-service/internal/verification/config"
	verificationevents "vihi-user-service/internal/verification/events"
	verificationhandler "vihi-user-service/internal/verification/handler"
	verificationmiddleware "vihi-user-service/internal/verification/middleware"
	verificationrepo "vihi-user-service/internal/verification/repository"
	verificationservice "vihi-user-service/internal/verification/service"
	verificationstorage "vihi-user-service/internal/verification/storage"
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
	presenceHub := presence.NewHub()
	presenceService := presence.NewService(presenceRepo, presenceHub, redisClient, cfg.Redis.KeyPrefix)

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
		nil, // block-policy checker unused (no marketplace-side block enforcement)
		cfg,
	)
	userService.SetPresenceHooks(presenceService)
	userService.SetSupportTicketDependencies(supportTicketRepo, supportUploadCache)
	userService.SetProviderAccountDependencies(providerProfileRepo, servicePackageRepo, savedProviderRepo, clientAddressRepo)
	userService.SetServiceabilityDependencies(servedAreaRepo)
	// Catalog-item price-cap validation (provider packages → booking-service caps).
	userService.SetCatalogItemResolver(
		client.NewBookingCatalogClient(cfg.Clients.BookingServiceURL, cfg.Service.ServiceName, cfg.Clients.Timeout),
	)
	log.Printf("Booking catalog client initialized: %s", cfg.Clients.BookingServiceURL)
	// Identity-verification gate for SubmitProviderApplication (selfie + Aadhaar).
	userService.SetVerificationResolver(
		client.NewVerificationClient(cfg.Clients.VerificationServiceURL, cfg.Service.ServiceName, cfg.Clients.Timeout),
	)
	log.Printf("Verification client initialized: %s", cfg.Clients.VerificationServiceURL)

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

	// ===== Verification domain (merged from vihi-verification-service) =====
	// The verification stack keeps its own configuration (VERIFICATION_* /
	// DIGIO_* / AI_SERVICE_URL env names unchanged) and its OWN database
	// (vihi_verification_db) behind a second connection pool.
	verificationCfg, err := verificationconfig.Load()
	if err != nil {
		log.Fatalf("Failed to load verification configuration: %v", err)
	}
	verificationDB, err := connectVerificationDB(verificationCfg.Database)
	if err != nil {
		log.Fatalf("Failed to connect to verification database: %v", err)
	}
	defer verificationDB.Close()
	log.Println("Successfully connected to verification database")

	verificationArtifactStore, err := verificationstorage.NewClient(verificationstorage.ClientConfig{
		Endpoint:        verificationCfg.ArtifactStorage.Endpoint,
		Region:          verificationCfg.ArtifactStorage.Region,
		AccessKeyID:     verificationCfg.ArtifactStorage.AccessKeyID,
		SecretAccessKey: verificationCfg.ArtifactStorage.SecretAccessKey,
		Bucket:          verificationCfg.ArtifactStorage.Bucket,
		UsePathStyle:    verificationCfg.ArtifactStorage.UsePathStyle,
		UploadExpiry:    verificationCfg.ArtifactStorage.UploadExpiry,
	})
	if err != nil {
		log.Fatalf("Failed to initialize verification artifact storage: %v", err)
	}

	verificationRepository := verificationrepo.NewVerificationRepository(verificationDB)
	verificationAIClient := verificationclient.NewAIClient(verificationCfg.AI.BaseURL, verificationCfg.AI.Timeout)
	verificationDigioClient := verificationclient.NewDigioClient(verificationCfg.Digio.BaseURL, verificationCfg.Digio.FrontendBaseURL, verificationCfg.Digio.ClientID, verificationCfg.Digio.ClientSecret, 15*time.Second)
	// USER_SERVICE_URL defaults to self (http://localhost:8001) now that both
	// domains share one binary; the client is kept as-is (no logic refactor).
	verificationUserClient := verificationclient.NewUserClient(verificationCfg.User.BaseURL, verificationCfg.User.Timeout)
	verificationSvc := verificationservice.NewVerificationService(verificationRepository, verificationCfg, verificationArtifactStore, verificationAIClient, verificationDigioClient, verificationUserClient)

	// The verification NATS event bridge, account-deletion worker and
	// retention/reaper loops are constructed here but only STARTED once the
	// HTTP listener is accepting connections (see below): verification's
	// UserClient now calls this same binary over localhost, so consuming
	// events before the server listens would fail those in-process calls.
	verificationEventBridge := verificationevents.NewNATSBridge(verificationCfg.NATS, verificationSvc)
	verificationDeletionWorker := verificationaccountdeletion.NewWorker(verificationDB, verificationArtifactStore, verificationCfg.NATS.Servers, verificationCfg.NATS.AuthToken, verificationCfg.NATS.Subjects.UserEvents)
	// Dedicated context so verification workers can be stopped BEFORE the
	// HTTP server drains on shutdown (mirrors the standalone service, which
	// called stopWorkers() before srv.Shutdown).
	verificationWorkersCtx, verificationWorkersCancel := context.WithCancel(serviceCtx)
	defer verificationWorkersCancel()

	// Initialize Interceptors
	interceptors := []connect.Interceptor{
		middleware.NewErrorInterceptor(),                 // Re-added as it was in the original code
		middleware.NewRateLimitInterceptor(limiter, cfg), // Changed to use limiter and cfg
		middleware.NewAuthInterceptor(cfg),               // Auth interceptor for JWT validation
	}

	// Create Connect Handler
	path, userH := userv1connect.NewUserServiceHandler(
		handler.NewUserHandler(userService, presenceService, cfg, appPolicyService),
		connect.WithInterceptors(interceptors...),
	)

	// Create Internal User Service Handler (service-to-service only)
	internalUserHandler := handler.NewInternalUserServiceHandler(userService, presenceService, cfg, appPolicyService)
	internalPath, internalH := userv1connect.NewInternalUserServiceHandler(
		internalUserHandler,
		connect.WithInterceptors(interceptors...),
	)

	// Register reflection service on gRPC (both public and internal for service discovery)
	reflector := grpcreflect.NewStaticReflector(
		userv1connect.UserServiceName,
		userv1connect.InternalUserServiceName,
		verificationhandler.VerificationServiceName,
		verificationhandler.InternalVerificationServiceName,
	)
	mux := http.NewServeMux()
	mux.Handle(path, userH)
	mux.Handle(internalPath, internalH)

	// Verification connect handlers keep their own auth interceptor exactly as
	// they had in vihi-verification-service (no user-service middleware chain).
	verificationInterceptors := connect.WithInterceptors(verificationmiddleware.NewAuthInterceptor(verificationCfg))
	verificationH := verificationhandler.NewVerificationHandler(verificationSvc, verificationCfg)
	internalVerificationH := verificationhandler.NewInternalVerificationHandler(verificationSvc, verificationCfg)
	verificationPath, verificationHTTPHandler := verificationhandler.NewVerificationServiceHandler(verificationH, verificationInterceptors)
	internalVerificationPath, internalVerificationHTTPHandler := verificationhandler.NewInternalVerificationServiceHandler(internalVerificationH, verificationInterceptors)
	mux.Handle(verificationPath, verificationHTTPHandler)
	mux.Handle(internalVerificationPath, internalVerificationHTTPHandler)
	// Digio webhook + internal admin/user HTTP routes (own auth, unchanged paths).
	verificationhandler.NewHTTPHandler(verificationSvc, verificationCfg).Register(mux)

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
			readyCheck("verification-database", pingReady(r.Context(), verificationDB.PingContext)),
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

	// Listen explicitly so the verification consumers below only start once
	// the socket is accepting connections (their UserClient dials localhost).
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Failed to listen on %s: %v", addr, err)
	}
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to serve: %v", err)
		}
	}()

	// HTTP listener is accepting: start the verification NATS event bridge,
	// account-deletion worker and retention/reaper loops.
	if err := verificationEventBridge.Start(verificationWorkersCtx); err != nil {
		log.Fatalf("Failed to start verification event bridge: %v", err)
	}
	if verificationCfg.Verification.ArtifactRetentionJobEnabled {
		go runVerificationArtifactRetentionLoop(verificationWorkersCtx, verificationSvc, verificationCfg)
	}
	if verificationCfg.Verification.StaleAttemptReaperEnabled {
		go runVerificationStaleAttemptReaperLoop(verificationWorkersCtx, verificationSvc, verificationCfg)
	}
	verificationDeletionWorkerStarted := false
	if err := verificationDeletionWorker.Start(verificationWorkersCtx); err != nil {
		log.Printf("Verification account deletion worker disabled: %v", err)
	} else {
		verificationDeletionWorkerStarted = true
		log.Println("Verification account deletion worker started")
	}

	// Wait for interrupt signal to gracefully shutdown the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	// Stop verification workers/bridge BEFORE draining the HTTP server
	// (mirrors the standalone verification service's stopWorkers()-first
	// shutdown order).
	verificationWorkersCancel()
	verificationEventBridge.Stop()
	if verificationDeletionWorkerStarted {
		verificationDeletionWorker.Stop()
	}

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

// connectVerificationDB opens the second pool against vihi_verification_db
// (verification keeps its own database after the merge).
func connectVerificationDB(cfg verificationconfig.DatabaseConfig) (*sqlx.DB, error) {
	db, err := sqlx.Connect("postgres", cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("connect verification database: %w", err)
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping verification database: %w", err)
	}
	return db, nil
}

// runVerificationArtifactRetentionLoop mirrors the retention loop from
// vihi-verification-service cmd/server/main.go (behavior unchanged).
func runVerificationArtifactRetentionLoop(ctx context.Context, verificationSvc *verificationservice.VerificationService, cfg *verificationconfig.Config) {
	runOnce := func() {
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		result, err := verificationSvc.RunArtifactRetentionOnce(runCtx, verificationservice.ArtifactRetentionRequest{
			DryRun:    cfg.Verification.ArtifactRetentionDryRun,
			BatchSize: cfg.Verification.ArtifactRetentionBatchSize,
		})
		if err != nil {
			log.Printf("artifact retention job failed: %v", err)
			return
		}
		log.Printf(
			"artifact retention job completed dry_run=%t scanned=%d deleted=%d failures=%d",
			result.DryRun,
			result.Scanned,
			result.Deleted,
			len(result.Failures),
		)
		for _, failure := range result.Failures {
			log.Printf("artifact retention delete failed artifact_id=%s object_key=%s error=%s", failure.ArtifactID, failure.ObjectKey, failure.Error)
		}
	}

	runOnce()
	ticker := time.NewTicker(cfg.Verification.ArtifactRetentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

// runVerificationStaleAttemptReaperLoop mirrors the stale-attempt reaper loop
// from vihi-verification-service cmd/server/main.go (behavior unchanged).
func runVerificationStaleAttemptReaperLoop(ctx context.Context, verificationSvc *verificationservice.VerificationService, cfg *verificationconfig.Config) {
	runOnce := func() {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		result, err := verificationSvc.ReapStaleAttempts(runCtx)
		if err != nil {
			log.Printf("stale-attempt reaper failed: %v", err)
			return
		}
		if result.Scanned > 0 {
			log.Printf("stale-attempt reaper completed scanned=%d recovered=%d timed_out=%d", result.Scanned, result.Recovered, result.TimedOut)
		}
	}

	runOnce()
	ticker := time.NewTicker(cfg.Verification.StaleAttemptReaperInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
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
