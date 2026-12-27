# Phone

A self-hosted drawing telephone game. The server is complete except for
storage, but the browser client is not written yet.

- [How the game works](Game-Rules.md)
- [Using the engine](Engine.md)
- [Websocket protocol](Protocol.md)
- [Hosting](Hosting.md)

Run the server with `make run` and open <http://localhost:8080>. Use
`go run ./cmd/phone -addr :8080` to accept connections from other devices.
