# VIHI User Service

The core identity and authentication microservice for the VIHI ecosystem.

## 🚀 Overview

VIHI User Service handles all aspects of user identity, multi-provider authentication, and social relationships. Built with **Go** and **ConnectRPC**, it provides a high-performance, type-safe API for both internal microservices and external clients.

## ✨ Key Features

### Authentication
- **Multi-Provider Auth**: Support for multiple authentication methods:
  - 📱 **Phone OTP Login** - SMS-based login with auto-registration
  - 🔐 **Google OAuth** - Mobile (ID token) and Web (authorization code) flows
  - 📧 **Email + Password** - Traditional login with email verification
- **JWT Tokens**: Secure access and refresh token management
- **Session Management**: Multi-device support with configurable session limits

### User Management
- **Auto-Registration**: New users created automatically on first phone/Google login
- **Username Generation**: Random adjective-noun usernames (e.g., `happy_dolphin_42`)
- **Username Changes**: Once after first login, then once per 30 days
- **Profile Management**: Full CRUD operations for user profiles

### Security
- **Rate Limiting**: Redis-based rate limiting per endpoint
- **OTP Verification**: Email and phone verification via NATS → Comms Service
- **BCrypt Hashing**: Secure password storage
- **Device Tracking**: Track sessions by device ID, name, IP, and user agent

### Social Features
- **Follow System**: Follow/unfollow mechanics with relationship management
- **Follower/Following Lists**: Paginated retrieval of social connections

## 🛠️ Tech Stack

