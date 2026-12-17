# Ares needs only Go (see go.mod). `make check` is what CI and agents run before committing.
.PHONY: build check test e2e manifest fixtures

build:
	go build -o ares ./cmd/ares

manifest:
	go run ./cmd/ares manifest > app.json

check:
	@test -z "$$(gofmt -l .)" || (gofmt -l .; echo "run gofmt -w ."; exit 1)
	go vet ./...
	GOOS=darwin go vet ./...
	GOOS=windows go vet ./...
	go test -race -count=1 ./...

test:
	go test -short ./...

e2e:
	go test -count=1 -v ./e2e/

# Regenerates the audio fixtures; needs ffmpeg. The committed fixtures do not need regenerating.
fixtures:
	./scripts/make-fixtures.sh
