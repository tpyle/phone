# Tools run at fixed versions without being installed.
TSC = npx -y -p typescript@7.1.2 tsc
# Keep the version in sync with .github/workflows/auto.yaml.
GOLANGCI = go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0
GORELEASER = go run github.com/goreleaser/goreleaser/v2@v2.20.7

.PHONY: run generate test test-client e2e bench lint lint-client fmt build snapshot

run:
	go run ./cmd/phone

# Compiles the browser client. Needed after every change to it.
generate:
	go generate ./...

test: test-client
	go test -race -cover ./...

test-client:
	cd internal/web/client && node --test client.test.ts

# Plays a game in Chrome.
e2e:
	node e2e/e2e.mjs

bench:
	go test -run '^$$' -bench . -benchmem ./...

lint: lint-client
	$(GOLANGCI) run

lint-client:
	cd internal/web/client && $(TSC) -p .

fmt:
	$(GOLANGCI) fmt

build:
	CGO_ENABLED=0 go build -trimpath -o bin/phone ./cmd/phone

# Builds the archives of a release into dist/ without publishing them.
snapshot:
	$(GORELEASER) release --snapshot --clean
