FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/ledger ./cmd/server && CGO_ENABLED=0 go build -o /out/migrate ./cmd/migrate

FROM alpine:3.23
COPY --from=builder /out/ /app/
USER 65534:65534
ENTRYPOINT ["/app/ledger"]
