FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /out/gateway .

FROM alpine:3.23
COPY --from=builder /out/gateway /app/gateway
USER 65534:65534
ENTRYPOINT ["/app/gateway"]
