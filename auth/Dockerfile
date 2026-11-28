FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN go build -o /auth .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /auth ./auth
EXPOSE 8080
CMD ["./auth"]