| Component | Technology |
|-----------|------------|
| Language | Go 1.21+ |
| Transport | [ConnectRPC](https://connectrpc.com/) (gRPC compatible) |
| Database | PostgreSQL |
| Cache | Redis |
| Message Queue | NATS JetStream (for OTP notifications) |
| Proto Registry | [VIHI Proto Registry](https://github.com/neosenth/pivot-vihi-proto-registry) |
| Go SDK | [VIHI Gen-Go](https://github.com/neosenth/pivot-vihi-gen-go) (module path stays `github.com/neosenth/vihi-gen-go`) |

## 📁 Project Structure

```
vihi-user-service/
├── cmd/server/           # Application entry point
├── internal/
│   ├── config/           # Environment configuration
│   ├── handler/          # ConnectRPC handlers (Transport layer)
│   ├── middleware/       # Interceptors (Error, RateLimit, Trace)
│   ├── models/           # Domain models
│   ├── repository/       # Database access (Persistence layer)
│   └── service/          # Business logic (Service layer)
├── pkg/
│   ├── auth/             # JWT token management
│   ├── contextutil/      # Context utilities
│   ├── errutil/          # Error handling utilities
│   ├── google/           # Google OAuth client
│   ├── nats/             # NATS OTP publisher
│   ├── otp/              # OTP generation
│   ├── password/         # Password hashing
│   ├── ratelimit/        # Rate limiting
│   └── username/         # Username generation
├── migrations/           # SQL schema migrations
├── Makefile              # Build and migration commands
└── env.example           # Environment template
```

## 🚀 Getting Started

### Prerequisites
- Go 1.21+
- PostgreSQL
- Redis
- NATS (for OTP notifications)

### 1. Environment Setup

```bash
cp env.example .env
# Edit .env with your configuration
```

### 2. Database Migrations

```bash
# Install migrate CLI (if not installed)
make migrate-install

# Apply migrations
make migrate-up

# Check migration status
make migrate-status
```

### 3. Run the Service

```bash
# Run directly
make run

# Or build and run
make build
./bin/user-service
```

The server starts on the port specified in `.env` (default: `8081`).

## 📋 Makefile Commands

### Build & Run
| Command | Description |
|---------|-------------|
| `make build` | Build the service binary |
| `make run` | Run the service with `go run` |
| `make test` | Run tests |
| `make tidy` | Tidy go modules |
| `make clean` | Remove build artifacts |
| `make update-sdk` | Update VIHI Gen-Go SDK |

### Migrations
| Command | Description |
|---------|-------------|
| `make migrate-install` | Install golang-migrate CLI |
| `make migrate-up` | Apply all pending migrations |
| `make migrate-down` | Rollback last migration |
| `make migrate-status` | Show current migration version |
| `make migrate-create NAME=xxx` | Create new migration |
| `make migrate-force VERSION=x` | Force set version (fix dirty state) |

## 🔌 API Endpoints

### Authentication
| Method | Description |
|--------|-------------|
| `SendPhoneLoginOTP` | Send OTP to phone for login/registration |
| `VerifyPhoneLoginOTP` | Verify OTP and login (auto-registers new users) |
| `GoogleAuth` | Authenticate with Google ID token (mobile) |
| `GetGoogleAuthURL` | Get Google OAuth authorization URL (web) |
| `GoogleAuthCallback` | Handle Google OAuth callback (web) |
| `Authenticate` | Email + password login |
| `RefreshToken` | Refresh access token |
| `Logout` | Invalidate session |

### User Management
| Method | Description |
|--------|-------------|
| `CreateUser` | Register new user (email + password) |
| `GetUser` | Get user by ID |
| `UpdateUser` | Update user profile |
| `DeleteUser` | Delete user account |
| `UpdateUsername` | Change username (with restrictions) |

### Account Linking
| Method | Description |
|--------|-------------|
| `LinkGoogleAccount` | Link Google to existing account |
| `LinkPhoneNumber` | Link phone to existing account |

### Sessions
| Method | Description |
|--------|-------------|
| `GetActiveSessions` | List all active sessions |
| `RevokeSession` | Revoke a specific session |

### Social
| Method | Description |
|--------|-------------|
| `FollowUser` | Follow a user |
| `UnfollowUser` | Unfollow a user |
| `GetFollowers` | Get user's followers |
| `GetFollowing` | Get users being followed |

### OTP
| Method | Description |
|--------|-------------|
| `SendOTP` | Send OTP for verification |
| `VerifyOTP` | Verify OTP code |

## 🔧 Configuration

Key environment variables (see `env.example` for full list):

```bash
# Server
PORT=8081

# Database
DATABASE_URL=postgres://user:pass@localhost:5432/vihi_db?sslmode=disable

# Redis
REDIS_URL=localhost:6379

# JWT
JWT_SECRET=your-secret-key
ACCESS_TOKEN_EXPIRY=15m
REFRESH_TOKEN_EXPIRY=168h

# Google OAuth
GOOGLE_CLIENT_ID=your-client-id
GOOGLE_CLIENT_SECRET=your-client-secret

# NATS (for OTP notifications)
NATS_SERVERS=nats://localhost:4222
NATS_AUTH_TOKEN=your-nats-auth-token
NATS_SUBJECT_EMAIL=vihi.notification.email.commands.v1
NATS_SUBJECT_SMS=vihi.notification.sms.commands.v1

# Session Management
MAX_SESSIONS_PER_USER=5
```

## 🔄 OTP Flow

OTP notifications are sent via NATS to the Comms Service:

```
User Service → NATS → Comms Service → SMS/Email Provider
```

Message format for SMS OTP:
```json
{
  "type": "sms",
  "messageId": "uuid",
  "timestamp": "2024-01-06T10:00:00Z",
  "recipient": "+916302982475",
  "templateName": "NEOSENTH_OTP",
  "data": {
    "otp": "123456",
    "expiryMinutes": 10
  }
}
```

## 🚢 SDK Updates

This service uses the centralized VIHI gRPC distribution system. API changes must be made in `vihi-proto-registry`.

```bash
# Update SDK to latest version
make update-sdk

# Or manually — the module path is github.com/neosenth/vihi-gen-go, but it is
# hosted in neosenth/pivot-vihi-gen-go, so the fetch URL must be rewritten
# (`make update-sdk` does this for you):
GIT_CONFIG_COUNT=1 \
GIT_CONFIG_KEY_0=url.https://github.com/neosenth/pivot-vihi-gen-go.insteadOf \
GIT_CONFIG_VALUE_0=https://github.com/neosenth/vihi-gen-go \
  go get -u github.com/neosenth/vihi-gen-go
```

## 🛡️ License

Proprietary - VIHI Project
