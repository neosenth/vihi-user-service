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

type Config struct {
	// Server
	Port            string
	ShutdownTimeout time.Duration

	// Database
	DatabaseURL       string
	DBMaxOpenConns    int
	DBMaxIdleConns    int
	DBConnMaxLifetime time.Duration

	// Redis
	RedisMode             string
	RedisAddr             string
	RedisSentinelAddrs    []string
	RedisMasterName       string
	RedisPassword         string
	RedisSentinelPassword string
	RedisKeyPrefix        string

	// Auth
	JWTSecret          string
	AccessTokenExpiry  time.Duration
	RefreshTokenExpiry time.Duration

	// Business Logic Defaults
	OTPExpiry        time.Duration
	OTPCooldown      time.Duration // Minimum time between OTP sends
	DefaultPageSize  int
	MaxPageSize      int
	EnableReflection bool

	// Rate Limiting
	RateLimits map[string]RateLimitConfig

	// Google OAuth
	GoogleClientID     string
	GoogleClientSecret string

	// Email OTP Notification Config
	EmailOTPVerificationTemplate string
	EmailOTPSetEmailTemplate     string // For add/change email
	EmailOTPFromName             string
	EmailOTPFromEmail            string
	EmailOTPSubject              string
	EmailOTPSetEmailSubject      string // For add/change email
	EmailOTPExpiryMinutes        int
	EmailOTPCompanyName          string

	// SMS OTP Notification Config
	SMSOTPVerificationTemplate string
	SMSOTPSetPhoneTemplate     string // For add/change phone
	SMSOTPExpiryMinutes        int

	// Password Change OTP Templates
	EmailOTPPasswordChangeTemplate string
	EmailOTPPasswordChangeSubject  string
	SMSOTPPasswordChangeTemplate   string

	// Kafka Config
	KafkaBrokers    string
	KafkaEmailTopic string
	KafkaSMSTopic   string

	// Session Management
	MaxSessionsPerUser int

	// Auth - Public endpoints that don't require authentication
	PublicEndpoints map[string]bool

	// RBAC - Admin endpoints that require specific roles
	// Key: endpoint procedure, Value: list of allowed roles
	AdminEndpoints map[string][]string
}

