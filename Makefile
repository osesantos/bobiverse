.PHONY: run build test lint

run:
	go run ./cmd/bobctl

build:
	go build -o bin/bobctl ./cmd/bobctl

test:
	go test -race ./...

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"
