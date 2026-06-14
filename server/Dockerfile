FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o trmnl-wc-server .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /app/trmnl-wc-server /usr/local/bin/
EXPOSE 8080
ENV PORT=8080
CMD ["trmnl-wc-server"]
