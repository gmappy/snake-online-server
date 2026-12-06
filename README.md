# Snake Online multiplayer server

Authoritative Go WebSocket service for the Snake Online browser client.

## Run locally

```sh
go mod tidy
go test ./...
go run .
```

The server listens on :8080 by default. WebSocket endpoint: ws://localhost:8080/ws.
Health check: http://localhost:8080/healthz.

## Protocol

Send JSON messages: create_room, join_room, quick_match, input, ping.
The server returns room_created/room_joined, room_state, game_state, match_over,
error and pong messages. Clients send directions only; positions and scores are
calculated by the server.

## Deploy

Push this directory's contents to the root of a Git repository, connect that
repository to Render, and deploy the included render.yaml Blueprint. Set
ALLOWED_ORIGINS to https://snake.floot.app (comma-separated origins are accepted).

After deployment, configure the web app's Multiplayer Server URL as:

`wss://YOUR-SERVICE.onrender.com/ws`

This first version keeps active rooms in memory and is intended for one service
instance. Do not scale it horizontally until room state is moved to shared storage.
