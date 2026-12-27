# Phone

A self-hosted drawing telephone game. Rooms and online play are not implemented
yet; the rules engine is.

- [How the game works](Game-Rules.md)
- [Using the engine](Engine.md)

Run the server with `make run` and open <http://localhost:8080>. Use
`go run ./cmd/phone -addr :8080` to accept connections from other devices.
