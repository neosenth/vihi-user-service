# Variables
BINARY_NAME=user-service
MAIN_PATH=cmd/server/main.go
SDK_MODULE=git.xsenth.com/neosenth/vihi-gen-go
MIGRATIONS_PATH=migrations
DATABASE_URL?=postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable
# Verification domain (merged from vihi-verification-service) keeps its own DB + migration set
VERIFICATION_MIGRATIONS_PATH=migrations-verification
VERIFICATION_DATABASE_URL?=postgres://vihi:vihi123@localhost:5432/vihi_verification_db?sslmode=disable

.PHONY: all build run update-sdk tidy clean help test \
        migrate-up migrate-down migrate-status migrate-create migrate-force migrate-version \
        migrate-install tag tag-patch tag-minor tag-major

# Default target: build the binary
all: build

build: ## Build the service binary
	@echo "Building $(BINARY_NAME)..."
	go build -o bin/$(BINARY_NAME) $(MAIN_PATH)

run: ## Run the service locally using go run
	@echo "Starting $(BINARY_NAME)..."
	go run $(MAIN_PATH)

update-sdk: ## Update the VIHI Gen-Go SDK to the latest version
	@echo "Updating SDK $(SDK_MODULE)..."
	go get -u $(SDK_MODULE)
	go mod tidy
	@echo "SDK updated successfully."

update-and-run: update-sdk run ## Update the SDK and then run the service

tidy: ## Tidy go modules
	go mod tidy

clean: ## Remove build artifacts
	@echo "Cleaning..."
	rm -rf bin/

test: ## Run tests
	go test -v ./...

# ==================== Migration Commands ====================

migrate-install: ## Install golang-migrate CLI tool
	@echo "Installing golang-migrate..."
	@if command -v brew >/dev/null 2>&1; then \
		brew install golang-migrate; \
	elif command -v go >/dev/null 2>&1; then \
		go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest; \
	else \
		echo "Please install golang-migrate manually: https://github.com/golang-migrate/migrate"; \
		exit 1; \
	fi
	@echo "golang-migrate installed successfully."

migrate-up: ## Apply all pending migrations
	@echo "Applying migrations..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up
	@echo "Migrations applied successfully."

migrate-up-one: ## Apply only the next pending migration
	@echo "Applying one migration..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up 1
	@echo "Migration applied successfully."

migrate-down: ## Rollback the last migration
	@echo "Rolling back last migration..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down 1
	@echo "Migration rolled back successfully."

migrate-down-all: ## Rollback all migrations (WARNING: destructive)
	@echo "WARNING: This will rollback ALL migrations!"
	@read -p "Are you sure? [y/N] " confirm && [ "$$confirm" = "y" ] || exit 1
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down -all
	@echo "All migrations rolled back."

migrate-status: ## Show current migration version
	@echo "Current migration version:"
	@migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" version 2>&1 || true

migrate-version: ## Alias for migrate-status
	@$(MAKE) migrate-status

migrate-force: ## Force set migration version (usage: make migrate-force VERSION=2)
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION is required. Usage: make migrate-force VERSION=2"; \
		exit 1; \
	fi
	@echo "Force setting migration version to $(VERSION)..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" force $(VERSION)
	@echo "Version set to $(VERSION)."

migrate-create: ## Create a new migration (usage: make migrate-create NAME=add_users_table)
	@if [ -z "$(NAME)" ]; then \
		echo "Error: NAME is required. Usage: make migrate-create NAME=add_users_table"; \
		exit 1; \
	fi
	@echo "Creating migration: $(NAME)..."
	migrate create -ext sql -dir $(MIGRATIONS_PATH) -seq $(NAME)
	@echo "Migration files created in $(MIGRATIONS_PATH)/"

migrate-drop: ## Drop everything in the database (WARNING: destructive)
	@echo "WARNING: This will DROP ALL tables, indexes, etc!"
	@read -p "Are you sure? [y/N] " confirm && [ "$$confirm" = "y" ] || exit 1
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" drop -f
	@echo "Database dropped."

migrate-verification-up: ## Apply all pending verification-domain migrations (vihi_verification_db)
	@echo "Applying verification migrations..."
	migrate -path $(VERIFICATION_MIGRATIONS_PATH) -database "$(VERIFICATION_DATABASE_URL)" up
	@echo "Verification migrations applied successfully."

