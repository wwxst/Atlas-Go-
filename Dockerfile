FROM golang:1.26-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/atlas-api ./cmd/api
RUN GOBIN=/out go install github.com/pressly/goose/v3/cmd/goose@v3.30.2

FROM gcr.io/distroless/base-debian12:nonroot

WORKDIR /app
COPY --from=build /out/atlas-api /atlas-api
COPY --from=build /out/goose /goose
COPY migrations/ /app/migrations/

EXPOSE 8080
ENTRYPOINT ["/atlas-api"]
