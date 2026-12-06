FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/snake-server .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/snake-server /snake-server
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/snake-server"]
