package config

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type RateLimitConfig struct {
	Limit  int
	Window time.Duration
}

type NATSConfig struct {
	Servers          []string
	AuthToken        string
	EmailSubject     string
	SMSSubject       string
	UserEventSubject string // user events (follow, etc.) for notification and other consumers
}

type StorageConfig struct {
	Endpoint  string
	Region    string
	AccessKey string
	SecretKey string
}

type ServerConfig struct {
	Port              string
	Host              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

type DatabaseConfig struct {
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

type RedisConfig struct {
	Mode             string
	Addr             string
	MasterName       string
	SentinelAddrs    []string
	Password         string
	SentinelPassword string
	DB               int
	KeyPrefix        string
}

type AuthConfig struct {
	JWTSecret          string
	AccessTokenExpiry  time.Duration
	RefreshTokenExpiry time.Duration
	GoogleClientID     string
	GoogleClientSecret string
}

type PasswordConfig struct {
	MinLength        int
	RequireUppercase bool
	RequireLowercase bool
	RequireNumber    bool
	RequireSpecial   bool
}

// Note: CORS is handled by the gateway, not individual services

type OTPConfig struct {
	Expiry        time.Duration
	Cooldown      time.Duration
	ExpiryMinutes int

	// Email
	EmailVerificationTemplate   string
	EmailSetEmailTemplate       string
	EmailPasswordChangeTemplate string
	EmailFromName               string
	EmailFromEmail              string
	EmailSubject                string
	EmailSetEmailSubject        string
	EmailPasswordChangeSubject  string
	EmailCompanyName            string

	// SMS
	SMSVerificationTemplate   string
	SMSSetPhoneTemplate       string
	SMSPasswordChangeTemplate string

	// App reviewer: when both set, this phone can log in with the fixed OTP (no SMS sent)
	TestReviewerPhone string // E.164 e.g. +15551234567
	TestReviewerOTP   string // 6-digit e.g. 123456
}

type ServiceConfig struct {
	MaxSessionsPerUser int
	DefaultPageSize    int
	MaxPageSize        int
	EnableReflection   bool
	RateLimits         map[string]RateLimitConfig
	PublicEndpoints    map[string]bool
	AdminEndpoints     map[string][]string
	InternalEndpoints  map[string]bool // Service-to-service only RPCs
	ServiceName        string          // Name of this service
}

// MediaConfig holds media CDN settings (same bucket/domain as video-service for avatars).
type MediaConfig struct {
	BucketName string // S3 media bucket (e.g. vihi-media); avatars stored under /avatars
	CDNDomain  string // CDN domain for media URLs (e.g. media.vihi.now)
	AuthSecret string // Secret for signing media access tokens (JWT)
}

// ClientsConfig holds outbound service-client settings (service-to-service RPC).
type ClientsConfig struct {
	BookingServiceURL      string        // booking.v1 base URL (catalog-item caps lookup)
	VerificationServiceURL string        // verification.v1 base URL (provider-onboarding identity gate)
	Timeout                time.Duration // per-call timeout for outbound service calls
}

type Config struct {
	Server   ServerConfig
	Database DatabaseConfig
	Redis    RedisConfig
	Auth     AuthConfig
	OTP      OTPConfig
	NATS     NATSConfig
	Storage  StorageConfig
	Service  ServiceConfig
	Password PasswordConfig
	Media    MediaConfig
	Clients  ClientsConfig
}

func Load() *Config {
	// Load .env file if it exists
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	// SECURITY: JWT_SECRET is required - fail fast if not set
	jwtSecret := getEnv("JWT_SECRET", "")
	if jwtSecret == "" {
		log.Fatal("FATAL: JWT_SECRET environment variable is required but not set")
	}
	if len(jwtSecret) < 32 {
		log.Fatal("FATAL: JWT_SECRET must be at least 32 characters long")
	}

	// Construct DATABASE_URL from separate environment variables if not provided directly
	databaseURL := getEnv("DATABASE_URL", "")
	if databaseURL == "" {
		// Build from separate components
		dbHost := getEnv("DB_HOST", "localhost")
		dbPort := getEnv("DB_PORT", "5432")
		dbName := getEnv("DB_NAME", "vihi_db")
		dbUser := getEnv("DB_USER", "vihi")
		dbPassword := getEnv("DB_PASSWORD", "")
		if dbPassword == "" {
			log.Println("Warning: DB_PASSWORD not set")
		}
		dbSSLMode := getEnv("DB_SSLMODE", "disable")
		databaseURL = fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
			dbUser, dbPassword, dbHost, dbPort, dbName, dbSSLMode)
	}

	// Redis configuration
	redisMode := getEnv("REDIS_MODE", "standalone")
	redisAddr := getEnv("REDIS_ADDR", "localhost:6379")
	sentinelAddrsStr := getEnv("REDIS_SENTINEL_ADDRS", "")
	var sentinelAddrs []string
	if sentinelAddrsStr != "" {
		sentinelAddrs = strings.Split(sentinelAddrsStr, ",")
		// Trim whitespace from each address
		for i, addr := range sentinelAddrs {
			sentinelAddrs[i] = strings.TrimSpace(addr)
		}
	}

	cfg := &Config{
		Server: ServerConfig{
			Port:              getEnv("PORT", "8001"),
			Host:              getEnv("HOST", "0.0.0.0"),
			ReadHeaderTimeout: getEnvAsDuration("SERVER_READ_HEADER_TIMEOUT", 30*time.Second),
			ReadTimeout:       getEnvAsDuration("SERVER_READ_TIMEOUT", 0),
			WriteTimeout:      getEnvAsDuration("SERVER_WRITE_TIMEOUT", 0),
			IdleTimeout:       getEnvAsDuration("SERVER_IDLE_TIMEOUT", 30*time.Minute),
			ShutdownTimeout:   getEnvAsDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
		},
		Database: DatabaseConfig{
			URL:             databaseURL,
			MaxOpenConns:    getEnvAsInt("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    getEnvAsInt("DB_MAX_IDLE_CONNS", 25),
			ConnMaxLifetime: getEnvAsDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),
		},
		Redis: RedisConfig{
			Mode:             redisMode,
			Addr:             redisAddr,
			SentinelAddrs:    sentinelAddrs,
			MasterName:       getEnv("REDIS_MASTER_NAME", "mymaster"),
			Password:         getEnv("REDIS_PASSWORD", ""),
			SentinelPassword: getEnv("REDIS_SENTINEL_PASSWORD", ""),
			DB:               getEnvAsInt("REDIS_DB", 0),
			KeyPrefix:        getEnv("REDIS_KEY_PREFIX", "user-service"),
		},
		Auth: AuthConfig{
			JWTSecret:          jwtSecret,
			AccessTokenExpiry:  getEnvAsDuration("ACCESS_TOKEN_EXPIRY", 15*time.Minute),
			RefreshTokenExpiry: getEnvAsDuration("REFRESH_TOKEN_EXPIRY", 7*24*time.Hour),
			GoogleClientID:     getEnv("GOOGLE_CLIENT_ID", ""),
			GoogleClientSecret: getEnv("GOOGLE_CLIENT_SECRET", ""),
		},
		OTP: OTPConfig{
			Expiry:        getEnvAsDuration("OTP_EXPIRY", 10*time.Minute),
			Cooldown:      getEnvAsDuration("OTP_COOLDOWN", 60*time.Second),
			ExpiryMinutes: getEnvAsInt("EMAIL_OTP_EXPIRY_MINUTES", 10), // Shared default for simplicity if needed

			// Email
			EmailVerificationTemplate:   getEnv("EMAIL_OTP_VERIFICATION_TEMPLATE", "NEOSENTH_OTP"),
			EmailSetEmailTemplate:       getEnv("EMAIL_OTP_SET_EMAIL_TEMPLATE", "NEOSENTH_OTP"),
			EmailPasswordChangeTemplate: getEnv("EMAIL_OTP_PASSWORD_CHANGE_TEMPLATE", "NEOSENTH_OTP"),
			EmailFromName:               getEnv("EMAIL_OTP_FROM_NAME", "Neosenth Auth"),
			EmailFromEmail:              getEnv("EMAIL_OTP_FROM_EMAIL", "no-reply@neosenth.com"),
			EmailSubject:                getEnv("EMAIL_OTP_SUBJECT", "Your OTP Code - NEOSENTH"),
			EmailSetEmailSubject:        getEnv("EMAIL_OTP_SET_EMAIL_SUBJECT", "Verify Your Email Address - NEOSENTH"),
			EmailPasswordChangeSubject:  getEnv("EMAIL_OTP_PASSWORD_CHANGE_SUBJECT", "Password Change Verification - NEOSENTH"),
			EmailCompanyName:            getEnv("EMAIL_OTP_COMPANY_NAME", "NEOSENTH"),

			// SMS
			SMSVerificationTemplate:   getEnv("SMS_OTP_VERIFICATION_TEMPLATE", "NEOSENTH_OTP"),
			SMSSetPhoneTemplate:       getEnv("SMS_OTP_SET_PHONE_TEMPLATE", "NEOSENTH_OTP"),
			SMSPasswordChangeTemplate: getEnv("SMS_OTP_PASSWORD_CHANGE_TEMPLATE", "NEOSENTH_OTP"),

			// App reviewer test account (optional). PLAY_* names remain as legacy fallback.
			TestReviewerPhone: strings.TrimSpace(getEnvFirst("", "APP_REVIEWER_TEST_PHONE", "PLAY_REVIEWER_TEST_PHONE")),
			TestReviewerOTP:   strings.TrimSpace(getEnvFirst("", "APP_REVIEWER_TEST_OTP", "PLAY_REVIEWER_TEST_OTP")),
		},
		NATS: NATSConfig{
			Servers:          getEnvSlice("NATS_SERVERS", []string{"nats://localhost:4222"}),
			AuthToken:        getEnv("NATS_AUTH_TOKEN", ""),
			EmailSubject:     getEnv("NATS_SUBJECT_EMAIL", "vihi.notification.email.commands.v1"),
			SMSSubject:       getEnv("NATS_SUBJECT_SMS", "vihi.notification.sms.commands.v1"),
			UserEventSubject: getEnv("NATS_SUBJECT_USER_EVENTS", "vihi.user.events.v1"),
		},
		Storage: StorageConfig{
			Endpoint:  getEnv("S3_ENDPOINT", ""),
			Region:    getEnv("S3_REGION", "us-east-1"),
			AccessKey: getEnv("S3_ACCESS_KEY_ID", ""),
			SecretKey: getEnv("S3_SECRET_ACCESS_KEY", ""),
		},
		Service: ServiceConfig{
			MaxSessionsPerUser: getEnvAsInt("MAX_SESSIONS_PER_USER", 5),
			DefaultPageSize:    getEnvAsInt("DEFAULT_PAGE_SIZE", 10),
			MaxPageSize:        getEnvAsInt("MAX_PAGE_SIZE", 100),
			EnableReflection:   getEnvAsBool("ENABLE_REFLECTION", true),
			RateLimits:         make(map[string]RateLimitConfig),
			PublicEndpoints:    make(map[string]bool),
			AdminEndpoints:     make(map[string][]string),
			InternalEndpoints:  make(map[string]bool),
			ServiceName:        getEnv("SERVICE_NAME", "user-service"),
		},
		Password: PasswordConfig{
			MinLength:        getEnvAsInt("PASSWORD_MIN_LENGTH", 12),
			RequireUppercase: getEnvAsBool("PASSWORD_REQUIRE_UPPERCASE", true),
			RequireLowercase: getEnvAsBool("PASSWORD_REQUIRE_LOWERCASE", true),
			RequireNumber:    getEnvAsBool("PASSWORD_REQUIRE_NUMBER", true),
			RequireSpecial:   getEnvAsBool("PASSWORD_REQUIRE_SPECIAL", true),
		},
		Media: MediaConfig{
			BucketName: getEnv("S3_MEDIA_BUCKET", "vihi-media"),
			CDNDomain:  getEnv("MEDIA_CDN_DOMAIN", ""),
			AuthSecret: getEnv("MEDIA_CDN_AUTH_SECRET", ""),
		},
		Clients: ClientsConfig{
			BookingServiceURL: getEnv("SERVICE_URL_BOOKING", "http://booking-service:8011"),
			// Verification is merged into this binary, so the default is the
			// in-process self URL (mirrors verification's USER_SERVICE_URL
			// default of http://localhost:8001).
			VerificationServiceURL: getEnv("SERVICE_URL_VERIFICATION", "http://localhost:8001"),
			Timeout:                getEnvAsDuration("BOOKING_CLIENT_TIMEOUT", 5*time.Second),
		},
		// Note: CORS is handled by the gateway, not individual services
	}

	// Initialize Rate Limits
	cfg.Service.RateLimits = map[string]RateLimitConfig{
		"/user.v1.UserService/Authenticate": {
			Limit:  getEnvAsInt("RL_AUTH_LIMIT", 20),
			Window: getEnvAsDuration("RL_AUTH_WINDOW", 1*time.Hour),
		},
		"/user.v1.UserService/SendOTP": {
			Limit:  getEnvAsInt("RL_SEND_OTP_LIMIT", 5),
			Window: getEnvAsDuration("RL_SEND_OTP_WINDOW", 1*time.Hour),
		},
		"/user.v1.UserService/VerifyOTP": {
			Limit:  getEnvAsInt("RL_VERIFY_OTP_LIMIT", 10),
			Window: getEnvAsDuration("RL_VERIFY_OTP_WINDOW", 15*time.Minute),
		},
		"/user.v1.UserService/Register": {
			Limit:  getEnvAsInt("RL_REGISTER_LIMIT", 5),
			Window: getEnvAsDuration("RL_REGISTER_WINDOW", 24*time.Hour),
		},
		"/user.v1.UserService/ResendRegisterOTP": {
			Limit:  getEnvAsInt("RL_RESEND_REGISTER_OTP_LIMIT", 5),
			Window: getEnvAsDuration("RL_RESEND_REGISTER_OTP_WINDOW", 1*time.Hour),
		},
		"/user.v1.UserService/VerifyRegisterOTP": {
			Limit:  getEnvAsInt("RL_VERIFY_REGISTER_OTP_LIMIT", 10),
			Window: getEnvAsDuration("RL_VERIFY_REGISTER_OTP_WINDOW", 15*time.Minute),
		},
		"/user.v1.UserService/SendPhoneLoginOTP": {
			Limit:  getEnvAsInt("RL_PHONE_OTP_LIMIT", 20),
			Window: getEnvAsDuration("RL_PHONE_OTP_WINDOW", 10*time.Minute),
		},
		"/user.v1.UserService/VerifyPhoneLoginOTP": {
			Limit:  getEnvAsInt("RL_VERIFY_PHONE_OTP_LIMIT", 5),
			Window: getEnvAsDuration("RL_VERIFY_PHONE_OTP_WINDOW", 15*time.Minute),
		},
		"/user.v1.UserService/CheckUsernameAvailability": {
			Limit:  getEnvAsInt("RL_CHECK_USERNAME_LIMIT", 20),
			Window: getEnvAsDuration("RL_CHECK_USERNAME_WINDOW", 10*time.Minute),
		},
		"/user.v1.UserService/GetUserByUsername": {
			Limit:  getEnvAsInt("RL_GET_USER_BY_USERNAME_LIMIT", 30),
			Window: getEnvAsDuration("RL_GET_USER_BY_USERNAME_WINDOW", 10*time.Minute),
		},
		"/user.v1.UserService/GetProfileSharePreview": {
			Limit:  getEnvAsInt("RL_GET_PROFILE_SHARE_PREVIEW_LIMIT", 30),
			Window: getEnvAsDuration("RL_GET_PROFILE_SHARE_PREVIEW_WINDOW", 10*time.Minute),
		},
	}

	// Initialize Public Endpoints
	cfg.Service.PublicEndpoints = map[string]bool{
		"/user.v1.UserService/Register":                  true,
		"/user.v1.UserService/ResendRegisterOTP":         true,
		"/user.v1.UserService/VerifyRegisterOTP":         true,
		"/user.v1.UserService/Authenticate":              true,
		"/user.v1.UserService/ValidateToken":             true,
		"/user.v1.UserService/SendPhoneLoginOTP":         true,
		"/user.v1.UserService/VerifyPhoneLoginOTP":       true,
		"/user.v1.UserService/GoogleAuth":                true,
		"/user.v1.UserService/GetGoogleAuthURL":          true,
		"/user.v1.UserService/GoogleAuthCallback":        true,
		"/user.v1.UserService/InitiateForgotPassword":    true,
		"/user.v1.UserService/ConfirmForgotPassword":     true,
		"/user.v1.UserService/CheckUsernameAvailability": true,
		"/user.v1.UserService/GetUserByUsername":         true,
		"/user.v1.UserService/GetProfileSharePreview":    true,
		"/user.v1.UserService/RefreshToken":              true,
		"/user.v1.UserService/GetAppConfig":              true, // App update policy (public, pre-login)
		"/user.v1.UserService/CheckServiceability":       true, // Coverage check (app open / address change, pre-login OK)
		"/user.v1.UserService/ListServedAreas":           true, // Served-area config (public)
		"/user.v1.UserService/IssueGuestMediaToken":      true, // Guest CDN media token (anonymous HLS playback)
	}

	cfg.Service.AdminEndpoints = map[string][]string{}

	// Initialize Internal Endpoints (service-to-service only, NOT accessible via gateway)
	cfg.Service.InternalEndpoints = map[string]bool{
		"/user.v1.InternalUserService/ValidateToken":               true, // Gateway JWT validation
		"/user.v1.InternalUserService/GetUser":                     true, // Service-to-service user lookup
		"/user.v1.InternalUserService/GetUsersBatch":               true, // Batch user lookup
		"/user.v1.InternalUserService/GetUserByUsername":           true, // Lookup by username
		"/user.v1.InternalUserService/GetProfileSharePreview":      true, // Share-link profile preview lookup
		"/user.v1.InternalUserService/SearchUsers":                 true, // Search users
		"/user.v1.InternalUserService/GetFollowers":                true, // Followers list (e.g. notification fan-out)
		"/user.v1.InternalUserService/GetFollowing":                true, // Following list (e.g. feed service for following feed)
		"/user.v1.InternalUserService/BatchGetFollowRelationships": true, // Bidirectional follow-state lookup for backend surfaces
		"/user.v1.InternalUserService/GetPresenceEntries":          true, // Raw presence lookup for backend workflows
		"/user.v1.InternalUserService/GetBlockStatus":              true, // Canonical block-policy lookup
		"/user.v1.InternalUserService/BatchGetBlockStatuses":       true, // Batch block-policy lookup
		"/user.v1.InternalUserService/VerifyPasswordForStaff":      true, // Admin-service staff password verification
		"/user.v1.InternalUserService/ListUsersForStaff":           true, // Admin-service user management
		"/user.v1.InternalUserService/SetUserRole":                 true, // Admin-service role management
		"/user.v1.InternalUserService/SetUserBanState":             true, // Admin-service ban management
		"/user.v1.InternalUserService/RevokeUserSessionsForStaff":  true, // Admin-service session revocation
		"/user.v1.InternalUserService/GetUserStatsForStaff":        true, // Admin-service dashboard metrics
		"/user.v1.InternalUserService/GetAppUpdatePolicies":        true, // Admin-service app update policy read
		"/user.v1.InternalUserService/UpsertAppUpdatePolicy":       true, // Admin-service app update policy write
		"/user.v1.InternalUserService/ListProvidersForService":     true, // booking-service pros discovery (ListProsForService)
		"/user.v1.InternalUserService/ListNearbyProviders":         true, // booking-service home "Top pros near you" rail (ListTopPros)
		"/user.v1.InternalUserService/GetProviderStorefront":       true, // booking-service storefront (GetProStorefront)
		"/user.v1.InternalUserService/CheckBookingAddress":         true, // booking-service serviceability on CreateBooking
		"/user.v1.InternalUserService/StaffListProviders":          true, // Admin-service provider moderation list
		"/user.v1.InternalUserService/StaffGetProvider":            true, // Admin-service provider moderation detail
		"/user.v1.InternalUserService/StaffModerateProvider":       true, // Admin-service provider moderation action
		"/user.v1.InternalUserService/StaffSetAcceptingBookings":   true, // Admin-service provider availability toggle
		"/user.v1.InternalUserService/StaffListProviderPackages":   true, // Admin-service provider catalogue list
		"/user.v1.InternalUserService/StaffUpsertServicePackage":   true, // Admin-service provider catalogue upsert
		"/user.v1.InternalUserService/StaffDeleteServicePackage":   true, // Admin-service provider catalogue delete
		"/user.v1.InternalUserService/StaffListServedAreas":        true, // Admin-service served-area (city card) list
		"/user.v1.InternalUserService/StaffUpsertServedArea":       true, // Admin-service served-area upsert
		"/user.v1.InternalUserService/StaffDeactivateServedArea":   true, // Admin-service served-area deactivate
	}

	if err := cfg.Validate(); err != nil {
		log.Fatalf("FATAL: invalid configuration: %v", err)
	}

	return cfg
}

func (c *Config) Validate() error {
	return nil
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

func getEnvFirst(defaultValue string, keys ...string) string {
	for _, key := range keys {
		if value, exists := os.LookupEnv(key); exists && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return defaultValue
}

func getEnvAsInt(key string, defaultValue int) int {
	valStr := getEnv(key, "")
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		return defaultValue
	}
	return val
}

func getEnvAsBool(key string, defaultValue bool) bool {
	valStr := getEnv(key, "")
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.ParseBool(valStr)
	if err != nil {
		return defaultValue
	}
	return val
}

func getEnvAsDuration(key string, defaultValue time.Duration) time.Duration {
	valStr := getEnv(key, "")
	if valStr == "" {
		return defaultValue
	}
	val, err := time.ParseDuration(valStr)
	if err != nil {
		return defaultValue
	}
	return val
}

// IsTestReviewerEnabled returns true only when both Play Reviewer env vars are set.
func (c OTPConfig) IsTestReviewerEnabled() bool {
	return c.TestReviewerPhone != "" && c.TestReviewerOTP != ""
}

func (c *Config) GetDatabaseURL() string {
	return c.Database.URL
}

func (c *Config) GetRedisAddr() string {
	return c.Redis.Addr
}

func getEnvSlice(key string, defaultValue []string) []string {
	if value := os.Getenv(key); value != "" {
		return strings.Split(value, ",")
	}
	return defaultValue
}