migrate-verification-down: ## Rollback the last verification-domain migration
	@echo "Rolling back last verification migration..."
	migrate -path $(VERIFICATION_MIGRATIONS_PATH) -database "$(VERIFICATION_DATABASE_URL)" down 1
	@echo "Verification migration rolled back successfully."

migrate-verification-status: ## Show current verification-domain migration version
	@echo "Current verification migration version:"
	@migrate -path $(VERIFICATION_MIGRATIONS_PATH) -database "$(VERIFICATION_DATABASE_URL)" version 2>&1 || true

migrate-verification-create: ## Create a new verification-domain migration (usage: make migrate-verification-create NAME=add_xyz)
	@if [ -z "$(NAME)" ]; then \
		echo "Error: NAME is required. Usage: make migrate-verification-create NAME=add_xyz"; \
		exit 1; \
	fi
	@echo "Creating verification migration: $(NAME)..."
	migrate create -ext sql -dir $(VERIFICATION_MIGRATIONS_PATH) -seq $(NAME)
	@echo "Migration files created in $(VERIFICATION_MIGRATIONS_PATH)/"

migrate-verification-force: ## Force set verification-domain migration version (usage: make migrate-verification-force VERSION=2)
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION is required. Usage: make migrate-verification-force VERSION=2"; \
		exit 1; \
	fi
	@echo "Force setting verification migration version to $(VERSION)..."
	migrate -path $(VERIFICATION_MIGRATIONS_PATH) -database "$(VERIFICATION_DATABASE_URL)" force $(VERSION)
	@echo "Version set to $(VERSION)."

migrate-goto: ## Migrate to a specific version (usage: make migrate-goto VERSION=2)
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION is required. Usage: make migrate-goto VERSION=2"; \
		exit 1; \
	fi
	@echo "Migrating to version $(VERSION)..."
	migrate -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" goto $(VERSION)
	@echo "Migrated to version $(VERSION)."

# ==================== Help ====================

help: ## Show this help message
	@echo "Usage: make [target]"
	@echo ""
	@echo "Build & Run:"
	@grep -E '^(build|run|update-sdk|update-and-run|tidy|clean|test):.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Migrations:"
	@grep -E '^migrate-[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
	@echo ""
	@echo "Environment Variables:"
	@echo "  \033[33mDATABASE_URL\033[0m       Database connection string (default: postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable)"
	@echo ""
	@echo "Examples:"
	@echo "  make migrate-up                    # Apply all migrations"
	@echo "  make migrate-down                  # Rollback last migration"
	@echo "  make migrate-create NAME=add_xyz   # Create new migration"
	@echo "  make migrate-force VERSION=2       # Force set version (fix dirty state)"
	@echo "  DATABASE_URL=postgres://... make migrate-up  # Use custom DB URL"

# ==================== Version Control ====================

tag: tag-patch ## Tag and push a new version (defaults to patch)

tag-patch: ## Increment patch version (v1.0.0 -> v1.0.1)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	PATCH=$$(echo $$LATEST | sed 's/v//' | cut -d. -f3); \
	NEW_PATCH=$$((PATCH + 1)); \
	NEW_TAG="v$$MAJOR.$$MINOR.$$NEW_PATCH"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-minor: ## Increment minor version (v1.0.3 -> v1.1.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	MINOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f2); \
	NEW_MINOR=$$((MINOR + 1)); \
	NEW_TAG="v$$MAJOR.$$NEW_MINOR.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

tag-major: ## Increment major version (v1.2.3 -> v2.0.0)
	@LATEST=$$(git describe --tags --abbrev=0 2>/dev/null); \
	if [ -n "$$LATEST" ]; then \
		COMMITS=$$(git rev-list $$LATEST..HEAD --count 2>/dev/null || echo "0"); \
		if [ "$$COMMITS" -eq 0 ]; then \
			echo "No new commits since $$LATEST; skipping tag."; \
			exit 0; \
		fi; \
	fi; \
	LATEST=$${LATEST:-v0.0.0}; \
	MAJOR=$$(echo $$LATEST | sed 's/v//' | cut -d. -f1); \
	NEW_MAJOR=$$((MAJOR + 1)); \
	NEW_TAG="v$$NEW_MAJOR.0.0"; \
	echo "📦 Bumping $$LATEST → $$NEW_TAG"; \
	git tag -a $$NEW_TAG HEAD -m "Release $$NEW_TAG"; \
	git push origin $$NEW_TAG

