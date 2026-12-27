# Used through npx, so that there is nothing to install or keep up to date.
TSC = npx -y -p typescript@7.1.2 tsc

.PHONY: run generate test e2e bench lint fmt build

run:
	go run ./cmd/phone

# Compiles the browser client. Needed after every change to it.
generate:
	go generate ./...

test:
	go test -race -cover ./...
	cd internal/web/client && node --test client.test.ts

# Plays a game in Chrome.
e2e:
	node e2e/e2e.mjs

bench:
	go test -run '^$$' -bench . -benchmem ./...

lint:
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@latest ./...
	cd internal/web/client && $(TSC) -p .

fmt:
	gofumpt -w .

build:
	CGO_ENABLED=0 go build -trimpath -o bin/phone ./cmd/phone
