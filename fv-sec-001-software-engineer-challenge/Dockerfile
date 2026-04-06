FROM golang:1.23-alpine AS builder

WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o ad-aggregator .

FROM alpine:3.20
WORKDIR /app
COPY --from=builder /app/ad-aggregator .
ENTRYPOINT ["./ad-aggregator"]
