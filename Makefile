.PHONY: build test vet install
build: ## bin/captchasolver
	go build -o bin/captchasolver ./cmd/captchasolver
test:
	go test -race -count=1 ./...
vet:
	go vet ./... && test -z "$$(gofmt -l .)"
install:
	go install ./cmd/captchasolver