func Load() *Config {
	// Load .env file if it exists
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	// Construct DATABASE_URL from separate environment variables if not provided directly
	databaseURL := getEnv("DATABASE_URL", "")
	if databaseURL == "" {
		// Build from separate components
		dbHost := getEnv("DB_HOST", "localhost")
		dbPort := getEnv("DB_PORT", "5432")
		dbName := getEnv("DB_NAME", "vihi_db")
		dbUser := getEnv("DB_USER", "vihi")
		dbPassword := getEnv("DB_PASSWORD", "vihi123")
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
		Port:            getEnv("PORT", "8081"),
		ShutdownTimeout: getEnvAsDuration("SHUTDOWN_TIMEOUT", 10*time.Second),

		DatabaseURL:       databaseURL,
		DBMaxOpenConns:    getEnvAsInt("DB_MAX_OPEN_CONNS", 25),
		DBMaxIdleConns:    getEnvAsInt("DB_MAX_IDLE_CONNS", 25),
		DBConnMaxLifetime: getEnvAsDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),

		RedisMode:             redisMode,
		RedisAddr:             redisAddr,
		RedisSentinelAddrs:    sentinelAddrs,
		RedisMasterName:       getEnv("REDIS_MASTER_NAME", "mymaster"),
		RedisPassword:         getEnv("REDIS_PASSWORD", ""),
		RedisSentinelPassword: getEnv("REDIS_SENTINEL_PASSWORD", ""),
		RedisKeyPrefix:        getEnv("REDIS_KEY_PREFIX", "user-service"),

		JWTSecret:          getEnv("JWT_SECRET", "your-secret-key-change-in-production"),
		AccessTokenExpiry:  getEnvAsDuration("ACCESS_TOKEN_EXPIRY", 15*time.Minute),
		RefreshTokenExpiry: getEnvAsDuration("REFRESH_TOKEN_EXPIRY", 7*24*time.Hour),

		OTPExpiry:        getEnvAsDuration("OTP_EXPIRY", 10*time.Minute),
		OTPCooldown:      getEnvAsDuration("OTP_COOLDOWN", 60*time.Second), // 60 seconds between sends
		DefaultPageSize:  getEnvAsInt("DEFAULT_PAGE_SIZE", 10),
		MaxPageSize:      getEnvAsInt("MAX_PAGE_SIZE", 100),
		EnableReflection: getEnvAsBool("ENABLE_REFLECTION", true),

		// Google OAuth
		GoogleClientID:     getEnv("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: getEnv("GOOGLE_CLIENT_SECRET", ""),

		// Email OTP Notification Config
		// All email OTPs use NEOSENTH_OTP template (consistent with vihi-comms-service)
		// Differentiation is via subject line
		EmailOTPVerificationTemplate: getEnv("EMAIL_OTP_VERIFICATION_TEMPLATE", "NEOSENTH_OTP"),
		EmailOTPSetEmailTemplate:     getEnv("EMAIL_OTP_SET_EMAIL_TEMPLATE", "NEOSENTH_OTP"),
		EmailOTPFromName:             getEnv("EMAIL_OTP_FROM_NAME", "Neosenth Auth"),
		EmailOTPFromEmail:            getEnv("EMAIL_OTP_FROM_EMAIL", "no-reply@neosenth.com"),
		EmailOTPSubject:              getEnv("EMAIL_OTP_SUBJECT", "Your OTP Code - NEOSENTH"),
		EmailOTPSetEmailSubject:      getEnv("EMAIL_OTP_SET_EMAIL_SUBJECT", "Verify Your Email Address - NEOSENTH"),
		EmailOTPExpiryMinutes:        getEnvAsInt("EMAIL_OTP_EXPIRY_MINUTES", 10),
		EmailOTPCompanyName:          getEnv("EMAIL_OTP_COMPANY_NAME", "NEOSENTH"),

		// SMS OTP Notification Config
		// All SMS OTPs use NEOSENTH_OTP template (consistent with vihi-comms-service)
		SMSOTPVerificationTemplate: getEnv("SMS_OTP_VERIFICATION_TEMPLATE", "NEOSENTH_OTP"),
		SMSOTPSetPhoneTemplate:     getEnv("SMS_OTP_SET_PHONE_TEMPLATE", "NEOSENTH_OTP"),
		SMSOTPExpiryMinutes:        getEnvAsInt("SMS_OTP_EXPIRY_MINUTES", 10),

		// Password Change OTP Templates
		// Use same NEOSENTH_OTP template for both email and SMS with different subjects
		EmailOTPPasswordChangeTemplate: getEnv("EMAIL_OTP_PASSWORD_CHANGE_TEMPLATE", "NEOSENTH_OTP"),
		EmailOTPPasswordChangeSubject:  getEnv("EMAIL_OTP_PASSWORD_CHANGE_SUBJECT", "Password Change Verification - NEOSENTH"),
		SMSOTPPasswordChangeTemplate:   getEnv("SMS_OTP_PASSWORD_CHANGE_TEMPLATE", "NEOSENTH_OTP"),

		// Kafka Config
		KafkaBrokers:    getEnv("KAFKA_BROKERS", "localhost:9092"),
		KafkaEmailTopic: getEnv("KAFKA_EMAIL_TOPIC", "email-notifications"),
		KafkaSMSTopic:   getEnv("KAFKA_SMS_TOPIC", "sms-notifications"),

		// Session Management
		MaxSessionsPerUser: getEnvAsInt("MAX_SESSIONS_PER_USER", 5),
	}

	// Initialize Rate Limits
	// Realistic limits that protect against abuse without blocking legitimate users
	cfg.RateLimits = map[string]RateLimitConfig{
		"/user.v1.UserService/Authenticate": {
			// 20 attempts per hour - allows for multiple devices, password retries, and token refreshes
			Limit:  getEnvAsInt("RL_AUTH_LIMIT", 20),
			Window: getEnvAsDuration("RL_AUTH_WINDOW", 1*time.Hour),
		},
		"/user.v1.UserService/SendOTP": {
			// 5 OTP requests per hour - prevents spam while allowing legitimate retries
			Limit:  getEnvAsInt("RL_SEND_OTP_LIMIT", 5),
			Window: getEnvAsDuration("RL_SEND_OTP_WINDOW", 1*time.Hour),
		},
		"/user.v1.UserService/VerifyOTP": {
			// 10 verification attempts per 15 minutes - allows for typos and retries
			Limit:  getEnvAsInt("RL_VERIFY_OTP_LIMIT", 10),
			Window: getEnvAsDuration("RL_VERIFY_OTP_WINDOW", 15*time.Minute),
		},
		"/user.v1.UserService/CreateUser": {
			// 5 account creations per 24 hours - prevents spam account creation
			Limit:  getEnvAsInt("RL_CREATE_USER_LIMIT", 5),
			Window: getEnvAsDuration("RL_CREATE_USER_WINDOW", 24*time.Hour),
		},
		"/user.v1.UserService/SendPhoneLoginOTP": {
			// Higher limit at middleware level - service handles actual OTP rate limiting
			// This just prevents extreme abuse (e.g., DDoS)
			Limit:  getEnvAsInt("RL_PHONE_OTP_LIMIT", 20),
			Window: getEnvAsDuration("RL_PHONE_OTP_WINDOW", 10*time.Minute),
		},
		"/user.v1.UserService/VerifyPhoneLoginOTP": {
			// 5 verification attempts per 15 minutes - allows for typos
			Limit:  getEnvAsInt("RL_VERIFY_PHONE_OTP_LIMIT", 5),
			Window: getEnvAsDuration("RL_VERIFY_PHONE_OTP_WINDOW", 15*time.Minute),
		},
		"/user.v1.UserService/CheckUsernameAvailability": {
			// 20 checks per 10 minutes - prevents bulk enumeration while allowing normal use
			Limit:  getEnvAsInt("RL_CHECK_USERNAME_LIMIT", 20),
			Window: getEnvAsDuration("RL_CHECK_USERNAME_WINDOW", 10*time.Minute),
		},
		"/user.v1.UserService/GetUserByUsername": {
			// 30 lookups per 10 minutes - allows browsing but limits scraping
			Limit:  getEnvAsInt("RL_GET_USER_BY_USERNAME_LIMIT", 30),
			Window: getEnvAsDuration("RL_GET_USER_BY_USERNAME_WINDOW", 10*time.Minute),
		},
	}

	// Initialize Public Endpoints (no authentication required)
	// All other endpoints are protected by default (secure by design)
	cfg.PublicEndpoints = map[string]bool{
		// Registration & Login
		"/user.v1.UserService/CreateUser":   true,
		"/user.v1.UserService/Authenticate": true,

		// Token validation (used by gateway)
		"/user.v1.UserService/ValidateToken": true,

		// Phone OTP login (user doesn't exist yet or is logging in)
		"/user.v1.UserService/SendPhoneLoginOTP":   true,
		"/user.v1.UserService/VerifyPhoneLoginOTP": true,

		// Google OAuth (initial authentication)
		"/user.v1.UserService/GoogleAuth":         true,
		"/user.v1.UserService/GetGoogleAuthURL":   true,
		"/user.v1.UserService/GoogleAuthCallback": true,

		// Forgot Password (user not logged in)
		"/user.v1.UserService/InitiateForgotPassword": true,
		"/user.v1.UserService/ConfirmForgotPassword":  true,

		// Username availability - acceptable since usernames are public in social apps
		// Rate limited to prevent bulk enumeration
		"/user.v1.UserService/CheckUsernameAvailability": true,

		// NOTE: Email/Phone availability checks are NOT public (security risk)
		// They can be used for user enumeration and targeted attacks
		// Use authenticated endpoints instead: InitiateSetEmail/InitiateSetPhone

		// Public profile lookup by username (usernames are public)
		"/user.v1.UserService/GetUserByUsername": true,
	}

	// Initialize Admin Endpoints (require specific roles)
	// Value is a list of roles that can access the endpoint
	cfg.AdminEndpoints = map[string][]string{
		// User management - admin and super_admin only
		"/user.v1.UserService/ListUsers":      {"admin", "super_admin"},
		"/user.v1.UserService/DeleteUser":     {"admin", "super_admin"},
		"/user.v1.UserService/GetUsersByRole": {"admin", "super_admin"},

		// Role management - super_admin only (admins cannot change roles)
		"/user.v1.UserService/UpdateUserRole": {"super_admin"},

		// Ban management - admin and super_admin
		"/user.v1.UserService/BanUser":   {"admin", "super_admin"},
		"/user.v1.UserService/UnbanUser": {"admin", "super_admin"},
	}

	return cfg
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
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
