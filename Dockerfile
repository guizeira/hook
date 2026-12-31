# ===== BUILD STAGE =====
FROM golang:1.23-alpine AS builder

WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hook .

# ===== RUNTIME STAGE =====
FROM alpine:3.25

RUN apk add --no-cache ca-certificates wget \
 && addgroup -S app && adduser -S -G app app

WORKDIR /app

COPY --from=builder /out/hook .
COPY templates ./templates
COPY static ./static

USER app
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

CMD ["./hook"]
