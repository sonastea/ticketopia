# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS node
WORKDIR /app
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS go-base
WORKDIR /app

ENV CGO_ENABLED=0 \
    GOFLAGS=-trimpath

# The probe uses only the standard library.
FROM go-base AS healthcheck
COPY healthcheck.go ./
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o bin/healthcheck healthcheck.go

FROM go-base AS modules
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

FROM modules AS templates
COPY components.json ./
COPY --exclude=styles --exclude=assets views/ views/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go tool shadcn-templ bundle && go tool templ generate

FROM node AS css
COPY --from=templates /app/views/ views/
COPY views/styles/ views/styles/
RUN npm run css

FROM modules AS build
COPY --from=css /app/views/ views/
COPY --exclude=js --exclude=app.css views/assets/ views/assets/
COPY --exclude=*_test.go utils/ utils/
COPY --exclude=**/*_test.go internal/ internal/
COPY --exclude=*_test.go cmd/ticketopia/ cmd/ticketopia/
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o bin/ticketopia ./cmd/ticketopia

# CI validation uses the builder's GCC/headers, not packages on the runner host.
FROM build AS validate
COPY --from=node /usr/local/ /usr/local/
COPY --from=node /app/node_modules/ node_modules/
COPY --exclude=views . .
COPY --from=healthcheck /app/bin/healthcheck bin/healthcheck
ENV CGO_ENABLED=1 \
    CC=gcc
# Change per validation invocation: invalidate the RUN result, not its Go mounts.
# --no-cache-filter also clears cache mounts, defeating compilation reuse.
ARG VALIDATION_RUN
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    test -n "$VALIDATION_RUN" \
    && go test -race -count=1 ./... \
    && go vet ./...

# Includes CA certificates and timezone data, without a shell/package manager.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app

COPY --from=build --chown=65532:65532 /app/bin/ticketopia ./
COPY --from=healthcheck --chown=65532:65532 /app/bin/healthcheck /healthcheck

USER 65532:65532
EXPOSE 8080

HEALTHCHECK --interval=30s \
    --timeout=3s \
    --start-period=10s \
    --retries=3 \
    CMD ["/healthcheck"]

ENTRYPOINT ["/app/ticketopia"]
