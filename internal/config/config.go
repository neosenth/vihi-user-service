package config

import (
	"log"
	"os"
	"strconv"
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
	RedisURL string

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
	EmailOTPTemplateName  string
	EmailOTPFromName      string
	EmailOTPFromEmail     string
	EmailOTPSubject       string
	EmailOTPExpiryMinutes int
	EmailOTPCompanyName   string

	// SMS OTP Notification Config
	SMSOTPTemplateName  string
	SMSOTPExpiryMinutes int

	// Kafka Config
	KafkaBrokers    string
	KafkaEmailTopic string
	KafkaSMSTopic   string

	// Session Management
	MaxSessionsPerUser int

	// Auth - Public endpoints that don't require authentication
	PublicEndpoints map[string]bool
}

func Load() *Config {
	// Load .env file if it exists
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	cfg := &Config{
		Port:            getEnv("PORT", "8081"),
		ShutdownTimeout: getEnvAsDuration("SHUTDOWN_TIMEOUT", 10*time.Second),

		DatabaseURL:       getEnv("DATABASE_URL", "postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable"),
		DBMaxOpenConns:    getEnvAsInt("DB_MAX_OPEN_CONNS", 25),
		DBMaxIdleConns:    getEnvAsInt("DB_MAX_IDLE_CONNS", 25),
		DBConnMaxLifetime: getEnvAsDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),

		RedisURL: getEnv("REDIS_URL", "localhost:6379"),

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
		EmailOTPTemplateName:  getEnv("EMAIL_OTP_TEMPLATE_NAME", "NEOSENTH_EMAIL_OTP"),
		EmailOTPFromName:      getEnv("EMAIL_OTP_FROM_NAME", "Neosenth Auth"),
		EmailOTPFromEmail:     getEnv("EMAIL_OTP_FROM_EMAIL", "no-reply@neosenth.com"),
		EmailOTPSubject:       getEnv("EMAIL_OTP_SUBJECT", "Your OTP Code"),
		EmailOTPExpiryMinutes: getEnvAsInt("EMAIL_OTP_EXPIRY_MINUTES", 10),
		EmailOTPCompanyName:   getEnv("EMAIL_OTP_COMPANY_NAME", "NEOSENTH"),

		// SMS OTP Notification Config
		SMSOTPTemplateName:  getEnv("SMS_OTP_TEMPLATE_NAME", "NEOSENTH_SMS_OTP"),
		SMSOTPExpiryMinutes: getEnvAsInt("SMS_OTP_EXPIRY_MINUTES", 10),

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
