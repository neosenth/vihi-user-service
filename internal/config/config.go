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
	DefaultPageSize  int
	MaxPageSize      int
	EnableReflection bool

	// Rate Limiting
	RateLimits map[string]RateLimitConfig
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
		DefaultPageSize:  getEnvAsInt("DEFAULT_PAGE_SIZE", 10),
		MaxPageSize:      getEnvAsInt("MAX_PAGE_SIZE", 100),
		EnableReflection: getEnvAsBool("ENABLE_REFLECTION", true),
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
