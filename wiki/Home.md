# Phone

A self-hosted drawing telephone game. One person
hosts, and the others scan a QR code or enter a room code.

- [How the game works](Game-Rules.md)
- [Using the engine](Engine.md)
- [Websocket protocol](Protocol.md)
- [Hosting](Hosting.md)

To try it alone, use `make run`, open <http://localhost:8080>, host a game and
add bots with the room code:

    go run ./examples/bots -url ws://localhost:8080/ws -code BCDFG -n 3

To play with phones on the same network, run `go run ./cmd/phone -addr :8080`
and open `http://<address of the computer>:8080`. Do not use `localhost` on the
host's device then, because the QR code contains the address you opened. Without
HTTPS, browsers do not let the page keep the screen on or share the link.
