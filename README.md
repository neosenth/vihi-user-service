# VIHI User Service

The core identity and social management microservice for the VIHI ecosystem.

## 🚀 Overview

VIHI User Service handles all aspects of user identity, authentication, and social relationships. It is built using **Go** and **ConnectRPC**, providing a high-performance, type-safe API for both internal microservices and external clients.

## ✨ Key Features

- **User Management**: Comprehensive CRUD operations for user profiles.
- **Authentication**: JWT-based secure authentication with Access and Refresh tokens.
- **Security**: 
  - Integrated Rate Limiting via Redis.
  - Multi-factor ready OTP (One-Time Password) generation and verification.
  - BCrypt password hashing.
- **Social Graph**: Follow/Unfollow mechanics and social relationship management.
- **Performance**:
  - Layered architecture (Handler -> Service -> Repository).
  - PostgreSQL for persistent storage.
  - Redis for fast session management and rate limiting.

## 🛠️ Tech Stack

- **Language**: Go 1.25.1+
- **Transport**: [ConnectRPC](https://connectrpc.com/) (gRPC compatible)
- **Database**: PostgreSQL
- **Cache/Rate Limiting**: Redis
- **Protocol Definitions**: [VIHI Proto Registry](https://git.xsenth.com/neosenth/vihi-proto-registry)
- **Go SDK**: [VIHI Gen-Go](https://git.xsenth.com/neosenth/vihi-gen-go)

## 📁 Project Structure

```text
vihi-user-service/
├── cmd/server/         # Application entry point
├── internal/
│   ├── config/         # Environment configuration
│   ├── handler/        # ConnectRPC implementations (Transport layer)
│   ├── middleware/     # Interceptors (Trace, RateLimit, Error)
│   ├── models/         # Internal domain models
│   ├── repository/     # Database access (Persistence layer)
│   └── service/        # Business logic (Service layer)
├── pkg/                # Reusable utilities (JWT, OTP, Password)
└── migrations/         # SQL schema migrations
```

## 🚀 Getting Started

### 1. Prerequisites
- Go 1.25.1 or later
- PostgreSQL
- Redis

### 2. Environment Setup
Copy the example environment file and update the values:
```bash
cp env.example .env
```

### 3. Database Migrations
Apply the initial schema to your PostgreSQL database:
```bash
# Example using migrate tool
migrate -path migrations/ -database "$DATABASE_URL" up
```

### 4. Running the Service
```bash
go run cmd/server/main.go
```
The server will start on the port specified in your `.env` (default: `8081`).

## 🚢 API Distribution

This service uses the centralized VIHI gRPC distribution system. Any changes to the API must be made in the `vihi-proto-registry` repository.

To update the SDK:
```bash
go get -u git.xsenth.com/neosenth/vihi-gen-go
```

## 🛡️ License
Proprietary - VIHI Project

