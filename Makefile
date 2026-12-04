# botkit's checks. Go 1.26.4 is needed.

.PHONY: check build fmt

# check: build, the format check, go vet, and every test with -race.
check: build
	@test -z "$$(gofmt -l .)" || (echo "Not formatted:"; gofmt -l .; exit 1)
	go vet ./...
	go test -race ./...

# build: compile the module and the echo example.
build:
	go build ./...

# fmt: format every source file.
fmt:
	gofmt -w .
