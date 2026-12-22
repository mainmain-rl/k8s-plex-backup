# Building stage
FROM golang:1.27.5-alpine AS builder

WORKDIR /build

# CA certs and timezone data for the final scratch image
RUN apk add --no-cache ca-certificates tzdata

# Create a non-root user to use in the final scratch image
RUN adduser -D -g '' -u 65532 nonroot

# Copy go.mod and go.sum
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download && go mod verify

# Code copy
COPY internal/. internal/.
COPY cmd/. cmd/.

ARG TARGETOS
ARG TARGETARCH
# Version injected in the binary (logged at startup); defaults to "dev"
ARG VERSION=dev

# Build the application. The binary is not UPX-packed: a packed binary
# hides its Go module list from vulnerability scanners (Trivy) and SBOMs.
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.Version=${VERSION}" \
    -o /out/k8s-plex-backup ./cmd/k8s-plex-backup

# Final Stage
FROM scratch

# Import timezone data, CA certs, and user details from the builder
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /etc/passwd /etc/passwd
COPY --from=builder /etc/group /etc/group

# Copy the binary
COPY --from=builder /out/k8s-plex-backup /k8s-plex-backup

USER 65532:65532
ENTRYPOINT ["/k8s-plex-backup"]
