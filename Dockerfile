FROM golang:1.22-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /donation-service .

FROM alpine:3.20
RUN apk --no-cache add ca-certificates
WORKDIR /app
COPY --from=build /donation-service /app/donation-service
COPY openapi.yaml /app/openapi.yaml
USER nobody:nobody
EXPOSE 8083
ENTRYPOINT ["/app/donation-service"]
