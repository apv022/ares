# Core development builds use Go. The staged Linux helper build also needs the tools in docs/payload.md.
.PHONY: build check test e2e manifest fixtures

build:
	@if [ "$$(go env GOOS)-$$(go env GOARCH)" = linux-amd64 ]; then scripts/stage-audio-helper.sh; fi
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
