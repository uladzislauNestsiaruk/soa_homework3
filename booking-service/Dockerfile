FROM golang:1.24-alpine AS builder

RUN apk add --no-cache protobuf protobuf-dev git

RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.2
RUN go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

WORKDIR /app

COPY go.mod ./
COPY proto/ ./proto/

# Generate proto
RUN mkdir -p pkg/flightpb && \
    protoc --go_out=. --go_opt=module=github.com/vladosy/flight-booking \
           --go-grpc_out=. --go-grpc_opt=module=github.com/vladosy/flight-booking \
           -Iproto -I/usr/include \
           proto/flight/flight.proto

COPY . .

RUN go mod tidy
RUN CGO_ENABLED=0 go build -o /bin/booking-service ./booking-service/cmd/

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=builder /bin/booking-service /booking-service
COPY booking-service/migrations /migrations

CMD ["/booking-service"]
