# Multi-stage build: Next.js static export -> Go binary -> distroless runtime.
# The final image is ~15 MB and contains exactly one executable.

# --- Stage 1: frontend -------------------------------------------------------
FROM node:22-alpine AS web
WORKDIR /app/web
RUN npm install -g pnpm@11
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
# Public by design. Must match the value the server gets at runtime; leave both
# empty to run without accounts.
ARG NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY=""
RUN NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY="$NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY" pnpm build

# --- Stage 2: backend --------------------------------------------------------
FROM golang:1.25-alpine AS server
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /app/web/out ./internal/webui/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /snip ./cmd/server

# --- Stage 3: runtime --------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /snip /snip
EXPOSE 8080
ENTRYPOINT ["/snip"]
