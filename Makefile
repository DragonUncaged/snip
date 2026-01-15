# Snip — build orchestration. Plain Make + the native toolchains; no Bazel
# needed at this repo's size (see README "Why not Bazel?").

.PHONY: all web server build run test dev-api dev-web clean ensure-dist

all: build

# Build the frontend and refresh the copy that gets embedded into the binary.
web:
	cd web && pnpm install && pnpm build
	rm -rf internal/webui/dist
	cp -r web/out internal/webui/dist

ensure-dist:
	@test -d internal/webui/dist || { mkdir -p internal/webui/dist; \
		echo '<!doctype html><title>Snip</title><p>Frontend not built. Run: make web</p>' \
		> internal/webui/dist/index.html; }

server: ensure-dist
	go build -o bin/snip ./cmd/server

build: web server

run: build
	./bin/snip

test: ensure-dist
	go test ./...

# Local development: run both, the Next dev server proxies /api to :8080.
dev-api:
	go run ./cmd/server

dev-web:
	cd web && pnpm dev

clean:
	rm -rf bin web/out web/.next
