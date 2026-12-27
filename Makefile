.PHONY: run test bench lint fmt build

run:
	go run ./cmd/phone

test:
	go test -race -cover ./...

bench:
	go test -run '^$$' -bench . -benchmem ./...

lint:
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@latest ./...

fmt:
	gofumpt -w .

build:
	CGO_ENABLED=0 go build -trimpath -o bin/phone ./cmd/phone
